#!/bin/sh
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
root=/data/id6x-traffic-v1
unit=id6x-traffic-v1-bootstrap.service
[ "$(id -u)" = 0 ] || exit 3

rm -f "$root/boot/enabled"
failed=0
if load=$(/bin/systemctl show -p LoadState "$unit"); then
    if [ "$load" != LoadState=not-found ]; then
        /bin/systemctl stop "$unit" || failed=1
    fi
elif [ "$load" != LoadState=not-found ]; then
    failed=1
fi
/bin/sh "$root/control.sh" stop || failed=1
exit "$failed"
