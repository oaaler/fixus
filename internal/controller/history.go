package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oaaler/fixus/internal/sys"
)

type used struct {
	Host    string `json:"host"`
	Action  string `json:"action"`
	Refused bool   `json:"refused"`
}

// record is a line of history.jsonl.
type record struct {
	T       int64    `json:"t"`
	Run     string   `json:"run"`
	Result  string   `json:"result"` // fixed, not_fixed, needs_human or failed
	Checks  []string `json:"checks"`
	Summary string   `json:"summary"`
	Seconds float64  `json:"seconds"`
	Turns   int      `json:"turns"`
	Cost    float64  `json:"cost"`
	Known   bool     `json:"known,omitempty"` // a known fix, without Claude
	Actions []used   `json:"actions"`
}

func (c *Controller) history() (out []record) {
	for _, l := range sys.Lines(c.file("history.jsonl")) {
		var r record
		if json.Unmarshal([]byte(l), &r) == nil {
			out = append(out, r)
		}
	}
	return out
}
func (c *Controller) remember(r record) error {
	if r.Actions == nil {
		r.Actions = []used{}
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return sys.Append(c.file("history.jsonl"), string(b)+"\n")
}

var (
	command = regexp.MustCompile(`^\s*fixus ([A-Za-z0-9_-]+) ([a-z][a-z0-9-]*)`)
	refused = regexp.MustCompile(`(?m)^refused: `)
)

// transcript reads what Claude Code printed: the report, the cost, and every fixus command.
func transcript(file string) (report string, r record) {
	b, _ := os.ReadFile(file)
	index := map[string]int{}
	for line := range bytes.Lines(b) {
		var e struct {
			Type, Result string
			DurationMS   float64 `json:"duration_ms"`
			NumTurns     int     `json:"num_turns"`
			Cost         float64 `json:"total_cost_usd"`
			Message      struct{ Content json.RawMessage }
		}
		if json.Unmarshal(line, &e) != nil {
			continue
		}
		if e.Type == "result" {
			report, r.Seconds, r.Turns, r.Cost = e.Result, e.DurationMS/1000, e.NumTurns, e.Cost
			continue
		}
		var blocks []struct {
			Type, ID string
			ToolUse  string `json:"tool_use_id"`
			Input    struct{ Command string }
			Content  json.RawMessage
		}
		if json.Unmarshal(e.Message.Content, &blocks) != nil {
			continue
		}
		for _, k := range blocks {
			if k.Type == "tool_use" {
				if m := command.FindStringSubmatch(k.Input.Command); m != nil {
					index[k.ID] = len(r.Actions)
					r.Actions = append(r.Actions, used{Host: m[1], Action: m[2]})
				}
			} else if i, ok := index[k.ToolUse]; ok && k.Type == "tool_result" {
				var text string
				var parts []struct{ Text string }
				if json.Unmarshal(k.Content, &text) != nil && json.Unmarshal(k.Content, &parts) == nil {
					for _, p := range parts {
						text += p.Text + "\n"
					}
				}
				r.Actions[i].Refused = refused.MatchString(text)
			}
		}
	}
	return report, r
}

// ---- metrics: to a file for node_exporter's textfile collector, and to an OpenTelemetry collector ----

type metric struct {
	name, kind, help string
	labels           [][2]string
	value            float64
}

func b2f(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (c *Controller) collect() []metric {
	now := time.Now()
	last, up, failing := int64(0), true, 0.0
	if l := sys.Lines(c.file("round")); len(l) > 0 { // time, monitor up, failing checks
		if f := strings.Split(l[0], "\t"); len(f) == 3 {
			last, up, failing = number(f[0]), f[1] == "1", float64(number(f[2]))
		}
	}
	h, waiting := c.history(), sys.Lines(c.file("needs-you"))
	var out []metric
	add := func(name, kind, help string, value float64, labels ...string) {
		m := metric{name: "fixus_" + name, kind: kind, help: help, value: value}
		for i := 0; i < len(labels); i += 2 {
			m.labels = append(m.labels, [2]string{labels[i], labels[i+1]})
		}
		out = append(out, m)
	}
	add("loop_last_run_timestamp_seconds", "gauge", "When the loop last ran", float64(last))
	add("loop_running", "gauge", "Claude runs that are busy now", float64(len(c.busy())))
	add("paused", "gauge", "1 while fixus is paused", b2f(paused(c.state)))
	add("monitor_up", "gauge", "1 when the monitoring answered", b2f(up))
	add("checks_failing", "gauge", "Checks that fail now", failing)
	add("checks_waiting", "gauge", "Checks that need a person", float64(len(waiting)))
	for _, w := range waiting {
		step, since := "", now.Unix()
		for _, r := range h {
			if r.Result == "needs_human" && slices.Contains(r.Checks, w) {
				step, since = r.Summary, r.T
			}
		}
		add("check_waiting", "gauge", "A check that needs a person; the value is the last loop time", float64(last),
			"check", w, "step", step, "since", time.Unix(since, 0).Format("2006-01-02 15:04"))
	}
	results := map[string]float64{"fixed": 0, "not_fixed": 0, "needs_human": 0, "failed": 0}
	actions, seconds, cost := map[used]float64{}, 0.0, 0.0
	for _, r := range h {
		if _, ok := results[r.Result]; ok {
			results[r.Result]++
		}
		seconds, cost = seconds+r.Seconds, cost+r.Cost
		for _, a := range r.Actions {
			actions[a]++
		}
	}
	for _, k := range slices.Sorted(maps.Keys(results)) {
		add("runs_total", "counter", "Claude runs by result", results[k], "result", k)
	}
	if len(h) > 0 {
		if code := slices.Index([]string{"fixed", "not_fixed", "needs_human", "failed"}, h[len(h)-1].Result); code >= 0 {
			add("last_run_result", "gauge", "0 fixed, 1 not fixed, 2 needs a person, 3 no result", float64(code))
		}
	}
	add("run_seconds_total", "counter", "Time Claude worked", seconds)
	add("run_cost_usd_total", "counter", "Cost at API prices", cost)
	for a, n := range actions {
		outcome := "done"
		if a.Refused {
			outcome = "refused"
		}
		add("actions_total", "counter", "fixus actions Claude used", n, "host", a.Host, "action", a.Action, "outcome", outcome)
	}
	recent := slices.DeleteFunc(slices.Clone(h), func(r record) bool { return r.T <= now.Unix()-30*86400 })
	for _, r := range sys.Last(recent, 100) {
		add("run_info", "gauge", "A run of the last 30 days; the value is when", float64(r.T),
			"run", r.Run, "result", r.Result, "checks", strings.Join(r.Checks, ", "), "summary", r.Summary)
	}
	for _, w := range c.wishes() {
		add("access_wanted", "gauge", "Runs in which Claude missed this access", float64(w.n), "slug", w.slug, "what", w.what, "why", w.why)
	}
	for _, l := range sys.Lines(c.file("hosts-up")) {
		if name, up, ok := strings.Cut(l, "\t"); ok {
			add("host_up", "gauge", "1 when fixus works on the host", float64(number(up)), "host", name)
		}
	}
	slices.SortStableFunc(out, func(a, b metric) int { return strings.Compare(a.name, b.name) })
	return out
}

func number(s string) int64 { n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64); return n }

var escape = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

func prometheus(all []metric) string {
	var s strings.Builder
	for i, m := range all {
		if i == 0 || all[i-1].name != m.name {
			fmt.Fprintf(&s, "# HELP %s %s\n# TYPE %s %s\n", m.name, m.help, m.name, m.kind)
		}
		s.WriteString(m.name)
		for j, l := range m.labels {
			s.WriteString(map[bool]string{true: "{", false: ","}[j == 0] + l[0] + `="` + escape.Replace(l[1]) + `"`)
		}
		if len(m.labels) > 0 {
			s.WriteString("}")
		}
		s.WriteString(" " + strconv.FormatFloat(m.value, 'f', -1, 64) + "\n")
	}
	return s.String()
}

func otlp(all []metric) ([]byte, error) {
	type m = map[string]any
	now := strconv.FormatInt(time.Now().UnixNano(), 10)
	text := func(k, v string) m { return m{"key": k, "value": m{"stringValue": v}} }
	var list []m
	for i := 0; i < len(all); {
		first, points := all[i], []m{}
		for ; i < len(all) && all[i].name == first.name; i++ {
			attributes := []m{}
			for _, l := range all[i].labels {
				attributes = append(attributes, text(l[0], l[1]))
			}
			points = append(points, m{"attributes": attributes, "startTimeUnixNano": now, "timeUnixNano": now, "asDouble": all[i].value})
		}
		item := m{"name": first.name, "description": first.help, "gauge": m{"dataPoints": points}}
		if first.kind == "counter" {
			delete(item, "gauge")
			item["sum"] = m{"aggregationTemporality": 2, "isMonotonic": true, "dataPoints": points}
		}
		list = append(list, item)
	}
	return json.Marshal(m{"resourceMetrics": []m{{"resource": m{"attributes": []m{text("service.name", "fixus")}},
		"scopeMetrics": []m{{"scope": m{"name": "fixus"}, "metrics": list}}}}})
}

func (c *Controller) writeMetrics() error {
	if info, err := os.Stat(c.file("hosts-up")); err != nil || info.Size() == 0 || time.Since(info.ModTime()) > time.Hour {
		var l []string
		for _, h := range c.hostNames() {
			l = append(l, fmt.Sprintf("%s\t%.0f", h, b2f(c.on(h, "", nothing{}, nothing{}, "help") == 0)))
		}
		if err := sys.Write(c.file("hosts-up"), sys.Join(l), 0o600); err != nil {
			return err
		}
	}
	all := c.collect()
	err := sys.Write(c.Metrics.File, prometheus(all), 0o644)
	if c.Metrics.OTLP != "" {
		body, e := otlp(all)
		if e == nil {
			var code int
			code, _, e = sys.Request("POST", strings.TrimSuffix(c.Metrics.OTLP, "/")+"/v1/metrics", map[string]string{"Content-Type": "application/json"}, string(body), 10*time.Second)
			if e == nil && code >= 400 {
				e = fmt.Errorf("HTTP %d", code)
			}
		}
		if e != nil {
			err = errors.Join(err, fmt.Errorf("sending metrics failed: %w", e))
		}
	}
	return err
}

type nothing struct{}

func (nothing) Write(p []byte) (int, error) { return len(p), nil }

// ---- what Claude was missing: needs.tsv has date, checks, slug, what, why ----

type wish struct {
	n                             int
	last, checks, slug, what, why string
}

func (c *Controller) wishes() []wish {
	bySlug := map[string]*wish{}
	for _, l := range sys.Lines(c.file("needs.tsv")) {
		if f := strings.Split(l, "\t"); len(f) >= 5 {
			w := bySlug[f[2]]
			if w == nil {
				w = &wish{}
				bySlug[f[2]] = w
			}
			*w = wish{w.n + 1, f[0], f[1], f[2], f[3], f[4]}
		}
	}
	var out []wish
	for _, k := range slices.Sorted(maps.Keys(bySlug)) {
		out = append(out, *bySlug[k])
	}
	slices.SortStableFunc(out, func(a, b wish) int { return b.n - a.n })
	return out
}
