package conf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRuntime(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", "/run/x")
	t.Setenv("FIXUS_CONFIG_DIR", "")
	if got := Runtime(); got != "/run/x/fixus" {
		t.Errorf("got %s", got)
	}
	t.Setenv("FIXUS_CONFIG_DIR", "/a")
	a := Runtime()
	t.Setenv("FIXUS_CONFIG_DIR", "/b")
	if b := Runtime(); a == b || a == "/run/x/fixus" || !strings.HasPrefix(b, "/run/x/fixus-") {
		t.Errorf("shared: %s %s", a, b)
	}
}

func TestDuration(t *testing.T) {
	for s, want := range map[string]time.Duration{"30m": 30 * time.Minute, "12h": 12 * time.Hour, "2d": 48 * time.Hour, "90s": 90 * time.Second} {
		if got, err := ParseDuration(s); err != nil || got != want {
			t.Errorf("%s: %v %v", s, got, err)
		}
	}
	for _, s := range []string{"", "soon", "-1h", "5"} {
		if got, err := ParseDuration(s); err == nil {
			t.Errorf("%q was accepted as %v", s, got)
		}
	}
}

func TestLoadNamesTheTypo(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x.toml")
	os.WriteFile(f, []byte("[limits]\nparalel = 2\n"), 0o600)
	var v struct{ Limits struct{ Parallel int } }
	if err := Load(f, &v); err == nil || !strings.Contains(err.Error(), "limits.paralel") {
		t.Errorf("got %v", err)
	}
}
