# "fixctl vps upgrade apt": all system packages. There is no rollback.
# shellcheck shell=bash disable=SC2034
VERSION_RE=
upgrade() {
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -q || die "apt-get update failed"
    apt-get -y -q -o Dpkg::Options::=--force-confold full-upgrade || die "full-upgrade failed"
    if [[ -f /var/run/reboot-required ]]; then status "ok (reboot required)"; else status "ok"; fi
}
