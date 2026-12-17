# Runbook

Claude follows this. Write down what you would do yourself, one line per check.

| Check | What it means, what to do |
|---|---|
| Media / Jellyfin | `fixctl home status jellyfin`, then its logs. A restart usually helps. |
| Infrastructure / Nightly backup | `fixctl home logs backup` names the part that failed. Run it again with `fixctl home restart backup`. |

Never: delete data.
