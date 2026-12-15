#!/bin/sh
# Called in the background by an existing, reviewed privileged boot entry.
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
boot=/data/id6x-traffic-v1/boot
unit=id6x-traffic-v1-bootstrap.service
[ "$(id -u)" = 0 ] && [ -f "$boot/enabled" ] && [ -r "$boot/worker.sh" ] || exit 0

state=$(/bin/systemctl show -p ActiveState "$unit" 2>/dev/null)
case "$state" in ActiveState=activating|ActiveState=active) exit 0;; esac
write_result() {
    umask 022
    file=$(mktemp /run/.id6x-traffic-autostart.XXXXXX) || return 1
    if ! printf '%s\n' "$1" > "$file" || ! chmod 0644 "$file" ||
        ! mv -f "$file" /run/id6x-traffic-autostart-result; then
        rm -f "$file"
        return 1
    fi
}
if ! /data/id6x-traffic-v1/light-receiver -autostart boot-allowed; then
    write_result failed || :
    exit 0
fi
write_result queued || :
if ! /usr/bin/systemd-run --no-block --unit="$unit" --property=Type=oneshot \
    --property=Restart=no --property=TimeoutStartSec=120s \
    /bin/sh "$boot/worker.sh"; then
    echo 'Traffic-light bootstrap was not queued' >&2
    write_result failed || :
fi
# This trigger is optional and must never fail the original WLAN service.
exit 0
