# What protects you, and what doesn't

**Claude can only run `fixctl`.** Claude Code denies every other command, file access and tool. Web pages are
limited to the sites in `WEB_DOMAINS`.

**`fixctl` can only do what is listed.** Arguments are checked against a strict pattern and never reach a
shell. Units must be allowed in `host.conf`. Databases are never restarted.

**The remote key can only run `fixer-actions`.** There the code and config must be owned by root, so the
account it logs in to can't widen its own permissions.

**Secrets stay out of reach.** Claude's environment has its own login token and nothing else of yours. Logs
are filtered for things that look like credentials.

What's left:

- The log filter is a pattern. It can miss an unusual secret, and logs are sent to Anthropic.
- Logs can contain text written by strangers, who may try to instruct Claude. The prompt tells it to ignore
  that, but the real limit is what your actions allow. Keep them narrow.
- A restart can interrupt someone. In-use checks exist for Jellyfin, Stash and NZBGet only.
- `reboot` and `upgrade` are off until you add them to `ACTIONS`. An upgrade can go wrong even with a rollback.
- Runs cost tokens. `RETRY_AFTER`, `MAX_TURNS` and `TIME_LIMIT` limit that.

Transcripts of the last 30 days are in `~/.local/state/fixctl/runs/`.
