package host

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T, config string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root always reads /etc/fixus")
	}
	dir := t.TempDir()
	t.Setenv("FIXUS_CONFIG_DIR", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	if err := os.WriteFile(filepath.Join(dir, "host.toml"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
}

func ask(outside bool, command string) string {
	var b bytes.Buffer
	if outside {
		Answer(strings.Fields(command), false, &b, &b)
	} else {
		Run(strings.Fields(command), &b, &b)
	}
	return b.String()
}

// Someone else on the socket is refused, and the host reads only until a person rearms it.
func TestUnknownCallerLocksTheHost(t *testing.T) {
	setup(t, "mode = \"act\"\nuser_units = [\"app\"]\n[socket]\nunit = \"fixus.service\"")
	me := os.Getpid()
	if err := CheckCaller(false, me, os.Geteuid()); err == nil || !strings.Contains(err.Error(), "not in fixus.service") {
		t.Fatalf("a process outside the unit got in: %v", err)
	}
	if got := ask(true, "restart app"); !strings.Contains(got, "read-only") {
		t.Errorf("a change after an unknown caller: %q", got)
	}
	if got := ask(true, "rearm"); !strings.Contains(got, "only a person") {
		t.Errorf("the agent could rearm: %q", got)
	}
	if got := ask(true, "audit"); !strings.Contains(got, "caller") {
		t.Errorf("the caller isn't in the audit: %q", got)
	}
	if got := ask(false, "rearm"); !strings.Contains(got, "was locked") {
		t.Errorf("a person couldn't rearm: %q", got)
	}
	if got := ask(true, "restart app"); strings.Contains(got, "read-only") {
		t.Errorf("still locked: %q", got)
	}
}

func TestWrongAccountIsRefused(t *testing.T) {
	setup(t, `mode = "act"`)
	if err := CheckCaller(false, os.Getpid(), os.Geteuid()+1); err == nil || !strings.Contains(err.Error(), "wrong account") {
		t.Fatalf("another account got in: %v", err)
	}
	if err := CheckCaller(false, os.Getpid(), os.Geteuid()); err != nil {
		t.Fatalf("this account was refused with nothing configured: %v", err)
	}
}

func TestLogsOnlyOfWhatFixusMayTouch(t *testing.T) {
	setup(t, "mode = \"act\"\nquadlets = false\nuser_units = [\"app\"]\nlog_units = [\"extra\"]")
	if got := ask(true, "logs other"); !strings.Contains(got, "refused") {
		t.Errorf("read the log of a unit that isn't listed: %q", got)
	}
	if got := ask(true, "logs-grep other x"); !strings.Contains(got, "refused") {
		t.Errorf("searched the log of a unit that isn't listed: %q", got)
	}
	if got := ask(true, "logs extra"); strings.Contains(got, "may read") {
		t.Errorf("log_units wasn't honoured: %q", got)
	}
	if got := ask(false, "logs other"); strings.Contains(got, "may read") {
		t.Errorf("a person was held back: %q", got)
	}
}

func TestTooManyCallsAMinute(t *testing.T) {
	setup(t, "mode = \"act\"\n[limits]\ncalls_per_minute = 3")
	var last string
	for range 5 {
		last = ask(true, "free")
	}
	if !strings.Contains(last, "calls in a minute") {
		t.Errorf("no limit: %q", last)
	}
	if got := ask(false, "free"); strings.Contains(got, "calls in a minute") {
		t.Errorf("a person was limited: %q", got)
	}
}
