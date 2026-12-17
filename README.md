# fixctl

**Let Claude fix your homelab when the monitoring goes red, without giving it a shell.**

A timer asks your monitoring what is failing. If something stays broken, headless
[Claude Code](https://code.claude.com/docs) reads the logs, finds the cause and tries a fix. Its only
command is `fixctl`, which can do exactly what you listed and nothing else. You get one message saying what
happened.

```mermaid
flowchart LR
    M[Monitoring<br/>Gatus] -->|failing twice| L[fixloop<br/>timer]
    L --> C[Claude<br/>headless]
    C -->|only command| F[fixctl]
    F --> H1[this machine]
    F -->|restricted SSH key| H2[other hosts]
    C -->|fixed / needs you| N[Notification]
    C -.->|what it was missing| W[fixctl needs]
```

## What it does

- **Reads first.** Logs of every service, then a cause, then an action, then a check that it worked.
- **Gentlest fix first.** Reload, start, restart, in that order. A restart is refused while the app is in
  use, and when it already failed to fix the same problem.
- **Upgrades with a way back.** Dump the database, upgrade, wait for health, roll back if it stays unhealthy.
- **Tells you what it lacked.** `fixctl needs` lists the access that would have helped. It can't grant
  itself any.
- **Secrets stay encrypted.** Tokens are read from a sops + age file and never reach Claude.

![Grafana dashboard with example data](docs/dashboard.png)

## Quick start

You need Linux with systemd, bash, `jq`, `curl`, [Claude Code](https://code.claude.com/docs) and a
[Gatus](https://github.com/TwiN/gatus). `sops` and `age` are needed for the secrets file. Podman quadlets
are picked up automatically; other systemd services work when you list them.

```sh
git clone https://github.com/oaaler/fixctl && cd fixctl
./install.sh
$EDITOR ~/.config/fixctl/fixctl.conf    # your hosts and your Gatus URL
$EDITOR ~/.config/fixctl/host.conf      # what may be restarted here
$EDITOR ~/.config/fixctl/runbook.md     # what you would do yourself, one line per check
fixctl doctor
fixloop --dry-run --fake "Media / Jellyfin: status 502"    # shows the prompt, changes nothing
systemctl --user enable --now fixloop.timer
```

Claude uses your own login, or a token from the [secrets file](docs/secrets.md).

## Commands

| Command | |
|---|---|
| `fixctl <host> help` | what can be done on a host |
| `fixctl <host> logs <unit>` | any action, by hand |
| `fixctl monitor --all` | every check |
| `fixctl history` | the last runs and what happened |
| `fixctl needs` | what Claude was missing, most wanted first |
| `fixctl doctor` | check the setup |

## Extend it

Everything is a small bash file in a folder. Yours go next to your config, so updates don't touch them.

| To add | Put a file in | Example |
|---|---|---|
| an action | `actions.d/` | [certs.sh](examples/actions.d/certs.sh) |
| an "is it in use?" check | `in-use.d/` | [jellyfin.sh](host/in-use/jellyfin.sh) |
| an upgrade | `upgrades.d/` | [myapp.sh](examples/upgrades.d/myapp.sh), [apt.sh](examples/upgrades.d/apt.sh) |
| a monitor | anywhere, set `MONITOR` | [gatus.sh](monitors/gatus.sh) |
| a notifier | anywhere, set `NOTIFIER` | [ntfy.sh](notifiers/ntfy.sh) |

A whole action:

```bash
#: uptime | how long this host has been up
action_uptime() { uptime -p; }
```

More in [docs/extending.md](docs/extending.md).

## Docs

- [Add a remote host](docs/remote-host.md)
- [Secrets with sops and age](docs/secrets.md)
- [Grafana dashboard and metrics](docs/metrics.md)
- [Write your own actions, monitors and notifiers](docs/extending.md)
- [What protects you, and what doesn't](docs/security.md)

## Development

`tests/run.sh` runs everything against fake services in a temporary folder.

MIT license. Not affiliated with Anthropic.
