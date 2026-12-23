<img src="docs/assets/icon.svg" alt="" width="96" align="right">

# fixus

**Fixes failing Gatus checks with an AI agent, without giving it a shell.** Claude Code does the thinking, or any agent you plug in.

*Fixus* is Latin for "fixed in place", and nearly rhymes with status. The icon is a *tabula ansata*, the plate that
Romans nailed to a wall.

A timer asks your monitoring what is failing. If something stays broken, fixus
reads the logs, finds the cause and tries a fix. The agent behind it has one command, `fixus`, which can do exactly what you listed and nothing else. You get one message saying what
happened.

```mermaid
flowchart LR
    M[Gatus, Uptime Kuma<br/>or Alertmanager] -->|failing twice| L[fixus run<br/>timer]
    L --> C[AI agent<br/>headless]
    C -->|only command| F[fixus]
    F --> H1[this machine]
    F -->|restricted SSH key| H2[other hosts]
    C -->|fixed / needs you| N[Notification]
    C -.->|what it was missing| W[fixus needs]
```

## What it does

- **Reads first.** Logs of every service, then a cause, then an action, then a check that it worked.
- **Gentlest fix first.** Reload, start, restart, in that order. A restart is refused while the app is in
  use, and when it already failed to fix the same problem.
- **You choose how far it goes.** Per host: only watch, ask first, or act. With limits and an off switch.
- **Upgrades with a way back.** Dump the database, upgrade, wait for health, roll back if it stays unhealthy.
- **Your choice of agent.** Claude Code is built in. Any other agent or model is [one setting](docs/extending.md#agents).
- **Tells you what it lacked.** `fixus needs` lists the access that would have helped. It can't grant
  itself any.
- **Secrets stay encrypted.** Tokens are read from a sops + age file and the agent gets only its own.

![Grafana dashboard with example data](docs/dashboard.png)

## Quick start

You need Linux with systemd, [Claude Code](https://code.claude.com/docs) (or [another agent](docs/extending.md#agents)) and a
[Gatus](https://github.com/TwiN/gatus), Uptime Kuma or Alertmanager. `sops` and `age` keep your tokens
encrypted. Docker Compose containers and Podman quadlets are found by themselves; list other systemd services.

```sh
curl -fsSLO https://raw.githubusercontent.com/oaaler/fixus/main/install.sh
bash install.sh
fixus init                                                   # asks a few questions
fixus doctor
fixus run --dry-run --fake "Media / Jellyfin: status 502"    # shows the prompt, changes nothing
systemctl --user enable --now fixus.timer
```

It starts in **watch mode**: fixus looks into failures and tells you what it would do. When you trust it, set
`mode = "act"` (or `"ask"`) in `~/.config/fixus/host.toml`.

Another machine takes one command:

```sh
fixus host add vps me@vps.example.com
```

### In a container

The loop and the agent can run in a container, under gVisor if you like. The agent then can't read your files or
fixus's secrets, and reaches only its model and the sites you allow. Two of them work as a pair, where one takes over when the other is
silent, and it runs on Kubernetes too. See [docs/container.md](docs/container.md).

## Commands

| Command | |
|---|---|
| `fixus init`, `fixus host add` | setup |
| `fixus run` | one round, what the timer does |
| `fixus <host> help` | what can be done on a host |
| `fixus <host> logs <unit>` | any action, by hand |
| `fixus monitor --all` | every check |
| `fixus history` | the last runs and what happened |
| `fixus needs` | what fixus was missing, most wanted first |
| `fixus pause 2h` | stop for a while; `fixus resume` |
| `fixus <host> audit` | every change made or refused there |
| `fixus doctor` | check the setup |

## Extend it

fixus is one program. What you add are small scripts next to your config, so updates don't touch them.

| To add | Put a file in | Example |
|---|---|---|
| an action | `actions.d/` | [certs.sh](examples/actions.d/certs.sh) |
| an "is it in use?" check | `in-use.d/` | [how](docs/extending.md#in-use-checks-in-usedkindsh) |
| an upgrade | `upgrades.d/` | [myapp.toml](examples/upgrades.d/myapp.toml), [apt.sh](examples/upgrades.d/apt.sh) |
| a monitor | anywhere, set `monitor` | [how](docs/extending.md#monitors) |
| a notifier | anywhere, set `notifier` | [how](docs/extending.md#notifiers) |
| an agent | anywhere, set `agent` | [openai.py](examples/agents/openai.py), [how](docs/extending.md#agents) |

A whole action:

```bash
#: uptime | how long this host has been up
action_uptime() { uptime -p; }
```

More in [docs/extending.md](docs/extending.md).

## Docs

As a site: https://oaaler.github.io/fixus/

- [How it works, with one machine or more](docs/how-it-works.md)
- [In a container, with gVisor or on Kubernetes](docs/container.md)
- [Modes, limits and the off switch](docs/limits.md)
- [More machines, and a standby](docs/remote-host.md)
- [Secrets with sops and age](docs/secrets.md)
- [Grafana dashboard and metrics](docs/metrics.md)
- [Write your own actions, monitors and notifiers, or use another agent](docs/extending.md)
- [What protects you, and what doesn't](docs/security.md)

## Development

`go build .` builds it and `go test ./...` runs the small tests. `tests/run.sh` runs everything against fake services in a temporary folder. `tests/real.sh` breaks and upgrades
real containers over SSH; it runs on GitHub, on a machine that is thrown away.
`tests/docs.sh` checks that commands, settings and metrics in the docs exist. Releases: run the "release" workflow on `main` and pick patch, minor or major (a pushed `v*` tag works too).

MIT license. Not affiliated with Anthropic or the Gatus project.
