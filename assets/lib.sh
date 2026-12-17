# What your own scripts can use. fixus puts this in front of them; its output is always masked for credentials.
set -euo pipefail
refuse() { echo "refused: $*" >&2; exit 2; }
has() { local x=$1 y; shift; for y in "$@"; do [[ $x == "$y" ]] && return 0; done; return 1; }
lines() { [[ ${1:-} =~ ^[0-9]{1,3}$ ]] && (( 10#$1 <= 300 )) && echo "$((10#$1))" || echo 80; }
as_user() {  # run as the owner of the services
    if [[ -n ${SERVICE_HOME:-} ]]; then (cd /tmp && sudo -n -u "$SERVICE_USER" HOME="$SERVICE_HOME" XDG_RUNTIME_DIR="$SERVICE_RUNTIME" "$@")
    else "$@"; fi
}
engine() { as_user "$ENGINE" "$@"; }
unit=
want_unit() { unit=$("$FIXUS" __host unit "${1:-}") || exit 2; }             # sets $unit, or refuses
may_start() { "$FIXUS" __host may-start "$unit" || exit 2; }                  # refuses databases
in_use() { "$FIXUS" __host in-use "$1"; }                                     # prints why, and succeeds when in use
container_of() { "$FIXUS" __host container "$1"; }
uctl() { "$FIXUS" __host uctl "$@"; }                                         # uctl <verb> <unit>
redact() { cat; }
load_secrets() {  # <file>: a sops file into the environment
    local pair
    while IFS= read -r -d '' pair; do export "${pair?}"; done < <("$FIXUS" __secrets "$1" || printf 'FIXUS_FAILED=1\0')
    [[ -z ${FIXUS_FAILED:-} ]]
}
