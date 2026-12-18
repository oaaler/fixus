# In a container

The container holds the loop and the agent. Your home folder, systemd and Docker or Podman stay outside.

| | Can reach |
|---|---|
| The agent | `fixus` commands, and port 443 of Anthropic and the sites in `web_domains`. It is another user than fixus, and can't read its secrets or history. |
| fixus, in the container | its config, secrets and history, and the network: your monitoring, your notifier, SSH to other hosts |
| This machine, outside | a socket that runs [the actions you allow](limits.md), and nothing else |

fixus itself has normal network access. Only the agent is cut off.

## The image

```sh
git clone https://github.com/oaaler/fixus && cd fixus
podman build --target claude -t localhost/fixus:latest .
```

That is about 330 MB, of which Claude Code is 307. `ghcr.io/oaaler/fixus` has no agent (about 22 MB), since Claude
Code isn't ours to publish. Use it as a base for [your own agent](extending.md#agents).

## With Podman

Copy the files from
[examples/container](https://github.com/oaaler/fixus/blob/main/examples/container/fixus.container): the
`.container` file to `~/.config/containers/systemd/`, the other two to `~/.config/systemd/user/`. This machine
also needs the normal `fixus` program and its `host.toml`, but not the timer. In the `fixus.toml` of the container:

```toml
watch = true                        # look, but change nothing: to try it out
secrets = "/secrets.env"
plain_secrets = true                # the file has to be mode 0600

[hosts]
home = "unix:/host/host.sock"
```

```sh
systemctl --user daemon-reload
systemctl --user enable --now fixctl.socket
systemctl --user start fixus
podman exec fixus fixus doctor
```

Only your own user can open the socket. What comes through it counts as the agent, so the limits always apply and
nothing can be approved through it: see [Modes and limits](limits.md). For that, link the program as `fixctl`
and use it outside the container.

On a server you may want the rules in `/etc/fixus`, owned by root, as `fixus host add` makes them. Use system units
in `/etc/systemd/system` then: in the socket, `SocketUser=` is the account that runs the container; in the service,
`User=` is the one that does the work, and `ExecStart=/usr/local/lib/fixctl/fixctl __answer --root` refuses rules that aren't root's.

### Who may call the socket

A file permission lets in everything that runs as your account. So the host also asks the kernel who is calling.
In `host.toml`:

```toml
[socket]
unit = "fixus.service"   # the caller must belong to this systemd unit
user = "fixus"           # and run as this account (default: the one that runs fixctl)
```

Anyone else is refused. That is written to the audit log and the journal, and the host goes read-only: every
change is refused until a person on that machine runs `fixctl rearm`. A caller that can't be identified is refused
the same way. The agent sees this and reports `needs_human`.

This stops other programs of the same account, but not someone who can already edit your files and `host.toml`.
For a real wall give the container an account of its own, and make the socket a system socket that only that
account can open: [examples/own-account](https://github.com/oaaler/fixus/tree/main/examples/own-account).
`SocketUser=fixus` with `SocketMode=0600` keeps everyone else out, and the service still does its work as you.

Two containers on two machines work as a pair: see [A standby](remote-host.md#a-standby). Set `HostName=` in the
container, since the default name changes.

## With gVisor

Normally a container shares the kernel of the machine. With [gVisor](https://gvisor.dev) it gets one of its own,
so a hole in Linux isn't enough to get out. Put this script next to `runsc` and use it as the runtime:

```sh
#!/bin/sh
exec /home/me/.local/lib/gvisor/release/runsc --host-uds=open --ignore-cgroups "$@"
```

`--host-uds=open` lets it use the socket. `--ignore-cgroups` is for Podman without root, where systemd sets the limits.

## On Kubernetes

Start from
[kubernetes.yaml](https://github.com/oaaler/fixus/blob/main/examples/container/kubernetes.yaml). Keep one replica:
Kubernetes starts it again when it dies, and a second one would work on the same failures. It fixes hosts it
reaches over SSH; there are no actions for things inside the cluster. Use gVisor there (`runtimeClassName`),
because the usual container runtimes don't let the agent be locked up without more rights.
