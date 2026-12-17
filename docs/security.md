# What protects you, and what doesn't

**Claude can only run `fixus`.** Claude Code denies every other command, file access and tool. Web pages are
limited to the sites in `WEB_DOMAINS`.

**`fixus` can only do what is listed.** Arguments are checked against a strict pattern and never reach a
shell. Units must be allowed in `host.conf`. Databases are never restarted.

**The remote key can only run `fixus-host`.** There the code and config must be owned by root, so the
account it logs in to can't widen its own permissions.

**Secrets stay out of reach.** Claude's environment has its own login token and nothing else of yours. Logs
are filtered for things that look like credentials.

**Each host limits itself.** One change at a time, a maximum per hour, one restart per problem, and a
[watch or ask mode](limits.md). Claude can't approve, pause or reset anything. The controller tells the host
which calls are Claude's, so these limits trust the controller; what is allowed at all doesn't.

What's left:

- The log filter is a pattern. It can miss an unusual secret, and logs are sent to Anthropic.
- Logs can contain text written by strangers, who may try to instruct Claude. The prompt tells it to ignore
  that, but the real limit is what your actions allow. Keep them narrow.
- A restart can interrupt someone. In-use checks exist for Jellyfin, Stash and NZBGet only.
- `reboot` and `upgrade` are off until you add them to `ACTIONS`. An upgrade can go wrong even with a rollback.
- Runs cost tokens. `MAX_RUNS_PER_HOUR`, `RETRY_AFTER`, `MAX_TURNS` and `TIME_LIMIT` limit that.

Transcripts of the last 30 days are in `~/.local/state/fixus/runs/`.
