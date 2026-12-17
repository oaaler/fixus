#: upgrade <component> [version] | back up, upgrade, wait for health, roll back if unhealthy
#: job <component> | state of that upgrade (running, ok, failed, rolled-back) and its last log lines
# Components are the recipes in /etc/fixctl/upgrades.d/. Needs passwordless sudo.
# shellcheck shell=bash disable=SC2154
recipe() { [[ ${1:-} =~ ^[a-z][a-z0-9-]*$ && -r $conf_dir/upgrades.d/$1.sh ]] || refuse "no upgrade recipe '${1:-}'"; }
action_upgrade() {
    recipe "${1:-}"
    local job=fixctl-upgrade-$1 began; began=$(date +%s)
    if systemctl is-active -q "$job"; then echo "already running: job $1"; return; fi
    sudo -n systemctl reset-failed "$job" 2>/dev/null || true
    sudo -n systemd-run --unit="$job" --collect --quiet "$here/upgrade" "$@"
    sleep 2
    if ! systemctl is-active -q "$job" && (( $(stat -c %Y "/var/log/fixctl/$1.status" 2>/dev/null || echo 0) < began )); then
        echo "the job stopped right away; see: logs $job" >&2; return 1
    fi
    echo "started; poll with: job $1 (and wait in between)"
}
action_job() {
    recipe "${1:-}"
    local s; s=$(cat "/var/log/fixctl/$1.status" 2>/dev/null || echo "never run")
    if [[ $s == running* ]] && ! systemctl is-active -q "fixctl-upgrade-$1"; then s="failed: stopped before it finished ($s)"; fi
    echo "status: $s"
    { tail -n 25 "/var/log/fixctl/$1.log" 2>/dev/null || true; } | redact
}
