# On your tailnet

fixus can be a node of your [Tailscale](https://tailscale.com) tailnet, with its own identity, and the hosts then
let in whoever the tailnet says it is. There is no SSH key to make, copy or pin.

```mermaid
flowchart LR
    subgraph C[fixus container]
        F[fixus] --> T[tailscaled<br/>userspace, tag:fixus]
    end
    T -->|WireGuard| H[fixctl on 100.x.y.z:7022<br/>asks its tailscaled: whois?]
```

## In the container

In `fixus.toml`:

```toml
[tailnet]
up = true                  # start tailscaled here, and join
hostname = "fixus-zingol"  # its name on the tailnet (default: standby name)
tag = "tag:fixus"          # the tag from your ACL

[hosts]
vps = "tailnet:100.76.236.120:7022"
zingol = "tailnet:100.81.200.31:7022"
```

Put an auth key, once, in your secrets as `TS_AUTHKEY`. Make it in the admin console: one use, tagged `tag:fixus`.
The node key then lives in the state folder (`/state/tailscale`), which the agent can't read. Tagged nodes don't
expire.

The container has no network device under gVisor, so tailscaled runs in userspace and gives fixus a SOCKS5 proxy
on `127.0.0.1:1055`. Only addresses of the tailnet go through it. The agent is in a network of its own and can't
reach the proxy.

## On a host

`fixctl` listens on the tailnet address of the machine ([a socket unit](https://github.com/oaaler/fixus/blob/main/examples/container/fixctl-tailnet.socket)
and `fixctl@.service`), and asks its own tailscaled who is calling. In `host.toml`:

```toml
[tailnet]
tag = "tag:fixus"
nodes = ["fixus-zingol", "fixus-vps"]   # optional: only these
```

Anyone else is refused, logged, and the host goes read-only until `fixctl rearm`. Your own programs on the same
machine count as the machine's node, not as fixus, so they are refused too.

The account that runs `fixctl` must be allowed to ask tailscaled: `sudo tailscale set --operator=<account>`.

## The ACL

The check in fixctl is the second layer. The first is the policy of your tailnet:

```json
{
  "tagOwners": {"tag:fixus": ["autogroup:admin"]},
  "acls": [{"action": "accept", "src": ["tag:fixus"], "dst": ["tag:vps:7022", "100.81.200.31:7022", "tag:vps:8085"]}]
}
```

Whoever can add a node with that tag can call fixctl, so keep `tagOwners` short and turn on
[tailnet lock](https://tailscale.com/kb/1226/tailnet-lock). Without Tailscale you still have the socket and SSH:
sshd stays as the way in when the tailnet is down.
