# /etc/fixus/upgrades.d/myapp.sh, root-owned: "fixus vps upgrade myapp 2.1.0"
# Dumps the database, bumps the tag in git, deploys, waits for health and rolls back when it stays unhealthy.
# host.conf needs REPO, QUADLETS and DEPLOY. For something that isn't a container, define upgrade() instead.
# shellcheck shell=bash disable=SC2034
VERSION_RE='^[0-9]+\.[0-9]+\.[0-9]+$'
IMAGE=ghcr.io/example/myapp
UNITS=(myapp)
# COMPOSE=/home/me/stack/compose.yml        # with Docker Compose; then QUADLETS and DEPLOY aren't needed
DB=(myapp-postgres myapp myapp)            # container, user, database
READY_URL=http://127.0.0.1:8080/health
