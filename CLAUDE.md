# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```sh
CGO_ENABLED=0 go build -o sftp-usage .   # build (binary is gitignored)
go test ./...                            # no journal or sshd needed
go vet ./... && gofmt -l .               # lint
./sftp-usage --db ./sftp-usage.db update --input saved.json   # local run; the default path needs root
```

## Architecture

Single `main` package; Cobra for the CLI, `modernc.org/sqlite` (pure Go, keep `CGO_ENABLED=0` working).

- `main.go`: Cobra commands `update`, `list`, `show`, `version`, and the persistent `--db` flag (default `$SFTP_USAGE_DB`, else `/var/lib/sftp-usage/sftp-usage.db`).
- `journal.go`: runs `journalctl -o json --after-cursor=...` (options must exist in systemd 219 for EL7; `TestJournalctlArgs` pins them) filtered to the `sshd`, `sshd-session` and `sshd-auth` identifiers (OpenSSH 9.8 and 10.0 split sshd into those), decodes entries (MESSAGE may be a byte array when not UTF-8), and `parseMessage` recognizes "Accepted <method> for ..." and "Starting session: ... 'internal-sftp...' for ...".
- `store.go`: schema (`users`, `user_ips`, `pending_auth`, `state`; times in Unix microseconds; `PRAGMA user_version` for migrations) and `update`, which applies a whole journal read plus the new cursor in one transaction.
- `report.go`: table, CSV and single-user output.
- `.github/workflows/release.yml`: on a published release (or a manual run with a tag), runs gofmt/vet/tests, builds static linux/amd64 and linux/arm64 binaries with `-X main.version=$TAG`, and uploads `.tar.gz` archives (binary, `LICENSE`, README, `contrib/systemd/`, and `THIRD_PARTY_NOTICES.txt` from `.github/third-party-notices.sh`) plus a checksums file with `gh release upload --clobber`. The notices script includes every `LICENSE*`/`COPYING*`/`NOTICE*`/`PATENTS` file of the Go root and each linked module (cobra uses `LICENSE.txt`; modernc modules have several) and fails if a module has none. Locally, set `GO_LICENSE_DIR` if your Go install keeps its license outside `GOROOT` (Arch: `/usr/share/licenses/go`).
- `packaging/`: the RPM. `build-rpm.sh` (used by the release workflow; needs `nfpm` on PATH) stages a prebuilt binary and its notices, rewrites the unit's `ExecStart` from `/usr/local/bin` to `/usr/bin`, and runs nfpm with `nfpm.yaml`. RPM version is the tag without `v`. Compression must stay gzip (EL7's rpm can't read zstd). The package owns `/var/lib/sftp-usage` but not the database, so erasing keeps the data. Scriptlets in `packaging/scripts/` only run `daemon-reload` and, on erase, disable and stop the timer; they must work with systemd 219 (no `--now`).
- `contrib/systemd/`: oneshot service (root; `update` creates the default folder itself) and an hourly timer. Directives must work with systemd 219 (EL7): no `StateDirectory=` or `ProtectSystem=strict`. Keep `ExecStart` and the default database path in step with the README.

Things that aren't obvious from a quick read:

- The "Accepted" and "Starting session" lines come from different sshd processes, so they are linked by (user, IP, port), not PID. Accepted lines wait in `pending_auth`, which persists across updates (an update can end between the two lines) and is pruned an hour after the newest entry read. Pending rows are not deleted on match, so every session of a multiplexed connection gets the right method.
- The login time is the Accepted line's time. A session with no Accepted line is recorded with method `unknown`.
- Upserts use min/max so entries applied out of order (e.g. `--input`) never move first/last login the wrong way. `--input` never saves the cursor, because a cursor from another journal would be meaningless to the local one.
- `update` creates the database folder (0750) if missing and the database with mode 0600 because it holds client addresses. `list`/`show` open it read-only and fail if it doesn't exist rather than creating it.
