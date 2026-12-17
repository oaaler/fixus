# Shared by host/fixus-host and host/upgrade: defaults, host.conf, and helpers for actions.
# shellcheck shell=bash disable=SC2034,SC2154
remote=false; [[ -n ${SSH_ORIGINAL_COMMAND+x} ]] && remote=true
version() { cat "$here/../VERSION" 2>/dev/null || echo unknown; }
refuse() { echo "refused: $*" >&2; exit 2; }

if $remote || (( EUID == 0 )); then conf_dir=/etc/fixus
else conf_dir=${FIXUS_CONFIG_DIR:-${XDG_CONFIG_HOME:-$HOME/.config}/fixus}; [[ -r $conf_dir/host.conf ]] || conf_dir=/etc/fixus; fi

ACTIONS=()                        # extra files from host/actions/ to switch on ("core" always is)
SERVICE_USER=                     # owner of the user units, when that isn't the user running this
SYSTEM_UNITS=()                   # system services that may be restarted (needs passwordless sudo)
USER_UNITS=()                     # user services that may be restarted, besides the quadlets
ALLOW_QUADLETS=yes                # may every quadlet-generated user unit be restarted?
ENGINE=podman                     # or docker; then containers are units too
ALLOW_COMPOSE=yes                 # docker: may every Compose container be restarted?
CONTAINERS=()                     # docker: other containers that may be restarted
NO_RESTART='^(.*[-_])?(postgres(ql)?|db|mariadb|mysql)$'   # regex: never started or restarted
declare -A ALIASES=()             # name in the monitoring -> unit
declare -A HEALTH=()              # name -> local health URL
declare -A RELOAD=()              # unit -> nginx, prometheus, or a reload_<kind> function of your own
declare -A IN_USE=()              # unit -> a file in host/in-use/ (or your in-use.d/)
declare -A ARR=()                 # see actions/arr.sh
MODE=act                          # what Claude may do here: act, ask (a person approves) or watch
MAX_CHANGES_PER_HOUR=10           # for Claude, on this host
RESTART_LIMIT=86400               # one restart per unit and problem in this many seconds
NO_RESTART_LIMIT=()               # units that are jobs: running them again isn't a restart
LOG_WITH_SUDO=no                  # yes when this user can't read the system journal itself
host_state=${XDG_STATE_HOME:-$HOME/.local/state}/fixus/host
evidence_dir=${XDG_STATE_HOME:-$HOME/.local/state}/fixus/evidence

