# The history of runs, and metrics made from it. history.jsonl has one line per Claude run.
# Metrics go to $METRICS_FILE (Prometheus text, for node_exporter's textfile collector) and, when
# METRICS_OTLP is set, to an OpenTelemetry collector.
# shellcheck shell=bash disable=SC2154
run_record() {  # <transcript> <run> <time> <result> <summary>; check names on stdin -> one JSON line
    local checks; checks=$(jq -Rnc '[inputs | select(. != "")]')
    jq -sc --arg run "$2" --argjson t "$3" --arg result "$4" --arg summary "$5" --argjson checks "$checks" '
        (map(select(.type == "result")) | last // {}) as $r
        | ([.[] | select(.type == "user") | .message.content | arrays | .[] | select(.type == "tool_result")
            | {key: .tool_use_id, value: (.content | if type == "array" then (map(.text? // "") | join("\n")) else tostring end)}] | from_entries) as $out
        | {t: $t, run: $run, result: $result, checks: $checks, summary: $summary,
           seconds: (($r.duration_ms // 0) / 1000), turns: ($r.num_turns // 0), cost: ($r.total_cost_usd // 0),
           actions: [.[] | select(.type == "assistant") | .message.content | arrays | .[] | select(.type == "tool_use") | . as $u
               | (.input.command? // "" | capture("^\\s*fixus (?<host>[A-Za-z0-9_-]+) (?<action>[a-z][a-z-]*)")?)
               | . + {refused: (($out[$u.id] // "") | test("(^|\n)refused: "))}]}' "$1" 2>/dev/null ||
        jq -nc --arg run "$2" --argjson t "$3" --arg result "$4" --arg summary "$5" --argjson checks "$checks" \
            '{t: $t, run: $run, result: $result, checks: $checks, summary: $summary, seconds: 0, turns: 0, cost: 0, actions: []}'
}

metrics_json() {  # <last round> <monitor up 0/1> <failing> <busy runs> -> [{name, type, help, labels, value}]
    jq -sc --argjson now "$1" --argjson up "$2" --argjson failing "$3" --argjson running "$4" \
        --argjson paused "$(paused && echo 1 || echo 0)" --rawfile waiting "$state/needs-you" --rawfile needs "$state/needs.tsv" --rawfile hosts "$state/hosts-up" '
        def m($name; $type; $help; $labels; $value): {name: ("fixus_" + $name), type: $type, help: $help, labels: $labels, value: $value};
        def rows: split("\n") | map(select(. != ""));
        . as $h
        | ({fixed: 0, not_fixed: 1, needs_human: 2, failed: 3}) as $code
        | [ m("loop_last_run_timestamp_seconds"; "gauge"; "When the loop last ran"; {}; $now),
            m("loop_running"; "gauge"; "Claude runs that are busy now"; {}; $running),
            m("paused"; "gauge"; "1 while fixus is paused"; {}; $paused),
            m("monitor_up"; "gauge"; "1 when the monitoring answered"; {}; $up),
            m("checks_failing"; "gauge"; "Checks that fail now"; {}; $failing),
            m("checks_waiting"; "gauge"; "Checks that need a person"; {}; ($waiting | rows | length)),
            ($waiting | rows[] as $c | ([$h[] | select(.result == "needs_human" and (.checks | index($c)))] | last) as $r
                | m("check_waiting"; "gauge"; "A check that needs a person; the value is the last loop time";
                    {check: $c, step: ($r.summary // ""), since: ($r.t // $now | strflocaltime("%Y-%m-%d %H:%M"))}; $now)),
            ($code | keys[] as $k | m("runs_total"; "counter"; "Claude runs by result"; {result: $k}; ([$h[] | select(.result == $k)] | length))),
            (if $h == [] then empty else m("last_run_result"; "gauge"; "0 fixed, 1 not fixed, 2 needs a person, 3 no result"; {}; $code[$h[-1].result] // 3) end),
            m("run_seconds_total"; "counter"; "Time Claude worked"; {}; ([$h[].seconds] | add // 0)),
            m("run_cost_usd_total"; "counter"; "Cost at API prices"; {}; ([$h[].cost] | add // 0)),
            ([$h[].actions[]] | group_by([.host, .action, .refused])[] |
                m("actions_total"; "counter"; "fixus actions Claude used"; {host: .[0].host, action: .[0].action, outcome: (if .[0].refused then "refused" else "done" end)}; length)),
            ([$h[] | select(.t > $now - 30 * 86400)] | .[-100:][] |
                m("run_info"; "gauge"; "A run of the last 30 days; the value is when"; {run, result, checks: (.checks | join(", ")), summary}; .t)),
            ($needs | rows | map(split("\t")) | group_by(.[2])[] |
                m("access_wanted"; "gauge"; "Runs in which Claude missed this access"; {slug: .[-1][2], what: .[-1][3], why: .[-1][4]}; length)),
            ($hosts | rows[] | split("\t") | m("host_up"; "gauge"; "1 when fixus works on the host"; {host: .[0]}; (.[1] | tonumber)))
          ]' "$state/history.jsonl"
}

write_metrics() {
    local json h at up failing busy=0
    IFS=$'\t' read -r at up failing < "$state/round"
    for h in "$runtime"/runs/*/lock; do if [[ -e $h ]] && ! flock -n "$h" true; then busy=$((busy + 1)); fi; done
    touch "$state"/{history.jsonl,needs-you,needs.tsv,hosts-up}
    if [[ ! -s $state/hosts-up || -n $(find "$state/hosts-up" -mmin +60) ]]; then   # hourly
        for h in "${!HOSTS[@]}"; do
            if "$root/bin/fixus" "$h" help > /dev/null 2>&1 < /dev/null; then printf '%s\t1\n' "$h"; else printf '%s\t0\n' "$h"; fi
        done > "$state/hosts-up.new"; mv "$state/hosts-up.new" "$state/hosts-up"
    fi
    json=$(metrics_json "${at:-0}" "${up:-1}" "${failing:-0}" "$busy") || return 1
    jq -r 'def esc: gsub("\\\\"; "\\\\") | gsub("\""; "\\\"") | gsub("\n"; "\\n");
        group_by(.name)[] | "# HELP \(.[0].name) \(.[0].help)", "# TYPE \(.[0].name) \(.[0].type)",
        (.[] | .name + (if .labels == {} then "" else "{" + ([.labels | to_entries[] | "\(.key)=\"\(.value | tostring | esc)\""] | join(",")) + "}" end) + " \(.value)")' \
        <<< "$json" > "$METRICS_FILE.new" && mv "$METRICS_FILE.new" "$METRICS_FILE"
    [[ -n $METRICS_OTLP ]] || return 0
    jq -c --arg ns "$(date +%s%N)" '{resourceMetrics: [{resource: {attributes: [{key: "service.name", value: {stringValue: "fixus"}}]},
        scopeMetrics: [{scope: {name: "fixus"}, metrics: [group_by(.name)[] |
            {name: .[0].name, description: .[0].help} + (
            [.[] | {attributes: [.labels | to_entries[] | {key, value: {stringValue: (.value | tostring)}}], startTimeUnixNano: $ns, timeUnixNano: $ns, asDouble: .value}] as $p
            | if .[0].type == "counter" then {sum: {aggregationTemporality: 2, isMonotonic: true, dataPoints: $p}} else {gauge: {dataPoints: $p}} end)]}]}]}' <<< "$json" |
        curl -fsS -m 10 -o /dev/null -H 'Content-Type: application/json' --data-binary @- "${METRICS_OTLP%/}/v1/metrics" || echo "sending metrics failed" >&2
}
