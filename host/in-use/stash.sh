# Stash has tasks running or queued. host.conf: STASH_CONFIG=/path/to/config.yml (for its API key)
# shellcheck shell=bash
in_use_stash() {
    local resp code n base
    base=$(grep -oE '^https?://[^/]+' <<< "${HEALTH[$1]:-http://127.0.0.1:9999}")
    resp=$(as_user sed -n 's/^api_key: */ApiKey: /p' "${STASH_CONFIG:?}" | tr -d "\"'" |
        curl -sS -m 15 -H @- -H 'Content-Type: application/json' -d '{"query":"{ jobQueue { status } }"}' -w '\n%{http_code}' "$base/graphql" 2>/dev/null) || return 1
    code=${resp##*$'\n'}; [[ $code == 5* ]] && return 1
    [[ $code == 200 ]] && n=$(jq -er '[.data.jobQueue // [] | .[] | select(.status | IN("RUNNING", "READY", "STOPPING"))] | length' <<< "${resp%$'\n'*}" 2>/dev/null) ||
        { echo "Stash answers (HTTP $code), but its task list can't be read"; return 0; }
    (( n > 0 )) && echo "Stash has $n task(s) running or queued"
}
