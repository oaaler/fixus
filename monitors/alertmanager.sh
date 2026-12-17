#!/bin/bash
# Prometheus Alertmanager monitor. Set ALERTMANAGER_URL in fixus.conf (export it). Silenced and inhibited
# alerts are left out. Same output as monitors/gatus.sh; --all is the same, as healthy rules aren't listed.
set -uo pipefail
: "${ALERTMANAGER_URL:?export ALERTMANAGER_URL in fixus.conf}"
a=$(curl -fsS -m 15 "$ALERTMANAGER_URL/api/v2/alerts?active=true&silenced=false&inhibited=false" 2>/dev/null) ||
    { echo "Alertmanager unreachable at $ALERTMANAGER_URL" >&2; exit 2; }
rows=$(jq -r 'map((.labels.alertname // "alert") + (if .labels.instance // .labels.job then " / " + (.labels.instance // .labels.job) else "" end)
    + ": " + ((.annotations.summary // .annotations.description // .labels.severity // "firing") | gsub("\\s+"; " "))) | unique[]' <<< "$a") || exit 2
[[ -n $rows ]] || exit 0
printf '%s\n' "$rows"; [[ ${1:-} == --all ]] || exit 1
