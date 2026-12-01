// Command sftp-usage tracks logins of internal-sftp users by reading sshd's
// entries in the systemd journal into a SQLite database.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"
)

const (
	dbName = "sftp-usage.db"
	// defaultDBPath is where the database lives unless SFTP_USAGE_DB or --db
	// says otherwise. update creates its folder.
	defaultDBPath = "/var/lib/sftp-usage/" + dbName
	dbEnv         = "SFTP_USAGE_DB"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := newRootCmd().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "sftp-usage:", err)
		os.Exit(1)
	}
}

// dbPathDefault is the --db default: $SFTP_USAGE_DB if set, else defaultDBPath.
func dbPathDefault() string {
	if p := os.Getenv(dbEnv); p != "" {
		return p
	}
	return defaultDBPath
}

func newRootCmd() *cobra.Command {
	var dbPath string
	root := &cobra.Command{
		Use:           "sftp-usage",
		Short:         "Track logins of internal-sftp users from the systemd journal",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.CompletionOptions.HiddenDefaultCmd = true
	root.PersistentFlags().StringVar(&dbPath, "db", dbPathDefault(), "database `file` (or set "+dbEnv+")")

	root.AddCommand(newUpdateCmd(&dbPath), newListCmd(&dbPath), newShowCmd(&dbPath), newVersionCmd())
	return root
}

func newUpdateCmd(dbPath *string) *cobra.Command {
	var input string
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Read new sshd journal entries into the database",
		Long: `Read sshd's journal entries since the last update and record each
internal-sftp login. The first update reads the whole journal.

Reading the system journal needs root or membership in the systemd-journal
(or adm) group.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openStore(*dbPath, false)
			if err != nil {
				return err
			}
			defer s.Close()
			ctx := cmd.Context()

			var st updateStats
			if input != "" {
				r := cmd.InOrStdin()
				if input != "-" {
					f, err := os.Open(input)
					if err != nil {
						return err
					}
					defer f.Close()
					r = f
				}
				st, err = s.update(ctx, r, false)
			} else {
				var cursor string
				cursor, err = s.cursor()
				if err != nil {
					return err
				}
				err = readJournal(ctx, cursor, func(r io.Reader) error {
					var err error
					st, err = s.update(ctx, r, true)
					return err
				})
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Read %d journal entries, recorded %d SFTP logins.\n", st.Entries, st.Logins)
			return nil
		},
	}
	cmd.Flags().StringVar(&input, "input", "",
		"read `file` (\"-\" for stdin) of journalctl -o json output instead of the system journal; the saved journal position is not changed")
	return cmd
}

func newListCmd(dbPath *string) *cobra.Command {
	var sortBy, format string
	var reverse bool
	var inactive int
	cmd := &cobra.Command{
		Use:   "list",
		Short: "List all users with their first and last logins",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if format != "table" && format != "csv" {
				return fmt.Errorf("invalid format %q: use table or csv", format)
			}
			if inactive < 0 {
				return fmt.Errorf("invalid --inactive %d: use a number of days above 0", inactive)
			}
			s, err := openStore(*dbPath, true)
			if err != nil {
				return err
			}
			defer s.Close()
			us, err := s.users(cmd.Context())
			if err != nil {
				return err
			}
			if inactive > 0 {
				us = inactiveUsers(us, time.Now(), inactive)
			}
			if err := sortUsers(us, sortBy, reverse); err != nil {
				return err
			}
			if format == "csv" {
				return writeCSV(cmd.OutOrStdout(), us)
			}
			return writeTable(cmd.OutOrStdout(), us)
		},
	}
	cmd.Flags().StringVarP(&sortBy, "sort", "s", "user", "sort by `field`: user, first or last (login)")
	cmd.Flags().BoolVarP(&reverse, "reverse", "r", false, "reverse the sort order")
	cmd.Flags().StringVarP(&format, "format", "f", "table", "output `format`: table or csv")
	cmd.Flags().IntVarP(&inactive, "inactive", "i", 0, "show only users whose last login was more than `N` days ago")
	return cmd
}

func newShowCmd(dbPath *string) *cobra.Command {
	return &cobra.Command{
		Use:   "show USER",
		Short: "Show everything recorded for one user, including every source address",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openStore(*dbPath, true)
			if err != nil {
				return err
			}
			defer s.Close()
			u, ips, ok, err := s.user(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if !ok {
				return fmt.Errorf("no SFTP logins recorded for user %q", args[0])
			}
			return writeUser(cmd.OutOrStdout(), u, ips)
		},
	}
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintln(cmd.OutOrStdout(), versionString())
		},
	}
}
