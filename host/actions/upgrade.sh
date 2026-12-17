#: upgrade <component> [version] | back up, upgrade, wait for health, roll back if unhealthy
#: job <component> | state of that upgrade (running, ok, failed, rolled-back) and its last log lines
# Components are the recipes in /etc/fixctl/upgrades.d/. Needs passwordless sudo.
# shellcheck shell=bash disable=SC2154
recipe() { [[ ${1:-} =~ ^[a-z][a-z0-9-]*$ && -r $conf_dir/upgrades.d/$1.sh ]] || refuse "no upgrade recipe '${1:-}'"; }
action_upgrade() {
    recipe "${1:-}"
    local job=fixctl-upgrade-$1
    if systemctl is-active -q "$job"; then echo "already running: job $1"; return; fi
    sudo -n systemctl reset-failed "$job" 2>/dev/null || true
    sudo -n systemd-run --unit="$job" --collect --quiet "$here/upgrade" "$@"
    echo "started; poll with: job $1 (and wait in between)"
}
action_job() {
    recipe "${1:-}"
    echo "status: $(cat "/var/log/fixctl/$1.status" 2>/dev/null || echo 'never run')"
    { tail -n 25 "/var/log/fixctl/$1.log" 2>/dev/null || true; } | redact
}
