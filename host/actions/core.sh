#: units | units that may be restarted, and their state (databases: logs only)
#: status <unit> | systemctl status
#: logs <unit> [lines] | journal of any service, or "kernel"; default 80, max 300
#: logs-grep <unit> <word> | last 80 lines with the word, from the last 5000
#: failed | every failed user and system unit
#: health [name] | ask the app's own health URL (no name: list them)
#: ps | containers
#: stats | container memory and CPU
#: df | disk space
#: free | memory and load
#: wait <seconds> | pause, at most 120
#+: reload <unit> | re-read the config without stopping
#+: start <unit> | start a stopped unit; does nothing when it runs
#+: restart <unit> | last resort; refused while the app is in use
#+: approve <number> | run something that waits for approval (a person, not Claude)
#: controllers | controllers this host has heard from, and how many seconds ago
#: pending | what waits for approval
#: audit [lines] | every change that was made or refused here
#: evidence <unit> | status and logs saved just before the last restart
# shellcheck shell=bash disable=SC2154
lines() { [[ ${1:-} =~ ^[0-9]{1,3}$ ]] && (( 10#$1 <= 300 )) && echo "$((10#$1))" || echo 80; }

action_units() {
    local u a s
    for u in "${SYSTEM_UNITS[@]}"; do printf '%-28s %s (system)\n' "$u" "$(systemctl is-active "$u" || true)"; done
    as_user systemctl --user list-units --all --type=service --no-legend --plain | awk '{ print $1, $3, $4 }' |
        while read -r u a s; do u=${u%.service}; if may_touch "$u"; then printf '%-28s %s/%s%s\n' "$u" "$a" "$s" "$(protected "$u" > /dev/null && echo ", logs only")"; fi; done
    [[ $ENGINE == docker ]] || return 0
    engine ps -a --format '{{.Names}}\t{{.Label "com.docker.compose.service"}}\t{{.Status}}' |
        while IFS=$'\t' read -r u s a; do if may_touch "$u"; then printf '%-28s %s (container%s)\n' "${s:-$u}" "$a" "${s:+ $u}$(protected "$u" > /dev/null && echo ", logs only")"; fi; done
}
action_status() { want_unit "${1:-}"; { uctl status --no-pager -n 20 "$unit.service" || true; } | redact; }
action_logs() { [[ -n ${1:-} ]] || refuse "which unit?"; show_logs "$1" "$(lines "${2:-}")" | redact; }
action_logs_grep() {
    [[ -n ${2:-} ]] || refuse "usage: logs-grep <unit> <word>"
    show_logs "$1" 5000 | redact | { grep -iF -e "$2" || echo "(no lines with $2)"; } | tail -n 80
}
action_failed() {
    echo "user:";   as_user systemctl --user --failed --no-legend --plain
    echo "system:"; systemctl --failed --no-legend --plain
    [[ $ENGINE == docker ]] || return 0
    echo "containers:"; engine ps -a --format '{{.Names}}\t{{.Status}}' | grep -E 'unhealthy|Restarting|Dead|Exited \([^0]' || true
}
action_health() {
    local resp
    [[ -n ${1:-} ]] || { printf '%s\n' "${!HEALTH[@]}" | sort; return; }
    [[ -n ${HEALTH[$1]:-} ]] || refuse "no health URL named $1"
    resp=$(curl -sS -m 15 -w '\n%{http_code}' "${HEALTH[$1]}" 2>&1 || true)
    echo "HTTP ${resp##*$'\n'}"; head -c 400 <<< "${resp%$'\n'*}"
}
action_ps() { engine ps -a --format 'table {{.Names}}\t{{.Status}}\t{{.Image}}'; }
action_stats() { engine stats --no-stream --format 'table {{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}'; }
action_df() { df -h -x tmpfs -x devtmpfs -x overlay -x efivarfs; }
action_free() { free -h; uptime; }
action_wait() { local s=${1:-30}; [[ $s =~ ^[0-9]{1,3}$ ]] && (( 10#$s <= 120 )) || s=30; sleep "$((10#$s))"; echo "waited ${s}s"; }

action_start() {
    local now; want_unit "${1:-}"; may_start
    now=$(uctl is-active "$unit.service" || true)
    case $now in
        active|activating|reloading) echo "$unit is already $now: nothing done" ;;
        *) uctl start --no-block "$unit.service"; echo "start of $unit requested (was $now); check its status after a wait" ;;
    esac
}
action_restart() {
    local why; want_unit "${1:-}"; may_start
    if restarted_before "$unit"; then
        refuse "$unit was already restarted for this problem and that didn't fix it. Look for another cause, or report needs_human."
    fi
    if why=$(in_use "$unit"); then refuse "$why. Try again later, or report it."; fi
    mkdir -p "$evidence_dir"; find "$evidence_dir" -name '*.log' -mtime +30 -delete
    { uctl status --no-pager -n 0 "$unit.service" || true; show_logs "$unit" 300; } 2>&1 | redact > "$evidence_dir/$unit.$(date +%Y%m%d-%H%M%S).log" || true
    uctl restart --no-block "$unit.service"
    record_restart "$unit"
    echo "restart of $unit requested; check its status after a wait. Logs from before: evidence $unit"
}
action_evidence() {
    local f; want_unit "${1:-}"
    f=$(find "$evidence_dir" -name "$unit.[0-9]*.log" 2>/dev/null | sort | tail -n 1 || true)
    if [[ -n $f ]]; then echo "saved as $(basename "$f")"; cat "$f"; else echo "nothing saved for $unit"; fi
}

action_reload() {
    local kind; want_unit "${1:-}"
    kind=${RELOAD[$unit]:-}
    [[ -n $kind ]] && declare -F "reload_$kind" >/dev/null || refuse "$unit can't reload (only: ${!RELOAD[*]})"
    "reload_$kind" "$unit"
    echo "$unit reloaded"
}
reload_nginx() {
    local src
    # A single mounted file: after an edit that replaces it, the container still has the old one.
    src=$(engine inspect "$(container_of "$1")" --format '{{range .Mounts}}{{if eq .Destination "/etc/nginx/nginx.conf"}}{{.Source}}{{end}}{{end}}')
    if [[ -n $src ]] && ! engine exec "$(container_of "$1")" cat /etc/nginx/nginx.conf | as_user cmp -s "$src" -; then
        refuse "the config on disk is newer than the one in the container; that needs a restart"
    fi
    engine exec "$(container_of "$1")" nginx -t && engine exec "$(container_of "$1")" nginx -s reload
}
reload_prometheus() {   # needs --web.enable-lifecycle and HEALTH[<unit>]
    local base; base=$(grep -oE '^https?://[^/]+' <<< "${HEALTH[$1]:-}") || refuse "set HEALTH[$1] first"
    engine exec "$(container_of "$1")" promtool check config /etc/prometheus/prometheus.yml >/dev/null || refuse "the Prometheus config has errors"
    curl -fsS -m 30 -X POST "$base/-/reload"
}
