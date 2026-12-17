#: tailscale | state, health messages and node key expiry
# shellcheck shell=bash
action_tailscale() {
    tailscale status --json | jq -r '"state: \(.BackendState)", "self: \(.Self.HostName) online=\(.Self.Online) key expiry: \(.Self.KeyExpiry // "never")", (.Health // [] | .[] | "health: \(.)")'
}
