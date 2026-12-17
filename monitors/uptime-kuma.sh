#!/bin/bash
# Uptime Kuma monitor. Set KUMA_URL in fixus.conf (export it), and KUMA_API_KEY in the secrets file
# (Settings > API Keys). Same output as monitors/gatus.sh.
set -uo pipefail
: "${KUMA_URL:?export KUMA_URL in fixus.conf}"
# The key goes through stdin, so it isn't in the process list
m=$(printf 'user = ":%s"\n' "${KUMA_API_KEY:-}" | curl -fsS -m 15 -K - "$KUMA_URL/metrics" 2>/dev/null) && grep -q '^monitor_status{' <<< "$m" ||
    { echo "Uptime Kuma unreachable at $KUMA_URL" >&2; exit 2; }
rows=$(sed -nE 's/^monitor_status\{.*monitor_name="(([^"\\]|\\.)*)".*\} ([0-9]+).*/\3\t\1/p' <<< "$m" | sort -t$'\t' -k2)
if [[ ${1:-} == --all ]]; then awk -F'\t' '{ split("FAIL ok wait off", s, " "); printf "%-4s  %s\n", s[$1 + 1], $2 }' <<< "$rows"; exit 0; fi
awk -F'\t' '$1 == 0 { print $2 ": down"; bad = 1 } END { exit bad }' <<< "$rows"
