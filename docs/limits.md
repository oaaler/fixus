# Modes, limits and the off switch

Each host keeps its own rules, in its `host.toml`. They hold no matter how many controllers talk to it.

```toml
mode = "ask"             # watch: the agent reads and tells you what it would do
                         # ask: you approve each change
                         # act: it does it
jobs = ["backup"]        # running these again is normal, so it doesn't count as a restart

[limits]
changes_per_hour = 10    # that the agent may make on this host
restart_every = "24h"    # one restart per unit and problem, until it is fixed
```

Only one change happens at a time, and none while an upgrade runs. The limits don't apply when you run `fixus`
by hand.

```sh
fixus <host> audit          # every change that was made or refused
fixus <host> pending        # ask mode: what waits for you
fixus <host> approve 3
```

On the controller, in `fixus.toml`:

```toml
[limits]
runs_per_hour = 6        # agent runs. You get one message when it's reached.
parallel = 2             # runs at the same time
time_limit = "75m"       # per run

[known_fixes]
"Media / Jellyfin" = "home start jellyfin"
```

- **Runs at the same time:** new failures don't wait for a long upgrade. Checks that fail together go to one run,
  and each run knows what the others are working on.
- **Known fixes** are tried once before the agent is asked, under the same limits. If the check is still failing at
  the next round, the agent takes over and is told what was tried.

**Off switch:** `fixus pause`, or `fixus pause 2h`. `fixus resume` turns it on again.

## Updating

Run `install.sh` again on the controller, then `fixus host add` for each host, with the same name and address.
That only replaces the program; your config and keys stay.

Version 0.3 and older had Bash config files. `fixus migrate` converts them and leaves the old ones in place. On a
remote host, run `sudo fixus migrate /etc/fixus` with the new program.
