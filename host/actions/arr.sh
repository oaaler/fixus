#: arr-health <app> | problems the app reports about itself (Sonarr, Radarr, Prowlarr, ...)
#+: arr-recheck <app> | make the app test itself again (Prowlarr: all indexers too)
# host.conf: ARR[sonarr]="http://127.0.0.1:8989/api/v3 /path/to/config.xml"
# shellcheck shell=bash disable=SC2034
arr_call() {  # <app> <path> [curl args]: the API key goes to curl on stdin, never in argv
    local base file key app=$1 path=$2; shift 2
    [[ -n ${ARR[$app]:-} ]] || refuse "unknown app '$app' (only: ${!ARR[*]})"
    read -r base file <<< "${ARR[$app]}"
    key=$(as_user sed -nE 's:.*<ApiKey>(.*)</ApiKey>.*:\1:p; /^auth\:/,/^[^ ]/s/^  apikey\: *//p' "$file")
    [[ -n $key ]] || refuse "no API key found for $app"
    printf 'X-Api-Key: %s\n' "$key" | curl -fsS -m 120 -H @- -H 'Content-Type: application/json' "$@" "$base/$path"
}
action_arr_health() {
    if [[ ${1:-} == bazarr ]]; then arr_call bazarr system/health | jq -r '.data[]? | "\(.object // ""): \(.issue // .)"'
    else arr_call "${1:-}" health | jq -r '.[] | "\(.type) \(.source): \(.message)"'; fi
    echo "(end of list)"
}
action_arr_recheck() {
    [[ ${1:-} == bazarr ]] && refuse "Bazarr has no recheck; see arr-health"
    if [[ ${1:-} == prowlarr ]]; then
        arr_call prowlarr indexer/testall -X POST | jq -r '.[] | "indexer \(.id): \(if .isValid then "ok" else "failed: \([.validationFailures[]?.errorMessage] | join("; "))" end)"' || true
    fi
    arr_call "${1:-}" command -X POST -d '{"name":"CheckHealth"}' -o /dev/null
    echo "recheck started; see arr-health in a minute"
}
