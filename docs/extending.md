# Extending

Your own actions, checks, upgrades, monitors and notifiers are small scripts. They live next to `host.toml`: in
`~/.config/fixus/`, or in `/etc/fixus/` on a remote host, where they must be owned by root.

## Actions: `actions.d/`

```bash
#+: cache-clear <app> | empty the cache of an app
action_cache_clear() {
    want_unit "${1:-}"                                # sets $unit, or refuses
    engine exec "$(container_of "$unit")" rm -rf /cache/tmp
    echo "cache of $unit cleared"
}
```

- In a `.sh` file, `cache-clear` calls `action_cache_clear`. The comment is what Claude sees in `help`.
- `#+:` changes something, `#:` only reads. Actions that change something go through the host's
  [mode and limits](limits.md).
- A script in any other language needs the same comments and must be executable. It gets the name of the action and
  its arguments.
- There are at most two arguments, limited to letters, digits and `_ . @ -`. Check them against a list anyway.
- Make it narrow: one app, one effect. Claude will use whatever you add.
- What a script prints is filtered for things that look like credentials.

| Helper in `.sh` files | |
|---|---|
| `want_unit <name>` | sets `$unit`, only if `host.toml` allows it |
| `may_start` | refuses databases and anything that `never` matches |
| `in_use <unit>` | prints why and succeeds when someone is using it |
| `as_user <command>` | runs as the owner of the services |
| `engine <command>` | `docker` or `podman`, as that owner |
| `container_of <unit>` | the name of its container |
| `uctl <verb> <unit>` | `status`, `is-active`, `start` or `restart` |
| `refuse <reason>` | stops; Claude reads the reason |
| `load_secrets <file>` | reads a sops file into the environment |

Settings for your scripts go in `host.toml`, and reach them as environment variables:

```toml
[env]
MY_APP_URL = "http://127.0.0.1:8080"
```

`logs` reads systemd services and containers. For anything else, define `more_logs <name> <lines>`: print the log
and return 0, or return 1 when you don't know the name. For a new kind of `reload`, define `reload_<kind> <unit>`.

## In-use checks: `in-use.d/<kind>.sh`

Define `in_use_<kind> <unit>`. Print a reason and return 0 when a restart would interrupt something, return 1
when it's fine. Switch it on in `host.toml`. `jellyfin`, `stash` and `nzbget` are built in.

```toml
[in_use]
myapp = "kind"
```

## Upgrades: `/etc/fixus/upgrades.d/`

Add `upgrade` to `actions`. For a container, write `<component>.toml` as in
[myapp.toml](https://github.com/oaaler/fixus/blob/main/examples/upgrades.d/myapp.toml). `host.toml` then also needs:

```toml
service_user = "me"                          # the owner of the clone

[upgrade]
repo = "/home/me/containers"                 # git clone with your Compose file or quadlets
quadlets = "/home/me/containers/quadlets"    # where the .container files are
deploy = "/home/me/containers/deploy.sh"     # installs them and restarts what changed
```

With Docker Compose, only `repo` is needed, and `compose` in the recipe.

For anything else, write `<component>.sh` and define `upgrade()`, as in
[apt.sh](https://github.com/oaaler/fixus/blob/main/examples/upgrades.d/apt.sh). End with `status "ok"` or `die "reason"`. Also there: `log`, `newer`,
`wait_ready` (set `READY_URL`), `$version`, `$BACKUP_DIR`.

## Monitors

Any program that prints one `name: detail` line per failing check and exits with 0 (all fine), 1 (something
fails) or 2 (unreachable). Set `monitor = "/path/to/it"`. Keep the part before the first `: ` stable, since
that's how a check is remembered. Built in: `gatus`, `uptime-kuma` and `alertmanager`.

## Notifiers

Any program that takes a title and a message as two arguments. Set `notifier = "/path/to/it"`. Built in:
`stdout`, `pushover` and `ntfy`.

Both get what is in the secrets file and in `[env]` as environment variables.

## The prompt

Put extra rules for Claude in `~/.config/fixus/notes.md`, and what to do per check in `runbook.md`. See the
result with `fixus run --dry-run --fake "name: error"`.
