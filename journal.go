package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// sshdIdentifiers are the SYSLOG_IDENTIFIER values sshd logs under. OpenSSH
// 9.8 split the per-connection work into sshd-session, and 10.0 split
// authentication out again into sshd-auth; older versions log everything as
// sshd.
var sshdIdentifiers = []string{"sshd", "sshd-session", "sshd-auth"}

// journalEntry is the part of one `journalctl -o json` record that we use.
type journalEntry struct {
	Cursor   string          `json:"__CURSOR"`
	Realtime string          `json:"__REALTIME_TIMESTAMP"`
	Message  json.RawMessage `json:"MESSAGE"`
}

// time returns when the entry was logged.
func (e journalEntry) time() (time.Time, error) {
	us, err := strconv.ParseInt(e.Realtime, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("bad __REALTIME_TIMESTAMP %q", e.Realtime)
	}
	return time.UnixMicro(us), nil
}

// message returns MESSAGE as text. journalctl writes a message that is not
// valid UTF-8 as an array of byte values instead of a string.
func (e journalEntry) message() string {
	var s string
	if json.Unmarshal(e.Message, &s) == nil {
		return s
	}
	var bs []byte
	var nums []int
	if json.Unmarshal(e.Message, &nums) == nil {
		for _, n := range nums {
			bs = append(bs, byte(n))
		}
	}
	return string(bs)
}

var (
	// Logged by sshd when authentication succeeds, e.g.
	// "Accepted publickey for alice from 192.0.2.7 port 50122 ssh2: ED25519 SHA256:...".
	acceptedRE = regexp.MustCompile(`^Accepted (\S+) for (\S+) from (\S+) port (\d+)`)

	// Logged at LogLevel VERBOSE when a session starts, e.g.
	// "Starting session: forced-command (config) 'internal-sftp' for alice from 192.0.2.7 port 50122 id 0 [postauth]".
	// The post-authentication child's messages reach the journal through the
	// monitor process, which appends " [postauth]". The description is greedy
	// so that " for " inside a quoted command does not end it early.
	sessionRE = regexp.MustCompile(`^Starting session: (.*) for (\S+) from (\S+) port (\d+) id \d+(?: \[postauth\])?$`)
)

// connKey identifies one SSH connection. The "Accepted" and "Starting
// session" lines come from different processes, so the PID can't link them;
// the user, client address and client port can.
type connKey struct {
	User, IP string
	Port     int
}

// accepted is a parsed "Accepted" line.
type accepted struct {
	connKey
	Method string
}

// sftpSession is a parsed "Starting session" line for internal-sftp.
type sftpSession struct {
	connKey
}

// parseMessage recognizes the two sshd messages we track. It returns an
// *accepted, an *sftpSession, or nil for anything else, including sessions
// that are not internal-sftp.
func parseMessage(msg string) any {
	if m := acceptedRE.FindStringSubmatch(msg); m != nil {
		port, err := strconv.Atoi(m[4])
		if err != nil {
			return nil
		}
		return &accepted{connKey{User: m[2], IP: m[3], Port: port}, m[1]}
	}
	if m := sessionRE.FindStringSubmatch(msg); m != nil {
		if !strings.Contains(m[1], "'internal-sftp") {
			return nil
		}
		port, err := strconv.Atoi(m[4])
		if err != nil {
			return nil
		}
		return &sftpSession{connKey{User: m[2], IP: m[3], Port: port}}
	}
	return nil
}

// journalctlArgs returns the arguments for reading sshd's entries after
// cursor. They must work with systemd 219 (EL7), so newer options such as
// --output-fields (236) can't be used; unneeded fields are ignored instead.
func journalctlArgs(cursor string) []string {
	args := []string{"--output=json", "--no-pager", "--quiet"}
	if cursor != "" {
		args = append(args, "--after-cursor="+cursor)
	}
	for _, id := range sshdIdentifiers {
		args = append(args, "SYSLOG_IDENTIFIER="+id)
	}
	return args
}

// readJournal runs journalctl for sshd's entries after cursor (all entries if
// cursor is empty) and passes its JSON output to fn. journalctl's warnings,
// such as missing permission to read the system journal, go to stderr.
func readJournal(ctx context.Context, cursor string, fn func(io.Reader) error) error {
	cmd := exec.CommandContext(ctx, "journalctl", journalctlArgs(cursor)...)
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("running journalctl: %w", err)
	}
	if err := fn(out); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("journalctl: %w", err)
	}
	return nil
}
