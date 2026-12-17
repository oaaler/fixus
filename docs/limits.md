# Modes, limits and the off switch

Each host keeps its own rules, in its `host.conf`. They hold no matter how many controllers talk to it.

| In `host.conf` | Default | |
|---|---|---|
| `MODE` | `act` | `watch`: Claude reads and tells you what it would do. `ask`: you approve each change. `act`: it does it. |
| `MAX_CHANGES_PER_HOUR` | 10 | changes Claude may make on this host |
| `RESTART_LIMIT` | 86400 | one restart per unit and problem in this many seconds, until it is fixed |
| `NO_RESTART_LIMIT` | | units that are jobs, where running again is normal |

Only one change happens at a time, and none while an upgrade runs. The limits don't limit you when you run `fixus` by hand.

```sh
fixus <host> audit          # every change that was made or refused
fixus <host> pending        # ask mode: what waits for you
fixus <host> approve 3
```

On the controller, in `fixus.conf`:

- `MAX_RUNS_PER_HOUR` (6): Claude runs. You get one message when it's reached.
- `MAX_PARALLEL` (2): Claude runs at the same time. New failures don't wait for a long upgrade. Checks that fail
  together go to one run, and each run knows what the others are working on.
- `KNOWN_FIXES`: tried once before Claude is asked, under the same limits. If the check is still failing at
  the next round, Claude takes over and is told what was tried.

```bash
KNOWN_FIXES=(["Media / Jellyfin"]="home start jellyfin")
```

**Off switch:** `fixus pause`, or `fixus pause 2h`. `fixus resume` turns it on again.

## Updating

Update the remote hosts first, then the controller.
