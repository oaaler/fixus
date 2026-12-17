# For upgrades.d/<component>.sh: define upgrade(), and end it with status "ok ..." or die "reason".
set +e
log() { echo "[$(date '+%F %T')] $*"; }
status() { echo "$*" > "$FIXUS_STATUS"; log "$*"; }
die() { status "failed: $*"; exit 1; }
newer() { [[ $1 != "$2" && $(printf '%s\n%s\n' "$1" "$2" | sort -V | tail -n 1) == "$2" ]]; }
VERSION_RE='^[0-9][0-9.]*$' READY_URL='' READY_TIMEOUT=900
ready() { "$FIXUS" __get "$READY_URL" > /dev/null 2>&1; }
wait_ready() { local end=$(($(date +%s) + READY_TIMEOUT)); until ready; do (( $(date +%s) < end )) || return 1; sleep 10; done; }
