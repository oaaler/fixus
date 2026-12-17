# Which unit was restarted for which check. fixloop writes current-checks for the length of a run and
# clears a check's entries when it ends as "fixed"; outside a run nothing is limited.
# shellcheck shell=bash disable=SC2154
restarted_before() {  # <host/unit>
    [[ -s $state/current-checks && -s $state/restarts ]] || return 1
    awk -F'\t' -v k="$1" -v min=$(($(date +%s) - RESTART_LIMIT)) \
        'NR == FNR { c[$0]; next } $1 >= min && $2 == k && ($3 in c) { f = 1 } END { exit !f }' \
        "$state/current-checks" "$state/restarts"
}
record_restart() {  # <host/unit>
    [[ -s $state/current-checks ]] || return 0
    awk -v t="$(date +%s)" -v k="$1" -v OFS='\t' '{ print t, k, $0 }' "$state/current-checks" >> "$state/restarts"
}
forget_restarts() {  # the current checks are fixed
    [[ -s $state/current-checks && -s $state/restarts ]] || return 0
    awk -F'\t' 'NR == FNR { c[$0]; next } !($3 in c)' "$state/current-checks" "$state/restarts" > "$state/restarts.new"
    mv "$state/restarts.new" "$state/restarts"
}
