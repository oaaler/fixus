# fixus

**Fixes failing Gatus checks with Claude, without giving it a shell.** Uptime Kuma and Alertmanager work too.

```mermaid
flowchart LR
    M[Monitoring] -->|failing twice| L[fixus run<br/>timer]
    L --> C[Claude<br/>headless]
    C -->|only command| F[fixus]
    F --> H1[this machine]
    F -->|restricted SSH key| H2[other hosts]
    C -->|fixed / needs you| N[Notification]
```

1. A timer asks your monitoring what is failing.
2. If something stays broken, Claude reads the logs, finds the cause and tries the gentlest fix that could work.
3. You get one message saying what happened.

Its only command is `fixus`, which does exactly what you listed and nothing else. It starts in watch mode, where
it only tells you what it would do.

## Start

You need Linux with systemd, [Claude Code](https://code.claude.com/docs), and `sops` and `age`
for your tokens.

```sh
curl -fsSLO https://raw.githubusercontent.com/oaaler/fixus/main/install.sh
bash install.sh
fixus init
fixus doctor
systemctl --user enable --now fixus.timer
```

## Next

- [Let it act, with limits](limits.md)
- [Add more machines](remote-host.md)
- [What protects you, and what doesn't](security.md)
- [Write your own actions](extending.md)

![Grafana dashboard with example data](dashboard.png)
