package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

var base = time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)

// journal builds `journalctl -o json` output: one entry per message, the nth
// logged n minutes after base, with cursor "c<n>".
func journal(t *testing.T, start int, msgs ...string) string {
	t.Helper()
	var b strings.Builder
	for i, m := range msgs {
		n := start + i
		line, err := json.Marshal(map[string]string{
			"__CURSOR":             "c" + strconv.Itoa(n),
			"__REALTIME_TIMESTAMP": strconv.FormatInt(at(n).UnixMicro(), 10),
			"MESSAGE":              m,
		})
		if err != nil {
			t.Fatal(err)
		}
		b.Write(line)
		b.WriteByte('\n')
	}
	return b.String()
}

func at(minute int) time.Time { return base.Add(time.Duration(minute) * time.Minute) }

func newTestStore(t *testing.T) *store {
	t.Helper()
	s, err := openStore(filepath.Join(t.TempDir(), dbName), false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func mustUpdate(t *testing.T, s *store, j string, wantLogins int) {
	t.Helper()
	st, err := s.update(context.Background(), strings.NewReader(j), true)
	if err != nil {
		t.Fatal(err)
	}
	if st.Logins != wantLogins {
		t.Errorf("update recorded %d logins, want %d", st.Logins, wantLogins)
	}
}

func TestUpdate(t *testing.T) {
	s := newTestStore(t)
	ctx := context.Background()

	mustUpdate(t, s, journal(t, 0,
		"Accepted password for alice from 192.0.2.7 port 1000 ssh2",
		"Starting session: forced-command (config) 'internal-sftp' for alice from 192.0.2.7 port 1000 id 0",
		// carol logs in with a shell, not internal-sftp.
		"Accepted publickey for carol from 192.0.2.9 port 3000 ssh2: ED25519 SHA256:x",
		"Starting session: shell on pts/0 for carol from 192.0.2.9 port 3000 id 0",
		// bob's session starts in the next update.
		"Accepted publickey for bob from 198.51.100.4 port 2000 ssh2: RSA SHA256:y",
	), 1)
	if c, _ := s.cursor(); c != "c4" {
		t.Errorf("cursor = %q, want c4", c)
	}

	mustUpdate(t, s, journal(t, 5,
		"Starting session: forced-command (config) 'internal-sftp' for bob from 198.51.100.4 port 2000 id 0",
		"Accepted publickey for alice from 203.0.113.3 port 1001 ssh2: ED25519 SHA256:z",
		"Starting session: forced-command (config) 'internal-sftp' for alice from 203.0.113.3 port 1001 id 0",
		// A second session on the same connection keeps the login's method.
		"Starting session: forced-command (config) 'internal-sftp' for alice from 203.0.113.3 port 1001 id 1",
	), 3)

	us, err := s.users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(us) != 2 {
		t.Fatalf("got %d users, want 2 (alice and bob): %+v", len(us), us)
	}

	u, ips, ok, err := s.user(ctx, "alice")
	if err != nil || !ok {
		t.Fatalf("user(alice) = ok %v, err %v", ok, err)
	}
	want := user{"alice", at(0), at(6), "publickey", "203.0.113.3"}
	if !u.FirstLogin.Equal(want.FirstLogin) || !u.LastLogin.Equal(want.LastLogin) ||
		u.LastMethod != want.LastMethod || u.LastIP != want.LastIP {
		t.Errorf("alice = %+v, want %+v", u, want)
	}
	if len(ips) != 2 || ips[0].IP != "203.0.113.3" || !ips[0].LastLogin.Equal(at(6)) ||
		ips[1].IP != "192.0.2.7" || !ips[1].LastLogin.Equal(at(0)) {
		t.Errorf("alice ips = %+v", ips)
	}

	u, _, _, _ = s.user(ctx, "bob")
	if u.LastMethod != "publickey" || !u.LastLogin.Equal(at(4)) {
		t.Errorf("bob = %+v, want publickey login at the Accepted time %v", u, at(4))
	}
	if _, _, ok, _ := s.user(ctx, "carol"); ok {
		t.Error("carol (shell login) was recorded")
	}
}

func TestUpdateOutOfOrderKeepsLatest(t *testing.T) {
	s := newTestStore(t)
	mustUpdate(t, s, journal(t, 10,
		"Accepted password for alice from 192.0.2.7 port 1000 ssh2",
		"Starting session: forced-command (config) 'internal-sftp' for alice from 192.0.2.7 port 1000 id 0",
	), 1)
	// Older entries, as from --input with another journal.
	st, err := s.update(context.Background(), strings.NewReader(journal(t, 0,
		"Accepted publickey for alice from 203.0.113.3 port 1001 ssh2",
		"Starting session: forced-command (config) 'internal-sftp' for alice from 203.0.113.3 port 1001 id 0",
	)), false)
	if err != nil || st.Logins != 1 {
		t.Fatalf("update = %+v, %v", st, err)
	}
	u, _, _, _ := s.user(context.Background(), "alice")
	if !u.FirstLogin.Equal(at(0)) || !u.LastLogin.Equal(at(10)) || u.LastMethod != "password" || u.LastIP != "192.0.2.7" {
		t.Errorf("alice = %+v", u)
	}
	if c, _ := s.cursor(); c != "c11" {
		t.Errorf("cursor = %q, want c11 (unchanged by the update that doesn't save it)", c)
	}
}

func TestUpdateSessionWithoutAuth(t *testing.T) {
	s := newTestStore(t)
	mustUpdate(t, s, journal(t, 0,
		"Starting session: forced-command (config) 'internal-sftp' for alice from 192.0.2.7 port 1000 id 0",
	), 1)
	u, _, _, _ := s.user(context.Background(), "alice")
	if u.LastMethod != unknownMethod {
		t.Errorf("method = %q, want %q", u.LastMethod, unknownMethod)
	}
}

func TestUpdateBadInputRollsBack(t *testing.T) {
	s := newTestStore(t)
	j := journal(t, 0,
		"Accepted password for alice from 192.0.2.7 port 1000 ssh2",
		"Starting session: forced-command (config) 'internal-sftp' for alice from 192.0.2.7 port 1000 id 0",
	) + "{not json\n"
	if _, err := s.update(context.Background(), strings.NewReader(j), true); err == nil {
		t.Fatal("update succeeded on bad input")
	}
	if us, _ := s.users(context.Background()); len(us) != 0 {
		t.Errorf("users after failed update = %+v", us)
	}
	if c, _ := s.cursor(); c != "" {
		t.Errorf("cursor after failed update = %q", c)
	}
}

func TestOpenReadOnlyMissing(t *testing.T) {
	_, err := openStore(filepath.Join(t.TempDir(), dbName), true)
	if !errors.Is(err, errNoDatabase) {
		t.Errorf("err = %v, want errNoDatabase", err)
	}
}

// TestCommands runs the CLI end to end with --input.
func TestCommands(t *testing.T) {
	db := filepath.Join(t.TempDir(), dbName)
	run := func(stdin string, args ...string) (string, error) {
		cmd := newRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetIn(strings.NewReader(stdin))
		cmd.SetArgs(append([]string{"--db", db}, args...))
		err := cmd.Execute()
		return out.String(), err
	}

	out, err := run(journal(t, 0,
		"Accepted password for zed from 192.0.2.7 port 1000 ssh2",
		"Starting session: forced-command (config) 'internal-sftp' for zed from 192.0.2.7 port 1000 id 0",
		"Accepted publickey for amy from 192.0.2.8 port 1001 ssh2",
		"Starting session: forced-command (config) 'internal-sftp' for amy from 192.0.2.8 port 1001 id 0",
	), "update", "--input", "-")
	if err != nil || !strings.Contains(out, "Read 4 journal entries, recorded 2 SFTP logins.") {
		t.Fatalf("update: %q, %v", out, err)
	}

	order := func(out string) string {
		var names []string
		for _, line := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
			names = append(names, strings.SplitN(strings.Fields(line)[0], ",", 2)[0])
		}
		return strings.Join(names, " ")
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "amy zed"},
		{[]string{"list", "--sort", "first"}, "zed amy"},
		{[]string{"list", "-s", "last", "-r"}, "amy zed"},
		{[]string{"list", "--format", "csv", "--reverse"}, "zed amy"},
	} {
		out, err := run("", tt.args...)
		if err != nil {
			t.Fatalf("%v: %v", tt.args, err)
		}
		if got := order(out); got != tt.want {
			t.Errorf("%v: order %q, want %q\n%s", tt.args, got, tt.want, out)
		}
	}

	out, _ = run("", "list", "-f", "csv")
	if !strings.HasPrefix(out, "user,first_login,last_login,method,last_ip\namy,") {
		t.Errorf("csv:\n%s", out)
	}

	out, err = run("", "show", "amy")
	if err != nil || !strings.Contains(out, "Last method:  publickey") || !strings.Contains(out, "192.0.2.8") {
		t.Errorf("show amy: %v\n%s", err, out)
	}
	if _, err := run("", "show", "nobody"); err == nil {
		t.Error("show nobody succeeded")
	}
	if _, err := run("", "list", "--sort", "ip"); err == nil {
		t.Error("list --sort ip succeeded")
	}
	if _, err := run("", "list", "--format", "json"); err == nil {
		t.Error("list --format json succeeded")
	}
}

