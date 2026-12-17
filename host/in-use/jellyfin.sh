# Someone is watching when the container has media or transcode files open (a library scan counts too).
# Needs no API key. It misses a viewer whose transcode has already finished.
# host.conf: JELLYFIN_MEDIA, a regex of the media folders inside the container.
# shellcheck shell=bash
in_use_jellyfin() {
    local n
    curl -fsS -m 10 -o /dev/null "${HEALTH[$1]:-http://127.0.0.1:8096/health}" 2>/dev/null || return 1
    n=$(as_user timeout 20 "$ENGINE" exec "$(container_of "$1")" sh -c 'ls -l /proc/[0-9]*/fd 2>/dev/null' | grep -cE -- "-> (${JELLYFIN_MEDIA:-/data|/media}|/cache/transcodes)/.*[^/]\$" || true)
    (( n > 0 )) && echo "Jellyfin has $n media file(s) open: someone is watching, or it is scanning"
}
