package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestInactiveUsers(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	us := []user{
		{Name: "today", LastLogin: now.Add(-time.Hour)},
		{Name: "edge", LastLogin: now.AddDate(0, 0, -30)}, // exactly 30 days: still active
		{Name: "old", LastLogin: now.AddDate(0, 0, -30).Add(-time.Second)},
		{Name: "ancient", LastLogin: now.AddDate(-1, 0, 0)},
	}
	var names []string
	for _, u := range inactiveUsers(us, now, 30) {
		names = append(names, u.Name)
	}
	if got := strings.Join(names, " "); got != "old ancient" {
		t.Errorf("inactive for 30 days: %q, want \"old ancient\"", got)
	}
}

// TestListInactive runs "list --inactive" against logins relative to now.
func TestListInactive(t *testing.T) {
	db := filepath.Join(t.TempDir(), dbName)
	now := time.Now()
	var j strings.Builder
	for i, l := range []struct {
		user string
		ago  int // days
	}{{"recent", 2}, {"stale", 40}, {"gone", 400}} {
		for k, msg := range []string{
			"Accepted password for " + l.user + " from 192.0.2.1 port " + strconv.Itoa(1000+i) + " ssh2",
			"Starting session: forced-command (config) 'internal-sftp' for " + l.user + " from 192.0.2.1 port " + strconv.Itoa(1000+i) + " id 0",
		} {
			line, _ := json.Marshal(map[string]string{
				"__CURSOR":             "c" + strconv.Itoa(2*i+k),
				"__REALTIME_TIMESTAMP": strconv.FormatInt(now.AddDate(0, 0, -l.ago).UnixMicro(), 10),
				"MESSAGE":              msg,
			})
			j.Write(line)
			j.WriteByte('\n')
		}
	}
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
	if _, err := run(j.String(), "update", "--input", "-"); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"list"}, "gone recent stale"},
		{[]string{"list", "--inactive", "30"}, "gone stale"},
		{[]string{"list", "-i", "30", "--sort", "last", "-r"}, "stale gone"},
		{[]string{"list", "-i", "365", "-f", "csv"}, "gone"},
		{[]string{"list", "-i", "1000"}, ""},
	} {
		out, err := run("", tt.args...)
		if err != nil {
			t.Fatalf("%v: %v", tt.args, err)
		}
		var names []string
		for _, line := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
			names = append(names, strings.SplitN(strings.Fields(line)[0], ",", 2)[0])
		}
		if got := strings.Join(names, " "); got != tt.want {
			t.Errorf("%v: %q, want %q\n%s", tt.args, got, tt.want, out)
		}
	}
	if _, err := run("", "list", "--inactive", "-5"); err == nil {
		t.Error("list --inactive -5 succeeded")
	}
}
