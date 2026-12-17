# Shared by bin/fixus and lib/run: defaults, then your config, then paths.
# shellcheck shell=bash disable=SC2034,SC2154  # shared with the scripts that source this
config_dir=${FIXUS_CONFIG_DIR:-${XDG_CONFIG_HOME:-$HOME/.config}/fixus}
state=${XDG_STATE_HOME:-$HOME/.local/state}/fixus
runtime=${XDG_RUNTIME_DIR:-/run/user/$(id -u)}/fixus

declare -A HOSTS=()                    # name -> "local" or "user@host[:port]"
SECRETS=$config_dir/secrets.env        # sops + age encrypted; see lib/secrets.sh
SSH_KEY=                               # a key file of your own, instead of FIXUS_SSH_KEY_* in the secrets
KNOWN_HOSTS=$HOME/.ssh/known_hosts
MONITOR=gatus                          # a name in monitors/, or a path
NOTIFIER=stdout                        # a name in notifiers/, or a path
HEARTBEAT=                             # optional command, run with "true" or "false <reason>"
METRICS_FILE=$state/metrics.prom       # Prometheus text format
METRICS_OTLP=                          # optional: an OpenTelemetry collector, http://127.0.0.1:4318
RUNBOOK=$config_dir/runbook.md
NOTES=$config_dir/notes.md             # optional: extra rules for the prompt
MODEL=sonnet MAX_TURNS=80 TIME_LIMIT=75m
WEB_DOMAINS=()                         # sites Claude may read, such as release notes
RETRY_AFTER=3600                       # seconds before the same check is tried again
SLOW_RETRY_AFTER=86400                 # the same, after "needs_human" and for SLOW_CHECKS
SLOW_CHECKS='^Updates / '              # regex on the check name
SKIP_CHECKS=                           # regex on the whole line: never given to Claude
MAX_PARALLEL=2                         # Claude runs at the same time
CONTROLLER=$(hostname -s)              # this controller's name, for a standby
BEAT_TO=()                             # hosts to tell every round that this controller is alive
STANDBY_FOR=                           # be the standby of that controller: work only when it is silent
STANDBY_AFTER=1200                     # for this many seconds
MAX_RUNS_PER_HOUR=6                    # Claude runs; after that only your monitoring alerts you
declare -A KNOWN_FIXES=()              # check -> "<host> <action> <unit>", tried once before asking Claude

die() { echo "$*" >&2; exit 2; }
load_config() {
    [[ -r $config_dir/fixus.conf ]] || die "no config at $config_dir/fixus.conf (copy examples/fixus.conf, or run install.sh)"
    # shellcheck disable=SC1091
    source "$config_dir/fixus.conf"
    (( ${#HOSTS[@]} )) || die "HOSTS is empty in $config_dir/fixus.conf"
}
# shellcheck source=lib/secrets.sh
source "$root/lib/secrets.sh"
paused() {
    local until; [[ -e $state/paused ]] || return 1
    until=$(< "$state/paused"); (( until == 0 || until > $(date +%s) )) && return 0
    rm -f "$state/paused"; return 1
}
problem_ids() {  # <run folder>: 8 hex digits for each check, joined by dots
    local c out=
    [[ -s $1/checks ]] || return 1
    while IFS= read -r c; do out+=.$(sha256sum <<< "$c" | cut -c1-8); done < "$1/checks"
    echo "${out#.}"
}
key_name() { local n=${1^^}; echo "FIXUS_SSH_KEY_${n//-/_}_B64"; }
ssh_key_for() {  # <host>: sets key to a file; a key in the secrets is written to memory only
    local name; name=$(key_name "$1")
    key=${SSH_KEY:-$runtime/ssh-$1.key}
    [[ -r $key ]] && return
    [[ -z $SSH_KEY ]] || { echo "can't read SSH_KEY=$SSH_KEY" >&2; return 1; }
    load_secrets "$SECRETS" || return 1
    [[ -n ${!name:-} ]] || name=FIXUS_SSH_KEY_B64   # one key for every host
    [[ -n ${!name:-} ]] || { echo "no SSH key for $1 in $SECRETS (fixus host add makes one)" >&2; return 1; }
    (umask 077; mkdir -p "$runtime"; new=$(mktemp "$key.XXXXXX") && base64 -d <<< "${!name}" > "$new" && mv "$new" "$key")
}
plugin() {  # <folder> <name or path> -> path of an executable
    local p=$2; [[ $p == */* ]] || p=$root/$1/$2.sh
    [[ -x $p ]] || die "no such ${1%s}: $2 ($p)"
    echo "$p"
}
run_monitor() {  # in a subshell: the secrets stay with the monitor
    local p; p=$(plugin monitors "$MONITOR") || return 2
    (load_secrets "$SECRETS" 2>/dev/null; exec "$p" "$@")
}
