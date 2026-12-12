#!/usr/bin/env bash
# Builds the sftp-usage RPM from an already built binary.
#
#   packaging/build-rpm.sh BINARY NOTICES TAG GOARCH OUTDIR
#
# BINARY is the linux/GOARCH sftp-usage binary, NOTICES its
# THIRD_PARTY_NOTICES.txt, and TAG the release tag (v1.2.3; the RPM version
# drops the "v"). Run from the repository root with nfpm on PATH.
set -euo pipefail

if [ $# -ne 5 ]; then
	echo "usage: $0 BINARY NOTICES TAG GOARCH OUTDIR" >&2
	exit 2
fi
binary=$1 notices=$2 tag=$3 goarch=$4 outdir=$5

mkdir -p "$outdir"
outdir=$(cd "$outdir" && pwd)

stage=$(mktemp -d)
trap 'rm -r -- "$stage"' EXIT
cp "$binary" "$stage/sftp-usage"
cp "$notices" "$stage/THIRD_PARTY_NOTICES.txt"
cp README.md LICENSE contrib/systemd/sftp-usage.timer packaging/nfpm.yaml "$stage/"
cp -r packaging/scripts "$stage/"
# The packaged binary is in /usr/bin, not /usr/local/bin.
sed 's|^ExecStart=/usr/local/bin/|ExecStart=/usr/bin/|' contrib/systemd/sftp-usage.service > "$stage/sftp-usage.service"
grep -q '^ExecStart=/usr/bin/sftp-usage ' "$stage/sftp-usage.service"

cd "$stage"
VERSION=${tag#v} GOARCH=$goarch nfpm package --config nfpm.yaml --packager rpm --target "$outdir"
