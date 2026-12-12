#!/bin/sh
# $1 is 0 when the package is being erased, 1 or more on upgrade.
# (systemctl disable --now needs systemd 220; EL7 has 219.)
if [ "$1" -eq 0 ]; then
	systemctl --no-reload disable sftp-usage.timer >/dev/null 2>&1 || :
	systemctl stop sftp-usage.timer sftp-usage.service >/dev/null 2>&1 || :
fi
