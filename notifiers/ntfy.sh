#!/bin/bash
# ntfy. Needs NTFY_URL (https://ntfy.sh/<topic>); NTFY_TOKEN is optional.
set -euo pipefail
{ [[ -n ${NTFY_TOKEN:-} ]] && printf 'Authorization: Bearer %s\n' "$NTFY_TOKEN"; printf 'Title: %s\n' "$1"; } |
    curl -fsS -m 15 -o /dev/null -H @- --data-binary "$2" "${NTFY_URL:?}"
