#!/bin/sh
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH
root=/data/id6x-traffic-v1
enabled=$root/boot/enabled
result=failed
save_result() {
    umask 022
    file=$(mktemp /run/.id6x-traffic-autostart.XXXXXX) || return 1
    if ! printf '%s\n' "$1" > "$file" || ! chmod 0644 "$file" ||
        ! mv -f "$file" /run/id6x-traffic-autostart-result; then
        rm -f "$file"
        return 1
    fi
}
trap 'save_result "$result" || :' EXIT

uptime_seconds() {
    IFS=' ' read -r elapsed rest < /proc/uptime
    printf '%s\n' "${elapsed%%.*}"
}

deadline=$(($(uptime_seconds) + 90))
save_result waiting || :
while [ -f "$enabled" ]; do
    if [ "$(uptime_seconds)" -ge "$deadline" ]; then
        echo 'START_WAIT_TIMEOUT starter exited; manual start remains available' >&2
        exit 0
    fi
    if /bin/sh "$root/control.sh" start --boot; then
        result=ready
        exit 0
    else
        rc=$?
    fi
    [ -f "$enabled" ] || break
    case "$rc" in
        4) sleep 3;;
        *) exit "$rc";;
    esac
done
result=idle