func TestOpenCreatesFolder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "sub", dbName)
	s, err := openStore(path, false)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	for p, want := range map[string]os.FileMode{filepath.Dir(path): 0o750, path: 0o600} {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		// The umask can only remove bits.
		if got := fi.Mode().Perm(); got&^want != 0 {
			t.Errorf("%s mode = %v, want at most %v", p, got, want)
		}
	}
}

func TestDBPathDefault(t *testing.T) {
	t.Setenv(dbEnv, "")
	if got := dbPathDefault(); got != defaultDBPath {
		t.Errorf("without %s: %q, want %q", dbEnv, got, defaultDBPath)
	}
	t.Setenv(dbEnv, "/tmp/x.db")
	if got := dbPathDefault(); got != "/tmp/x.db" {
		t.Errorf("with %s: %q", dbEnv, got)
	}
}

// TestUpdateRealSession replays a whole session as an OpenSSH server with
// ForceCommand "internal-sftp -l INFO" logged it, [postauth] suffixes included.
func TestUpdateRealSession(t *testing.T) {
	s := newTestStore(t)
	mustUpdate(t, s, journal(t, 0,
		"Connection from 192.168.1.213 port 33971 on 192.168.1.10 port 22",
		"Accepted password for testuser from 192.168.1.213 port 33971 ssh2",
		"pam_unix(sshd:session): session opened for user testuser by (uid=0)",
		"User child is on pid 378946",
		`Changed root directory to "/srv/ftp/edi/testuser" [postauth]`,
		"Starting session: forced-command (config) 'internal-sftp -l INFO' for testuser from 192.168.1.213 port 33971 id 0 [postauth]",
		"session opened for local user testuser from [192.168.1.213] [postauth]",
		`opendir "/outbox" [postauth]`,
		`closedir "/outbox" [postauth]`,
		"session closed for local user testuser from [192.168.1.213] [postauth]",
		"Close session: user testuser from 192.168.1.213 port 33971 id 0 [postauth]",
		"Received disconnect from 192.168.1.213 port 33971:11: The user disconnected the application [postauth]",
		"Disconnected from user testuser 192.168.1.213 port 33971 [postauth]",
		"pam_unix(sshd:session): session closed for user testuser",
	), 1)
	u, ips, ok, err := s.user(context.Background(), "testuser")
	if err != nil || !ok {
		t.Fatalf("user(testuser) = ok %v, err %v", ok, err)
	}
	if !u.FirstLogin.Equal(at(1)) || !u.LastLogin.Equal(at(1)) || u.LastMethod != "password" ||
		u.LastIP != "192.168.1.213" || len(ips) != 1 {
		t.Errorf("testuser = %+v, ips %+v", u, ips)
	}
}
