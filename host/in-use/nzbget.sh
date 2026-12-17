# NZBGet is downloading or unpacking. host.conf: NZBGET_CONFIG=/path/to/nzbget.conf (for its login)
# shellcheck shell=bash
in_use_nzbget() {
    local resp code n conf user pass base
    base=$(grep -oE '^https?://[^/]+' <<< "${HEALTH[$1]:-http://127.0.0.1:6789}")
    conf=$(as_user "${NZBGET_READ[@]:-cat}" "${NZBGET_CONFIG:?}") || { echo "can't read $NZBGET_CONFIG"; return 0; }
    user=$(sed -n 's/^ControlUsername=//p' <<< "$conf") pass=$(sed -n 's/^ControlPassword=//p' <<< "$conf")
    user=${user//\\/\\\\} pass=${pass//\\/\\\\}
    # the login goes to curl as a config on stdin, never in argv
    resp=$(printf 'user = "%s:%s"\n' "${user//\"/\\\"}" "${pass//\"/\\\"}" | curl -sS -m 15 -K - -w '\n%{http_code}' "$base/jsonrpc/status" 2>/dev/null) || return 1
    code=${resp##*$'\n'}; [[ $code == 5* ]] && return 1
    [[ $code == 200 ]] && n=$(jq -er '.result | (if .DownloadRate > 0 then 1 else 0 end) + (.PostJobCount // 0)' <<< "${resp%$'\n'*}" 2>/dev/null) ||
        { echo "NZBGet answers (HTTP $code), but its status can't be read"; return 0; }
    (( n > 0 )) && echo "NZBGet is downloading or unpacking"
}
