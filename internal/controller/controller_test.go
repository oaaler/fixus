package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/oaaler/fixus/internal/host"
)

func TestMonitors(t *testing.T) {
	for _, c := range []struct {
		name, kind, answer, want string
		down                     bool
	}{
		{"gatus", "gatus", `[{"name":"Wiki","group":" Apps","results":[{"success":true},{"success":false,"errors":["status 502","late"]}]},{"name":"New","group":"Apps","results":[]},{"name":"Ok","group":"Apps","results":[{"success":true}]}]`,
			"Apps / Wiki: status 502; late", false},
		{"gatus web page", "gatus", `<html>login</html>`, "", true},
		{"kuma", "uptime-kuma", "monitor_status{monitor_id=\"1\",monitor_name=\"Wiki\",monitor_type=\"http\"} 1\nmonitor_status{monitor_name=\"My \\\"DB\\\"\",monitor_url=\"x\"} 0\n", `My "DB": down`, false},
		{"kuma fine", "uptime-kuma", "monitor_status{monitor_name=\"Wiki\"} 1\n", "", false},
		{"kuma web page", "uptime-kuma", "login page", "", true},
		{"alertmanager", "alertmanager", `[{"labels":{"alertname":"Disk full","instance":"vps:9100"},"annotations":{"summary":"90 %\nused"}}]`, "Disk full / vps:9100: 90 % used", false},
		{"alertmanager fine", "alertmanager", `[]`, "", false},
		{"alertmanager web page", "alertmanager", `x`, "", true},
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.Contains(r.URL.Path, "suites") {
				http.NotFound(w, r) // as older Gatus versions do
				return
			}
			w.Write([]byte(c.answer))
		}))
		m := &Controller{secret: map[string]string{}}
		m.Monitor, m.MonitorURL = c.kind, s.URL
		got, err := m.failing()
		if strings.Join(got, "\n") != c.want || (err != nil) != c.down {
			t.Errorf("%s: got %q, %v", c.name, got, err)
		}
		s.Close()
		if _, err := m.failing(); err == nil {
			t.Errorf("%s: no error when it is gone", c.name)
		}
	}
}

func TestTranscript(t *testing.T) {
	f := filepath.Join(t.TempDir(), "t.jsonl")
	os.WriteFile(f, []byte(`{"type":"system","result":5}
not json
{"type":"assistant","message":{"content":[{"type":"text","text":"hm"},{"type":"tool_use","id":"a","input":{"command":"fixus vps restart app"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"a","content":[{"type":"text","text":"refused: app is in use"}]}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"b","input":{"command":"fixus home logs-grep app error"}}]}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"b","content":"a line about refused: things"}]}}
{"type":"user","message":{"content":"just text"}}
{"type":"result","result":"RESULT: fixed - ok","duration_ms":1500,"num_turns":3,"total_cost_usd":0.25}`), 0o600)
	report, r := transcript(f)
	if report != "RESULT: fixed - ok" || r.Seconds != 1.5 || r.Turns != 3 || r.Cost != 0.25 {
		t.Errorf("got %q %+v", report, r)
	}
}

func TestReportLines(t *testing.T) {
	report := "x\n- NEEDS: `dns` | look up a record | tells a DNS problem\n  NEEDS: only | two\nRESULT: not_fixed - first\nRESULT: needs_human - renew - the key"
	all := resultLine.FindAllStringSubmatch(report, -1)
	if last := all[len(all)-1]; last[1] != "needs_human" || last[2] != "renew - the key" {
		t.Errorf("got %q", last)
	}
	if n := needsLine.FindAllStringSubmatch(report, -1); len(n) != 1 {
		t.Errorf("got %q", n)
	}
}

func TestAddToTable(t *testing.T) {
	for _, text := range []string{"a = 1\n\n[hosts]  # x\nhome = \"local\"\n\n[limits]\nparallel = 1\n", "a = 1\n"} {
		var v struct{ Hosts map[string]string }
		if _, err := toml.Decode(addToTable(text, "hosts", `vps = "me@vps:22"`), &v); err != nil || v.Hosts["vps"] != "me@vps:22" {
			t.Errorf("%v %v", v, err)
		}
	}
}

func TestQuote(t *testing.T) {
	for _, s := range []string{"plain", `it's`, `a\.b`, `say "x"`, `it's "both" \d`, "tab\tnew\nline", "é€"} {
		var v struct{ X string }
		if _, err := toml.Decode("x = "+quote(s), &v); err != nil || v.X != s {
			t.Errorf("%q became %q (%v)", s, v.X, err)
		}
	}
}

// The examples must be valid, also with every commented setting switched on.
func TestExamples(t *testing.T) {
	for file, into := range map[string]any{"../../examples/fixus.toml": &Config{}, "../../assets/host.toml": &host.Config{}} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		on := b[:0:0]
		for l := range strings.Lines(string(b)) {
			if s := strings.TrimPrefix(l, "# "); s != l && (strings.Contains(s, " = ") || strings.HasPrefix(s, "[")) {
				l = s
			}
			on = append(on, l...)
		}
		for _, text := range []string{string(b), string(on)} {
			if md, err := toml.Decode(text, into); err != nil || len(md.Undecoded()) > 0 {
				t.Errorf("%s: %v %v", file, err, md)
			}
		}
	}
}

// Every TOML block in the docs is a valid piece of one of the config files.
func TestDocs(t *testing.T) {
	files, _ := filepath.Glob("../../docs/*.md")
	recipes, _ := filepath.Glob("../../examples/upgrades.d/*.toml")
	blocks := 0
	for _, f := range append(append(files, "../../README.md"), recipes...) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		if strings.HasSuffix(f, ".toml") {
			text = "```toml\n" + text + "```\n"
		}
		for _, block := range strings.Split(text, "```toml\n")[1:] {
			block, _, _ = strings.Cut(block, "```")
			blocks++
			ok := false
			var why []error
			for _, into := range []any{&Config{}, &host.Config{}, &host.Recipe{}} {
				md, err := toml.Decode(block, into)
				if err == nil && len(md.Undecoded()) > 0 {
					err = fmt.Errorf("unknown: %v", md.Undecoded())
				}
				ok, why = ok || err == nil, append(why, err)
			}
			if !ok {
				t.Errorf("%s: no config file accepts this:\n%s%v", f, block, why)
			}
		}
	}
	if blocks < 8 {
		t.Errorf("only %d blocks found", blocks)
	}
}

func TestHeartbeatGetsEnv(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(dir+"/beat", []byte("#!/bin/sh\necho \"$1 $WHERE\" > "+dir+"/out\n"), 0o755)
	c := &Controller{}
	c.Heartbeat, c.Env = dir+"/beat", map[string]string{"WHERE": "there"}
	c.heartbeat("true")
	if b, _ := os.ReadFile(dir + "/out"); string(b) != "true there\n" {
		t.Errorf("got %q", b)
	}
}

func TestActionsOfARun(t *testing.T) {
	work := t.TempDir()
	noteAction(work, "vps", "restart", 2)
	noteAction(work, "home", "logs-grep", 0)
	noteAction(work, "vps", "status", 255)
	got := actionsOf(work)
	if len(got) != 3 || got[0] != (used{"vps", "restart", true}) || got[1] != (used{"home", "logs-grep", false}) || got[2].Refused {
		t.Errorf("got %+v", got)
	}
}
