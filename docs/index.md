<div class="tabula" markdown>

# <span role="img" aria-label="fixus">FIXVS</span>

Fixed · in · place

</div>

**Fixes failing Gatus checks with an AI agent, without giving it a shell.** Claude Code does the thinking, or
[any agent or model you plug in](extending.md#agents). Uptime Kuma and Alertmanager work too.

<div class="wide" markdown>

```mermaid
flowchart LR
    M[Monitoring] -->|failing twice| L[fixus run<br/>timer]
    L --> C[AI agent<br/>headless]
    C -->|only command| F[fixus]
    F --> H1[this machine]
    F -->|restricted SSH key| H2[other hosts]
    C -->|fixed / needs you| N[Notification]
```

</div>

1. A timer asks your monitoring what is failing.
2. If something stays broken, fixus reads the logs, finds the cause and tries the gentlest fix that could work.
3. You get one message saying what happened.

The agent behind it has one command, `fixus`, which does exactly what you listed and nothing else. It starts in watch mode, where
it only tells you what it would do.

## Start

You need Linux with systemd, [Claude Code](https://code.claude.com/docs) or [another agent](extending.md#agents), and
`sops` and `age` for your tokens.

```sh
curl -fsSLO https://raw.githubusercontent.com/oaaler/fixus/main/install.sh
bash install.sh
fixus init
fixus doctor
systemctl --user enable --now fixus.timer
```

Or keep all of it [in a container](container.md), where the agent is locked up as well.

## Next

- [How it works, with one machine or more](how-it-works.md)
- [Let it act, with limits](limits.md)
- [Add more machines](remote-host.md)
- [What protects you, and what doesn't](security.md)
- [Write your own actions, or use another agent](extending.md)

![Grafana dashboard with example data](dashboard.png)