# What a remote caller triggers must not be changeable by the account it logs in to.
trusted() { $remote || (( EUID == 0 )) || return 0; [[ $(stat -Lc %u "$1") == 0 && $((8#$(stat -Lc %a "$1") & 8#022)) == 0 ]]; }
load() {
    trusted "$1" || refuse "$1 must be owned by root and not writable by others"
    # shellcheck disable=SC1090
    source "$1"
}
[[ -r $conf_dir/host.conf ]] || refuse "no host config at $conf_dir/host.conf"
load "$conf_dir/host.conf"
# shellcheck source=lib/secrets.sh
source "$here/../lib/secrets.sh"

action_files=()
load_actions() {
    local name f
    for name in core "${ACTIONS[@]}"; do
        [[ -r $here/actions/$name.sh ]] || refuse "host.conf: no such actions file '$name'"
        action_files+=("$here/actions/$name.sh")
    done
    for f in "$conf_dir"/actions.d/*.sh; do [[ -r $f ]] && action_files+=("$f"); done
    for f in "${action_files[@]}"; do load "$f"; done
}

if [[ -n $SERVICE_USER && $SERVICE_USER != "$(id -un)" ]]; then
    service_uid=$(id -u "$SERVICE_USER") service_home=$(getent passwd "$SERVICE_USER" | cut -d: -f6)
    as_user() { (cd /tmp && sudo -n -u "$SERVICE_USER" HOME="$service_home" XDG_RUNTIME_DIR="/run/user/$service_uid" "$@"); }
else
    service_uid=$(id -u) service_home=$HOME
    as_user() { "$@"; }
fi
has() { local x=$1 y; shift; for y in "$@"; do [[ $x == "$y" ]] && return 0; done; return 1; }

# Masks what looks like a credential: output goes to Claude and into a transcript.
redact() {
    perl -pe 's/((?:api[_-]?key|access[_-]?key|token|passw(?:or)?d|secret|session|cookie)\w*["\x27]?\s*[=:]\s*["\x27]?)(?=[^\s"\x27&,;]*\d)[^\s"\x27&,;]{8,}/$1***/ig;
              s/\b(Bearer|Basic)\s+[\w.~+\/=-]{8,}/$1 ***/ig; s{(://[^:/@\s]*:)[^@/\s]+@}{$1***@}g'
}

engine() { as_user "$ENGINE" "$@"; }
# Docker: a container is known by its name or its Compose service, so "jellyfin" finds "media-jellyfin-1".
all_containers=
[[ $ENGINE != docker ]] || all_containers=$(engine ps -a --format '{{.Names}}\t{{.Label "com.docker.compose.service"}}\t{{.Image}}\t{{.State}}') || true
container_row() {  # <name> -> name, service, image, state; nothing when unknown
    [[ $ENGINE == docker ]] || return 0
    local rows
    rows=$(awk -F'\t' -v n="$1" '$1 == n' <<< "$all_containers")
    [[ -n $rows ]] || rows=$(awk -F'\t' -v n="$1" '$2 == n' <<< "$all_containers")
    if [[ $rows == *$'\n'* ]]; then refuse "$1 is more than one container, use the full name: $(cut -f1 <<< "$rows" | paste -sd' ')"; fi
    printf '%s' "$rows"
}
container_of() { local r; r=$(container_row "$1") || exit 2; if [[ -n $r ]]; then cut -f1 <<< "$r"; else echo "$1"; fi; }
is_container() { local r; has "$1" "${SYSTEM_UNITS[@]}" "${USER_UNITS[@]}" && return 1; r=$(container_row "$1") || exit 2; [[ -n $r ]]; }
container_ctl() {  # the systemctl verbs used here, for one container
    local c; c=$(container_of "$unit")
    case $1 in
        is-active) case $(engine inspect -f '{{.State.Status}}' "$c") in running) echo active ;; restarting) echo activating ;; *) echo inactive ;; esac ;;
        status) engine inspect -f '{{.Name}} ({{.Config.Image}}): {{.State.Status}}{{if .State.Health}}, {{.State.Health.Status}}{{end}}; started {{.State.StartedAt}}, finished {{.State.FinishedAt}}, exit code {{.State.ExitCode}}, out of memory {{.State.OOMKilled}}, restarts {{.RestartCount}} {{.State.Error}}' "$c" ;;
        start|restart) engine "$1" "$c" > /dev/null ;;
    esac
}

is_system() { has "$1" "${SYSTEM_UNITS[@]}"; }
may_touch() {
    is_system "$1" || has "$1" "${USER_UNITS[@]}" && return 0
    if is_container "$1"; then
        has "$1" "${CONTAINERS[@]}" || { [[ $ALLOW_COMPOSE == yes && -n $(container_row "$1" | cut -f2) ]]; }; return
    fi
    [[ $ALLOW_QUADLETS == yes && $(as_user systemctl --user show -p FragmentPath --value "$1.service" 2>/dev/null) == */systemd/generator/* ]]
}
unit=
want_unit() {  # <name>: sets $unit to one this host allows
    [[ -n ${1:-} ]] || refuse "which unit?"
    unit=${1%.service}; unit=${ALIASES[$unit]:-$unit}
    may_touch "$unit" || refuse "$unit is not a unit fixus may touch (see 'units')"
}
protected() {  # <unit>: prints why it is never started or restarted, or fails
    local row name
    row=$(container_row "$1")
    for name in "$1" "$(cut -f1 <<< "$row")" "$(cut -f2 <<< "$row")"; do
        if [[ -n $NO_RESTART && -n $name && $name =~ $NO_RESTART ]]; then echo "never started or restarted by fixus"; return 0; fi
    done
    # A database container can have any name, so its image counts too.
    [[ $(cut -f3 <<< "$row") =~ (^|/)[^/]*(postgres|postgis|timescale|mariadb|mysql|mongo)[^/]*$ ]] && echo "a database: never started or restarted by fixus"
}
may_start() { local why; if why=$(protected "$unit"); then refuse "$unit is $why"; fi; }
uctl() { if is_container "$unit"; then container_ctl "$@"; elif is_system "$unit"; then sudo -n systemctl "$@"; else as_user systemctl --user "$@"; fi; }

sys_journal() { if [[ $LOG_WITH_SUDO == yes ]]; then sudo -n journalctl "$@"; else journalctl "$@"; fi; }
show_logs() {  # <unit> <lines>: any service, since reading is harmless
    local u=${1%.service}; u=${ALIASES[$u]:-$u}
    if [[ $u == kernel ]]; then sys_journal -k -n "$2" --no-pager
    elif is_container "$u"; then engine logs --timestamps --tail "$2" "$(container_of "$u")" 2>&1
    elif ! is_system "$u" && as_user systemctl --user cat "$u.service" >/dev/null 2>&1; then
        as_user journalctl --user -u "$u.service" -n "$2" --no-pager
    elif systemctl cat "$u.service" >/dev/null 2>&1; then sys_journal -u "$u.service" -n "$2" --no-pager
    elif declare -F more_logs >/dev/null && more_logs "$u" "$2"; then return 0
    else refuse "no service named $u here (see 'units' and 'failed')"; fi
}

# in_use <unit>: prints the reason and succeeds when a restart would interrupt something. An app that
# doesn't answer counts as not in use, because then restarting it is the fix.
in_use() {
    local kind=${IN_USE[$1]:-} f
    [[ -n $kind ]] || return 1
    for f in "$conf_dir/in-use.d/$kind.sh" "$here/in-use/$kind.sh"; do
        [[ -r $f ]] && { load "$f"; "in_use_${kind//-/_}" "$1"; return; }
    done
    echo "no in-use check named $kind"   # a typo in host.conf must not allow a restart
}
