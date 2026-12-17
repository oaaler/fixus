#+: restic-unlock | remove stale locks from the backup repository
# host.conf: RESTIC_SECRETS (a sops env file with RESTIC_REPOSITORY, RESTIC_PASSWORD, ...), RESTIC_UNIT
# shellcheck shell=bash disable=SC2154
action_restic_unlock() {
    as_user systemctl --user is-active -q "${RESTIC_UNIT:?}.service" && refuse "the backup is running"
    # Decrypt and run as the backup's own user, in one process: the secrets never reach argv or disk.
    as_user bash -c 'source "$1"; load_secrets "$2" && exec restic unlock' _ "$here/../lib/secrets.sh" "${RESTIC_SECRETS:?}"
}
