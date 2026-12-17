#: disk-usage | biggest folders (two levels)
#: reboot | reboot this host in one minute
# Both need passwordless sudo.
# shellcheck shell=bash
action_disk_usage() { { sudo -n timeout 90 du -xh --max-depth=2 / 2>/dev/null || echo "(stopped after 90 s: partial)" >&2; } | sort -rh | head -n 25; }
action_reboot() {
    sudo -n systemd-run --unit=fixctl-reboot --collect --quiet --on-active=60 systemctl reboot
    echo "reboot in 60 s; wait about 3 minutes, then check the monitoring"
}
