# Extending

Your files live next to `host.conf`: in `~/.config/fixus/`, or in `/etc/fixus/` on a remote host, where
they must be owned by root.

## Actions: `actions.d/<any>.sh`

```bash
#+: cache-clear <app> | empty the cache of an app
action_cache_clear() {
    want_unit "${1:-}"                                # sets $unit, or refuses
    as_user podman exec "$unit" rm -rf /cache/tmp
    echo "cache of $unit cleared"
}
```

- `cache-clear` calls `action_cache_clear`. The comment is what Claude sees in `help`.
- `#+:` changes something, `#:` only reads. Actions that change something go through the host's
  [mode and limits](limits.md). One without a comment counts as a change.
- For a container, use `engine exec "$(container_of "$unit")" ...`; it works with Docker and Podman.
- There are at most two arguments, limited to letters, digits and `_ . @ -`. Check them against a list anyway.
- Make it narrow: one app, one effect. Claude will use whatever you add.

| Helper | |
|---|---|
| `want_unit <name>` | sets `$unit`, only if `host.conf` allows it |
| `may_start` | refuses databases and anything in `NO_RESTART` |
| `in_use <unit>` | prints why and succeeds when someone is using it |
| `as_user <command>` | runs as the owner of the services |
| `uctl <verb> <unit>` | `systemctl` for user or system units |
| `refuse <reason>` | stops; Claude reads the reason |
| `redact` | filter that masks credentials; pipe logs through it |
| `load_secrets <file>` | reads a sops file into the environment |

`logs` reads systemd services. For anything else, define `more_logs <name> <lines>`: print the log and
return 0, or return 1 when you don't know the name.

## In-use checks: `in-use.d/<kind>.sh`

Define `in_use_<kind> <unit>`. Print a reason and return 0 when a restart would interrupt something, return 1
when it's fine. Switch it on with `IN_USE=([unit]=kind)`.

## Upgrades: `/etc/fixus/upgrades.d/<component>.sh`

Add `upgrade` to `ACTIONS`. For a container, set the variables shown in
[myapp.sh](https://github.com/oaaler/fixus/blob/main/examples/upgrades.d/myapp.sh). `host.conf` then also needs:

```bash
REPO=/home/me/containers                  # git clone with your quadlets
QUADLETS=/home/me/containers/quadlets     # where the .container files are
DEPLOY='/home/me/containers/deploy.sh'    # installs them and restarts what changed
```

With Docker Compose, set `COMPOSE=/home/me/stack/compose.yml` in the recipe instead; only `REPO` is needed
then. Set `SERVICE_USER` to the owner of the clone.

For anything else, define `upgrade()` yourself, as in [apt.sh](https://github.com/oaaler/fixus/blob/main/examples/upgrades.d/apt.sh), and end with
`status "ok"` or `die "reason"`.

## Monitors

Any program that prints one `name: detail` line per failing check and exits with 0 (all fine), 1 (something
fails) or 2 (unreachable). Set `MONITOR=/path/to/it`. Keep the part before the first `: ` stable, since
that's how a check is remembered. Included: `gatus`, `uptime-kuma` and `alertmanager`. A monitor gets what is in
the secrets file as environment variables.

## Notifiers

Any program that takes a title and a message as two arguments. Set `NOTIFIER=/path/to/it`. Tokens come from
the secrets file, as environment variables.

## The prompt

Put extra rules for Claude in `~/.config/fixus/notes.md`, and what to do per check in `runbook.md`. See the
result with `fixus run --dry-run --fake "name: error"`.
