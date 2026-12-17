#!/bin/bash
# Gatus monitor. Set GATUS_URL in fixctl.conf (export it).
# A monitor prints one "name: detail" line per failing check and exits 0 (all fine), 1 (something
# fails) or 2 (unreachable). With --all it may list every check.
set -uo pipefail
: "${GATUS_URL:?export GATUS_URL in fixctl.conf}"
get() { curl -fsS -m 15 "$GATUS_URL/api/v1/$1/statuses?pageSize=1" 2>/dev/null; }
endpoints=$(get endpoints) || { echo "Gatus unreachable at $GATUS_URL" >&2; exit 2; }
suites=$(get suites) || suites='[]'   # older Gatus versions have no suites
rows=$(jq -rn --argjson e "$endpoints" --argjson s "$suites" '
    def name: ((.group // "") | sub("^ +"; "")) + " / " + .name;
    def state: if . == null then "none" elif .success then "ok" else "FAIL" end;
    ($e[] | .results[-1] as $r | [($r | state), name, ($r.errors // [] | join("; "))]),
    ($s[] | .results[-1] as $r | ([$r.endpointResults[]? | select(.success | not)] | first) as $bad |
        [($r | state), name, (if $bad then "step \"\($bad.name)\": \($bad.errors // [] | join("; "))" else "" end)])
    | @tsv' | sort -t$'\t' -k2) || exit 2
[[ ${1:-} == --all ]] && { awk -F'\t' '{ printf "%-4s  %s%s\n", $1, $2, ($3 != "" ? ": " $3 : "") }' <<< "$rows"; exit 0; }
awk -F'\t' '$1 == "FAIL" { print $2 ": " $3; bad = 1 } END { exit bad }' <<< "$rows"
