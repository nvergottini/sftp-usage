package main

import (
	"reflect"
	"testing"
)

func TestParseMessage(t *testing.T) {
	tests := []struct {
		msg  string
		want any
	}{
		{"Accepted password for alice from 192.0.2.7 port 50122 ssh2",
			&accepted{connKey{"alice", "192.0.2.7", 50122}, "password"}},
		{"Accepted publickey for bob from 2001:db8::5 port 41000 ssh2: ED25519 SHA256:abc",
			&accepted{connKey{"bob", "2001:db8::5", 41000}, "publickey"}},
		{"Starting session: forced-command (config) 'internal-sftp' for alice from 192.0.2.7 port 50122 id 0",
			&sftpSession{connKey{"alice", "192.0.2.7", 50122}}},
		{"Starting session: forced-command (config) 'internal-sftp -d /upload for x' for alice from 192.0.2.7 port 50122 id 1",
			&sftpSession{connKey{"alice", "192.0.2.7", 50122}}},
		{"Starting session: forced-command (key-option) 'internal-sftp -R' for carol from 198.51.100.1 port 22022 id 0",
			&sftpSession{connKey{"carol", "198.51.100.1", 22022}}},
		{"Starting session: forced-command (config) 'internal-sftp -l INFO' for testuser from 192.168.1.213 port 33971 id 0 [postauth]",
			&sftpSession{connKey{"testuser", "192.168.1.213", 33971}}},
		{"Starting session: shell on pts/0 for alice from 192.0.2.7 port 50122 id 0", nil},
		{"Starting session: shell on pts/0 for alice from 192.0.2.7 port 50122 id 0 [postauth]", nil},
		{"Starting session: subsystem 'sftp' for alice from 192.0.2.7 port 50122 id 0", nil},
		{"Failed password for alice from 192.0.2.7 port 50122 ssh2", nil},
		{"Accepted password for alice from 192.0.2.7 port x ssh2", nil},
	}
	for _, tt := range tests {
		if got := parseMessage(tt.msg); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("parseMessage(%q) = %#v, want %#v", tt.msg, got, tt.want)
		}
	}
}

func TestEntryMessageBytes(t *testing.T) {
	e := journalEntry{Message: []byte(`[65,99,99,255]`)}
	if got := e.message(); got != "Acc\xff" {
		t.Errorf("message() = %q", got)
	}
}

// TestJournalctlArgs pins the journalctl command line. Every option must
// exist in systemd 219, the version on EL7.
func TestJournalctlArgs(t *testing.T) {
	ids := []string{"SYSLOG_IDENTIFIER=sshd", "SYSLOG_IDENTIFIER=sshd-session", "SYSLOG_IDENTIFIER=sshd-auth"}
	tests := []struct {
		cursor string
		want   []string
	}{
		{"", append([]string{"--output=json", "--no-pager", "--quiet"}, ids...)},
		{"s=abc;i=1", append([]string{"--output=json", "--no-pager", "--quiet", "--after-cursor=s=abc;i=1"}, ids...)},
	}
	for _, tt := range tests {
		if got := journalctlArgs(tt.cursor); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("journalctlArgs(%q) = %q, want %q", tt.cursor, got, tt.want)
		}
	}
}
