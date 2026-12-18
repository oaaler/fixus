# What protects you, and what doesn't

**The agent can only run `fixus` commands.** Claude Code, the default, denies every other command, file access and tool.
Web pages are limited to the sites in `web_domains`. If you plug in [another agent](extending.md#agents), this
part is up to that agent; the rest of this page still holds.

**`fixus` can only do what is listed.** Arguments are checked against a strict pattern and never reach a
shell. Units must be allowed in `host.toml`. Databases are never restarted.

**The remote key can only run `fixctl`.** There the code and config must be owned by root, so the
account it logs in to can't widen its own permissions. Give it
[an account of its own](remote-host.md#an-account-with-little-power), with sudo only for what you allow.

**Only the fixus container may use the socket.** The kernel says who is calling, and anyone else is refused, logged,
and locks the host read-only until you run `fixctl rearm` there ([details](container.md#who-may-call-the-socket)).
Over a socket or SSH the agent also reads logs only of what it may touch, and at most `calls_per_minute` calls.

**In the [container](container.md) the agent is locked up as well.** There it is another user that can't read
fixus's secrets, and it reaches no network except the sites you allow, whichever agent you use. Installed
without the container, it runs as your own user, and only its own command rules hold it back.

**The program is built in the open.** Releases have checksums and a signed build record:
`gh attestation verify fixus-linux-amd64 -R oaaler/fixus`.

**Secrets stay out of reach.** The agent gets its own login token and nothing else from your secrets. Logs
are filtered for things that look like credentials.

**Each host limits itself.** One change at a time, a maximum per hour, one restart per problem, and a
[watch or ask mode](limits.md). The agent can't approve, pause or reset anything. What comes in over SSH or a
socket always counts as the agent, so even a controller that was taken over stays within these limits. Only on the
machine itself does a host believe that you are you.

**A shell, if you switch it on.** `actions = ["shell"]` in `host.toml` adds `sh '<command>'`: any command, as the
account that runs `fixctl`. That gives up the protection above on that host. A log line that fools the agent can then do
whatever the account can, and read whatever it can read. It is off by default, obeys `mode` and the limits, and every
command goes to the journal and the audit log (the account can change the audit log, not the journal).

What's left:

- The log filter is a pattern. It can miss an unusual secret, and logs are sent to the company behind the model.
- Logs can contain text written by strangers, who may try to instruct the agent. The prompt tells it to ignore
  that, but the real limit is what your actions allow. Keep them narrow.
- A restart can interrupt someone. In-use checks exist for Jellyfin, Stash and NZBGet only.
- `reboot` and `upgrade` are off until you add them to `actions`. An upgrade can go wrong even with a rollback.
- Runs cost tokens. `runs_per_hour`, `retry_after` and `time_limit` limit that.

Transcripts of the last 30 days are in `~/.local/state/fixus/runs/`.
