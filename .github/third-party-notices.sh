#!/usr/bin/env bash
# Prints license notices for everything compiled into the sftp-usage binary
# for the current GOOS/GOARCH: the Go standard library and each third-party
# module the build uses. Every LICENSE*, COPYING*, NOTICE* and PATENTS file at
# a module's root is included, since some modules (e.g. cobra's LICENSE.txt,
# modernc's LICENSE-SQLITE) don't use a plain LICENSE file. A module with no
# license file is an error.
#
# GO_LICENSE_DIR overrides where the Go license is read from, for Go installs
# (such as some Linux distribution packages) that keep it outside GOROOT.
set -euo pipefail

print_licenses() { # name version dir
	local found=0 f
	printf '\n==== %s %s ====\n' "$1" "$2"
	for f in "$3"/*; do
		case "$(basename "$f")" in
		LICENSE* | LICENCE* | COPYING* | NOTICE* | PATENTS*)
			[ -f "$f" ] || continue
			printf '\n---- %s ----\n\n' "$(basename "$f")"
			cat "$f"
			found=1
			;;
		esac
	done
	if [ "$found" = 0 ]; then
		echo "no license file found for $1 $2 in $3" >&2
		return 1
	fi
}

echo "sftp-usage includes the following third-party software."
print_licenses "Go standard library" "$(go env GOVERSION)" "${GO_LICENSE_DIR:-$(go env GOROOT)}"
go list -deps -f '{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}} {{.Dir}}{{end}}{{end}}' . |
	sort -u |
	while read -r path ver dir; do
		print_licenses "$path" "$ver" "$dir"
	done
