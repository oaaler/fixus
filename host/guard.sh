# What every action that changes something goes through. The host keeps these rules itself, so they hold
# for any number of controllers.
# A controller puts "@<id>.<id>" in front of what Claude runs, one id per failing check. Without that it is a
# person, and only the lock and the log apply.
# shellcheck shell=bash disable=SC2154
in_run() { (( ${#problems[@]} )); }
changes_something() {  # <action>: everything that isn't documented as read-only ("#:") counts
    ! grep -qxF -- "$1" <<< "$(sed -n 's/^#: *\([a-z][a-z0-9-]*\).*/\1/p' "${action_files[@]}")"
}
audit() {  # <exit code>
    printf '%s\t%s\t%s\t%s\n' "$(date +%s)" "$(in_run && echo run || echo person)" "$([[ $1 == 0 ]] && echo "done" || echo "refused or failed")" "${args[*]}" >> "$host_state/audit"
    tail -n 1000 "$host_state/audit" > "$host_state/audit.new" && mv "$host_state/audit.new" "$host_state/audit"
}
guard() {
    exec 8> "$host_state/lock"
    flock -w 20 8 || refuse "another change is busy on this host; try again in a minute"
    touch "$host_state/audit"
    trap 'audit $?' EXIT
    in_run || return 0
    case $MODE in
        act) ;;
        watch) refuse "this host is in watch mode, so nothing was done. Report needs_human with the command you would have run." ;;
        ask) ask ;;
        *) refuse "host.conf: MODE must be act, ask or watch" ;;
    esac
    local n upgrading
    upgrading=$(systemctl list-units 'fixus-upgrade-*' --state=active,activating --plain --no-legend 2>/dev/null | awk '{ print $1; exit }') || true
    if [[ -n $upgrading && "${args[0]} ${args[1]:-}" != "upgrade $(sed 's/^fixus-upgrade-//; s/\.service$//' <<< "$upgrading")" ]]; then
        refuse "${upgrading%.service} is running, which can make other checks fail. Wait until it is done (job), then look again."
    fi
    n=$(awk -F'\t' -v min=$(($(date +%s) - 3600)) '$1 >= min && $2 == "run" && $3 == "done"' "$host_state/audit" | wc -l)
    (( n < MAX_CHANGES_PER_HOUR )) || refuse "already $n changes in the last hour on this host. Report needs_human."
}

# ask mode: remember what was asked; a person runs "approve <number>"
ask() {
    local f n
    mkdir -p "$host_state/pending"; find "$host_state/pending" -type f -mtime +2 -delete
    f=$(grep -lxF -- "${args[*]}" "$host_state"/pending/* 2>/dev/null | head -n 1 || true)
    if [[ -z $f ]]; then
        n=$(($(cat "$host_state/last-number" 2>/dev/null || echo 0) + 1)); echo "$n" > "$host_state/last-number"
        f=$host_state/pending/$n; echo "${args[*]}" > "$f"
    fi
    refuse "this needs approval. Report needs_human and say: approve with \"fixus <host> approve ${f##*/}\"."
}
action_approve() {
    local f
    in_run && refuse "only a person can approve"
    [[ ${1:-} =~ ^[0-9]{1,9}$ && -f $host_state/pending/$1 ]] || refuse "nothing pending with that number (see 'pending')"
    f=$host_state/pending/$1; read -r -a args < "$f"; rm -f "$f"
    echo "approved: ${args[*]}"
    find_action "${args[0]}"; "$fn" "${args[@]:1}"
}
action_pending() { local f; for f in "$host_state"/pending/*; do [[ -f $f ]] && printf '%s  %s  (%s)\n' "${f##*/}" "$(< "$f")" "$(date -r "$f" '+%F %H:%M')"; done; true; }
action_audit() { [[ -s $host_state/audit ]] || return 0; tail -n "$(lines "${1:-}")" "$host_state/audit" | while IFS=$'\t' read -r t who what cmd; do printf '%s  %-6s  %s  (%s)\n' "$(date -d "@$t" '+%F %H:%M')" "$who" "$cmd" "$what"; done; }

# One restart per unit and problem in RESTART_LIMIT seconds, until that problem is reported as fixed.
restarted_before() {  # <unit>
    in_run && [[ -s $host_state/restarts ]] && ! has "$1" "${NO_RESTART_LIMIT[@]}" || return 1
    printf '%s\n' "${problems[@]}" | awk -F'\t' -v u="$1" -v min=$(($(date +%s) - RESTART_LIMIT)) \
        'NR == FNR { p[$0]; next } $1 >= min && $2 == u && ($3 in p) { f = 1 } END { exit !f }' - "$host_state/restarts"
}
record_restart() { in_run && printf "$(date +%s)\t$1\t%s\n" "${problems[@]}" >> "$host_state/restarts"; true; }
action_run_fixed() {  # the controller calls this after a run that ended as fixed
    [[ -s $host_state/restarts ]] && in_run || return 0
    printf '%s\n' "${problems[@]}" | awk -F'\t' 'NR == FNR { p[$0]; next } !($3 in p)' - "$host_state/restarts" > "$host_state/restarts.new"
    mv "$host_state/restarts.new" "$host_state/restarts"
}
# Controllers tell the hosts that they are alive, so a standby knows when to take over.
action_beat() {  # <controller>
    [[ ${1:-} =~ ^[A-Za-z0-9][A-Za-z0-9-]*$ ]] || refuse "usage: beat <controller>"
    mkdir -p "$host_state/controllers"; touch "$host_state/controllers/$1"
}
action_controllers() { local f; for f in "$host_state"/controllers/*; do [[ -f $f ]] && echo "${f##*/} $(($(date +%s) - $(stat -c %Y "$f")))"; done; true; }
