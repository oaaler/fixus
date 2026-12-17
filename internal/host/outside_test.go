package host

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What comes in over SSH or a socket is the agent, whatever it says.
func TestOutsideIsNeverAPerson(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root always reads /etc/fixus")
	}
	dir := t.TempDir()
	t.Setenv("FIXUS_CONFIG_DIR", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	config := func(s string) {
		if err := os.WriteFile(filepath.Join(dir, "host.toml"), []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	try := func(outside bool, want, command string) {
		t.Helper()
		var b bytes.Buffer
		if outside {
			Answer(strings.Fields(command), false, &b, &b)
		} else {
			Run(strings.Fields(command), &b, &b)
		}
		if !strings.Contains(b.String(), want) {
			t.Errorf("%q (outside: %v): got %q, not %q", command, outside, b.String(), want)
		}
	}
	config(`mode = "watch"`)
	try(true, "watch mode", "restart no-such")
	try(false, "is not a unit", "restart no-such")
	config("mode = \"act\"\n[limits]\nchanges_per_hour = 0")
	try(true, "changes in the last hour", "restart no-such")
	try(false, "is not a unit", "restart no-such")
	config(`mode = "ask"`)
	try(true, "fixus-host approve 1", "restart no-such")
	try(true, "only a person who is logged in", "approve 1")
	try(true, "only a person who is logged in", "@aaaaaaaa approve 1")
	try(true, "restart no-such", "pending")
	try(false, "approved: restart no-such", "approve 1")
}
