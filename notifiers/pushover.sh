#!/bin/bash
# Pushover. Needs PUSHOVER_APP_TOKEN and PUSHOVER_USER_KEY in the environment (never in argv).
set -euo pipefail
T=$1 M=$2 jq -rn '"token=\(env.PUSHOVER_APP_TOKEN|@uri)&user=\(env.PUSHOVER_USER_KEY|@uri)&title=\(env.T|@uri)&message=\(env.M|@uri)"' |
    curl -fsS -m 15 -o /dev/null --data-binary @- https://api.pushover.net/1/messages.json
