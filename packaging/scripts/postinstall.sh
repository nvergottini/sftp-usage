#!/bin/sh
# $1 is 1 on install, 2 or more on upgrade. The timer is not enabled here;
# that is left to the administrator.
systemctl daemon-reload >/dev/null 2>&1 || :
