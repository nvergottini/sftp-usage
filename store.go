package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

const schemaVersion = 1

// Times are stored as Unix microseconds, the journal's own resolution.
const schema = `
CREATE TABLE IF NOT EXISTS users (
	username    TEXT PRIMARY KEY,
	first_login INTEGER NOT NULL,
	last_login  INTEGER NOT NULL,
	last_method TEXT NOT NULL,
	last_ip     TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS user_ips (
	username   TEXT NOT NULL,
	ip         TEXT NOT NULL,
	last_login INTEGER NOT NULL,
	PRIMARY KEY (username, ip)
);
-- Successful authentications not yet known to be (or not be) internal-sftp
-- sessions. They are kept across updates because an update can end between
-- the "Accepted" and "Starting session" lines of one connection.
CREATE TABLE IF NOT EXISTS pending_auth (
	username TEXT NOT NULL,
	ip       TEXT NOT NULL,
	port     INTEGER NOT NULL,
	time     INTEGER NOT NULL,
	method   TEXT NOT NULL,
	PRIMARY KEY (username, ip, port)
);
CREATE TABLE IF NOT EXISTS state (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

// pendingTTL is how long an authentication waits for its session to start.
const pendingTTL = time.Hour

// unknownMethod is recorded when a session's authentication line wasn't seen,
// for example because it was logged before the oldest journal entry.
const unknownMethod = "unknown"

// errNoDatabase reports that list or show found no database to read.
var errNoDatabase = errors.New("no database")

type store struct {
	db *sql.DB
}

// openStore opens the database at path. With readOnly, the file must already
// exist; otherwise it is created, along with its folder if that is missing,
// readable only by its owner since it holds client addresses, and its schema
// is brought up to date.
func openStore(path string, readOnly bool) (*store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(5000)"
	if readOnly {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%w at %s; run \"sftp-usage update\" first", errNoDatabase, path)
		}
		dsn += "&mode=ro"
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
		if err != nil {
			return nil, err
		}
		f.Close()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &store{db}
	if !readOnly {
		if err := s.migrate(); err != nil {
			db.Close()
			return nil, err
		}
	}
	return s, nil
}

func (s *store) Close() error { return s.db.Close() }

func (s *store) migrate() error {
	var v int
	if err := s.db.QueryRow("PRAGMA user_version").Scan(&v); err != nil {
		return err
	}
	if v > schemaVersion {
		return fmt.Errorf("database schema version %d is newer than this program supports (%d)", v, schemaVersion)
	}
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	_, err := s.db.Exec(fmt.Sprintf("PRAGMA user_version = %d", schemaVersion))
	return err
}

// cursor returns the journal cursor saved by the last update, or "".
func (s *store) cursor() (string, error) {
	var c string
	err := s.db.QueryRow(`SELECT value FROM state WHERE key = 'journal_cursor'`).Scan(&c)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return c, err
}

// updateStats summarizes one update.
type updateStats struct {
	Entries int // journal entries read
	Logins  int // internal-sftp sessions recorded
}

// update reads `journalctl -o json` output from r and records each
// internal-sftp login. All changes, including the new journal cursor when
// saveCursor is set, are committed together, so an interrupted update leaves
// the database as it was.
func (s *store) update(ctx context.Context, r io.Reader, saveCursor bool) (updateStats, error) {
	var st updateStats
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return st, err
	}
	defer tx.Rollback()

	putPending, err := tx.PrepareContext(ctx, `
		INSERT INTO pending_auth (username, ip, port, time, method) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (username, ip, port) DO UPDATE SET time = excluded.time, method = excluded.method`)
	if err != nil {
		return st, err
	}
	getPending, err := tx.PrepareContext(ctx, `
		SELECT time, method FROM pending_auth WHERE username = ? AND ip = ? AND port = ?`)
	if err != nil {
		return st, err
	}
	// SQLite evaluates every SET expression against the row as it was before
	// the update, so the CASEs compare with the old last_login.
	putUser, err := tx.PrepareContext(ctx, `
		INSERT INTO users (username, first_login, last_login, last_method, last_ip) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (username) DO UPDATE SET
			first_login = min(first_login, excluded.first_login),
			last_method = CASE WHEN excluded.last_login >= last_login THEN excluded.last_method ELSE last_method END,
			last_ip     = CASE WHEN excluded.last_login >= last_login THEN excluded.last_ip ELSE last_ip END,
			last_login  = max(last_login, excluded.last_login)`)
	if err != nil {
		return st, err
	}
	putIP, err := tx.PrepareContext(ctx, `
		INSERT INTO user_ips (username, ip, last_login) VALUES (?, ?, ?)
		ON CONFLICT (username, ip) DO UPDATE SET last_login = max(last_login, excluded.last_login)`)
	if err != nil {
		return st, err
	}

	var cursor string
	var latest int64
	dec := json.NewDecoder(r)
	for {
		var e journalEntry
		if err := dec.Decode(&e); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return st, fmt.Errorf("reading journal entry %d: %w", st.Entries+1, err)
		}
		st.Entries++
		cursor = e.Cursor
		t, err := e.time()
		if err != nil {
			return st, err
		}
		us := t.UnixMicro()
		latest = max(latest, us)

		switch ev := parseMessage(e.message()).(type) {
		case *accepted:
			if _, err := putPending.ExecContext(ctx, ev.User, ev.IP, ev.Port, us, ev.Method); err != nil {
				return st, err
			}
		case *sftpSession:
			// A connection can start several sessions. The pending row stays
			// until it expires so that each of them finds it.
			loginTime, method := us, unknownMethod
			err := getPending.QueryRowContext(ctx, ev.User, ev.IP, ev.Port).Scan(&loginTime, &method)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return st, err
			}
			if _, err := putUser.ExecContext(ctx, ev.User, loginTime, loginTime, method, ev.IP); err != nil {
				return st, err
			}
			if _, err := putIP.ExecContext(ctx, ev.User, ev.IP, loginTime); err != nil {
				return st, err
			}
			st.Logins++
		}
	}

	if latest > 0 {
		if _, err := tx.ExecContext(ctx, `DELETE FROM pending_auth WHERE time < ?`,
			latest-pendingTTL.Microseconds()); err != nil {
			return st, err
		}
	}
	if saveCursor && cursor != "" {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO state (key, value) VALUES ('journal_cursor', ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, cursor); err != nil {
			return st, err
		}
	}
	return st, tx.Commit()
}

// user is one row of the users table.
type user struct {
	Name       string
	FirstLogin time.Time
	LastLogin  time.Time
	LastMethod string
	LastIP     string
}

// ipLogin is the last login from one address.
type ipLogin struct {
	IP        string
	LastLogin time.Time
}

func (s *store) users(ctx context.Context) ([]user, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT username, first_login, last_login, last_method, last_ip FROM users`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var us []user
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		us = append(us, u)
	}
	return us, rows.Err()
}

// user returns the named user and every address they logged in from, most
// recent first. ok is false if the user has no recorded logins.
func (s *store) user(ctx context.Context, name string) (u user, ips []ipLogin, ok bool, err error) {
	u, err = scanUser(s.db.QueryRowContext(ctx, `
		SELECT username, first_login, last_login, last_method, last_ip FROM users WHERE username = ?`, name))
	if errors.Is(err, sql.ErrNoRows) {
		return u, nil, false, nil
	} else if err != nil {
		return u, nil, false, err
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT ip, last_login FROM user_ips WHERE username = ? ORDER BY last_login DESC, ip`, name)
	if err != nil {
		return u, nil, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var ip ipLogin
		var t int64
		if err := rows.Scan(&ip.IP, &t); err != nil {
			return u, nil, false, err
		}
		ip.LastLogin = time.UnixMicro(t)
		ips = append(ips, ip)
	}
	return u, ips, true, rows.Err()
}

func scanUser(row interface{ Scan(...any) error }) (user, error) {
	var u user
	var first, last int64
	err := row.Scan(&u.Name, &first, &last, &u.LastMethod, &u.LastIP)
	u.FirstLogin, u.LastLogin = time.UnixMicro(first), time.UnixMicro(last)
	return u, err
}
