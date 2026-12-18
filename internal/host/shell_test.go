package host

import (
	"strings"
	"testing"
)

func run1(outside bool, args ...string) string {
	var b strings.Builder
	if outside {
		Answer(args, false, &b, &b)
	} else {
		Run(args, &b, &b)
	}
	return b.String()
}

// The shell is there only when host.toml switches it on, and then goes through the same rules as other changes.
func TestShellIsOptIn(t *testing.T) {
	setup(t, `mode = "act"`)
	if got := run1(true, "sh", "echo leaked; true"); strings.Contains(got, "leaked\n") || !strings.Contains(got, "refused") {
		t.Errorf("a shell without the switch: %q", got)
	}
	setup(t, "mode = \"act\"\nactions = [\"shell\"]")
	if got := run1(true, "sh", "echo one && echo 'two three'"); !strings.Contains(got, "one\ntwo three") {
		t.Errorf("the shell didn't run: %q", got)
	}
	if got := run1(true, "logs", "a b"); !strings.Contains(got, "bad argument") {
		t.Errorf("other actions take free text now: %q", got)
	}
	if got := run1(true, "audit"); !strings.Contains(got, "sh echo one") {
		t.Errorf("not in the audit: %q", got)
	}
	setup(t, "mode = \"watch\"\nactions = [\"shell\"]")
	if got := run1(true, "sh", "echo ran"); !strings.Contains(got, "watch mode") {
		t.Errorf("watch mode ran it: %q", got)
	}
}
