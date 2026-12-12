# sftp-usage

Tracks logins of SFTP-only (`internal-sftp`) users on Linux by reading sshd's
entries in the systemd journal into a SQLite database. For each user it keeps
the first and last login, the authentication method and source address of the
last login, and the last login from every address the user has used.

It is pure Go (SQLite via `modernc.org/sqlite`), so it builds with
`CGO_ENABLED=0`. It reads the journal by running `journalctl`.

## Install

Each [release](https://github.com/nvergottini/sftp-usage/releases) has RPMs
and `.tar.gz` archives for x86_64 (amd64) and aarch64 (arm64), plus a SHA-256
checksums file. The binaries are static and run on EL7 and later.

### RPM (EL7 and later)

```sh
sudo yum install ./sftp-usage-1.0.1-1.x86_64.rpm
sudo systemctl enable sftp-usage.timer
sudo systemctl start sftp-usage.timer
```

The RPM installs:

| Path | Contents |
| --- | --- |
| `/usr/bin/sftp-usage` | the program |
| `/usr/lib/systemd/system/sftp-usage.{service,timer}` | hourly `update` (the timer is not enabled automatically) |
| `/usr/share/doc/sftp-usage/README.md` | this README |
| `/usr/share/licenses/sftp-usage/` | `LICENSE` and `THIRD_PARTY_NOTICES.txt` |
| `/var/lib/sftp-usage/` | the database folder |

Removing the package stops and disables the timer but keeps the database.
The packages are not signed.

### Archive

The archive holds the binary, this README, the systemd units, `LICENSE`, and
the licenses of the software built into the binary
(`THIRD_PARTY_NOTICES.txt`).

```sh
tar -xzf sftp-usage_v1.0.1_linux_amd64.tar.gz
cd sftp-usage_v1.0.1_linux_amd64
```

Then follow [Hourly updates with systemd](#hourly-updates-with-systemd) from
that folder.

## sshd setup

sshd must log at `VERBOSE` and run SFTP users with a forced `internal-sftp`
command, which is what makes the session show up as `internal-sftp` in the log:

```
LogLevel VERBOSE

Match Group sftponly
    ForceCommand internal-sftp
    ChrootDirectory %h
```

A login is recorded from these two lines, matched by user, address and port:

```
Accepted publickey for alice from 192.0.2.7 port 50122 ssh2: ED25519 SHA256:...
Starting session: forced-command (config) 'internal-sftp' for alice from 192.0.2.7 port 50122 id 0
```

`Subsystem sftp internal-sftp` without `ForceCommand` logs
`Starting session: subsystem 'sftp'`, which doesn't name `internal-sftp`, so
those sessions are not counted.

## Usage

```sh
sudo sftp-usage update              # read new journal entries
sudo sftp-usage list                # table sorted by user
sudo sftp-usage list --sort last -r # most recent login first; --sort user|first|last
sudo sftp-usage list --format csv
sudo sftp-usage list --inactive 90  # only users with no login in the last 90 days
sudo sftp-usage show alice          # one user, with every source address
sftp-usage version
```

The database is `/var/lib/sftp-usage/sftp-usage.db`. Set `SFTP_USAGE_DB` or
pass `--db` to use another file (`--db` wins). `update` creates the folder if
it is missing. The folder and database are readable only by their owner (root
when the timer runs `update`), so run `list` and `show` with `sudo`.

`update` saves its journal position, so each run reads only new entries.
`update --input FILE` reads saved `journalctl -o json` output instead (for
example, from another host) without changing that position.

## Hourly updates with systemd

For an archive install, `contrib/systemd` has a service that runs `sftp-usage update` as root and a
timer that starts it every hour (and after boot, if a run was missed):

```sh
sudo install -m 0755 sftp-usage /usr/local/bin/
sudo install -m 0644 contrib/systemd/sftp-usage.{service,timer} /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable sftp-usage.timer
sudo systemctl start sftp-usage.timer
```

(`systemctl enable --now` does both in one command, but needs systemd 220 or
later; EL7 has 219.)

To check on it:

```sh
systemctl list-timers sftp-usage.timer     # next and last run
journalctl -u sftp-usage.service           # output of each run
sudo systemctl start sftp-usage.service    # update now
```

If the binary is not in `/usr/local/bin` (the RPM's units already use
`/usr/bin`), or you want a different schedule,
override the units with `sudo systemctl edit sftp-usage.service` (set
`ExecStart=` empty, then the new path) or `sudo systemctl edit
sftp-usage.timer` (set `OnCalendar=` empty, then the new schedule).
Runs only need to be frequent enough that the journal doesn't discard sshd's
entries between them.

## Build

```sh
CGO_ENABLED=0 go build -o sftp-usage .
go test ./...
```

## License

MIT. See [LICENSE](LICENSE).
