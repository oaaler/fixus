# Dashboard and metrics

Import [grafana/fixctl.json](../grafana/fixctl.json) in Grafana and pick your Prometheus data source.

![The dashboard with example data](dashboard.png)

`fixloop` writes its metrics every time it runs. There are two ways to get them into Prometheus:

- **node_exporter:** point its textfile collector at the file, with
  `METRICS_FILE=/var/lib/node_exporter/textfile/fixctl.prom` in `fixctl.conf`. The default is
  `~/.local/state/fixctl/metrics.prom`.
- **OpenTelemetry collector:** set `METRICS_OTLP=http://127.0.0.1:4318`. Its metrics expiration must be longer than
  the time between two runs of the loop.

They include check names and Claude's one-line summaries, so treat them like the rest of your monitoring.

| Metric | |
|---|---|
| `fixctl_loop_last_run_timestamp_seconds` | when the loop last ran; alert when it gets old |
| `fixctl_loop_running` | 1 while Claude is working |
| `fixctl_monitor_up`, `fixctl_host_up{host}` | what the loop can reach; hosts are tried hourly |
| `fixctl_checks_failing`, `fixctl_checks_waiting` | failing now, and waiting for a person |
| `fixctl_check_waiting{check,step,since}` | what a person has to do; the value is the last loop time |
| `fixctl_last_run_result` | 0 fixed, 1 not fixed, 2 needs a person, 3 no result |
| `fixctl_runs_total{result}`, `fixctl_run_seconds_total`, `fixctl_run_cost_usd_total` | totals |
| `fixctl_run_info{run,result,checks,summary}` | the last 100 runs of the last 30 days; the value is when |
| `fixctl_actions_total{host,action,outcome}` | what Claude ran, `done` or `refused` |
| `fixctl_access_wanted{slug,what,why}` | what Claude was missing |

The same history is in `fixctl history` and `~/.local/state/fixctl/history.jsonl`.
