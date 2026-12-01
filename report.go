package main

import (
	"cmp"
	"encoding/csv"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"
	"time"
)

const tableTime = "2006-01-02 15:04:05 MST"

// sortUsers sorts us in place by "user", "first" or "last", then by name.
func sortUsers(us []user, by string, reverse bool) error {
	var key func(a, b user) int
	switch by {
	case "user":
		key = func(a, b user) int { return 0 }
	case "first":
		key = func(a, b user) int { return a.FirstLogin.Compare(b.FirstLogin) }
	case "last":
		key = func(a, b user) int { return a.LastLogin.Compare(b.LastLogin) }
	default:
		return fmt.Errorf("invalid sort %q: use user, first or last", by)
	}
	slices.SortFunc(us, func(a, b user) int {
		c := cmp.Or(key(a, b), strings.Compare(a.Name, b.Name))
		if reverse {
			return -c
		}
		return c
	})
	return nil
}

// inactiveUsers returns the users whose last login is more than days days
// before now. Days are calendar days, so a DST change doesn't shift the
// cutoff by an hour.
func inactiveUsers(us []user, now time.Time, days int) []user {
	cutoff := now.AddDate(0, 0, -days)
	var out []user
	for _, u := range us {
		if u.LastLogin.Before(cutoff) {
			out = append(out, u)
		}
	}
	return out
}

var listHeader = []string{"USER", "FIRST LOGIN", "LAST LOGIN", "METHOD", "LAST IP"}

func writeTable(w io.Writer, us []user) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(listHeader, "\t"))
	for _, u := range us {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", u.Name,
			u.FirstLogin.Local().Format(tableTime), u.LastLogin.Local().Format(tableTime),
			u.LastMethod, u.LastIP)
	}
	return tw.Flush()
}

func writeCSV(w io.Writer, us []user) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"user", "first_login", "last_login", "method", "last_ip"})
	for _, u := range us {
		cw.Write([]string{u.Name,
			u.FirstLogin.Local().Format(time.RFC3339), u.LastLogin.Local().Format(time.RFC3339),
			u.LastMethod, u.LastIP})
	}
	cw.Flush()
	return cw.Error()
}

func writeUser(w io.Writer, u user, ips []ipLogin) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintf(tw, "User:\t%s\n", u.Name)
	fmt.Fprintf(tw, "First login:\t%s\n", u.FirstLogin.Local().Format(tableTime))
	fmt.Fprintf(tw, "Last login:\t%s\n", u.LastLogin.Local().Format(tableTime))
	fmt.Fprintf(tw, "Last method:\t%s\n", u.LastMethod)
	fmt.Fprintf(tw, "Last IP:\t%s\n", u.LastIP)
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w)
	tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "IP ADDRESS\tLAST LOGIN")
	for _, ip := range ips {
		fmt.Fprintf(tw, "%s\t%s\n", ip.IP, ip.LastLogin.Local().Format(tableTime))
	}
	return tw.Flush()
}
