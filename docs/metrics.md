# Dashboard and metrics

Import [grafana/fixus.json](https://github.com/oaaler/fixus/blob/main/grafana/fixus.json) in Grafana and pick your Prometheus data source.

![The dashboard with example data](dashboard.png)

`fixus run` writes its metrics every time it runs. There are two ways to get them into Prometheus:

- **node_exporter:** point its textfile collector at the file, with
  `file = "/var/lib/node_exporter/textfile/fixus.prom"` under `[metrics]` in `fixus.toml`. The default is
  `~/.local/state/fixus/metrics.prom`.
- **OpenTelemetry collector:** set `otlp = "http://127.0.0.1:4318"` there. Its metrics expiration must be longer than
  the time between two runs of the loop.

They include check names and the agent's one-line summaries, so treat them like the rest of your monitoring.

| Metric | |
|---|---|
| `fixus_loop_last_run_timestamp_seconds` | when the loop last ran; alert when it gets old |
| `fixus_paused` | 1 while paused |
| `fixus_loop_running` | agent runs that are busy now |
| `fixus_monitor_up`, `fixus_host_up{host}` | what the loop can reach; hosts are tried hourly |
| `fixus_checks_failing`, `fixus_checks_waiting` | failing now, and waiting for a person |
| `fixus_check_waiting{check,step,since}` | what a person has to do; the value is the last loop time |
| `fixus_last_run_result` | 0 fixed, 1 not fixed, 2 needs a person, 3 no result |
| `fixus_runs_total{result}`, `fixus_run_seconds_total`, `fixus_run_cost_usd_total` | totals; the cost is only known for Claude |
| `fixus_run_info{run,result,checks,summary}` | the last 100 runs of the last 30 days; the value is when |
| `fixus_actions_total{host,action,outcome}` | what the agent ran, `done` or `refused` |
| `fixus_access_wanted{slug,what,why}` | what the agent was missing |

The same history is in `fixus history` and `~/.local/state/fixus/history.jsonl`.
