package host

// A shell for the agent, for hosts that switch it on with actions = ["shell"]. It gives up what the named actions
// protect: the agent reads logs that strangers write, so whoever fools it can do whatever this account can. It is
// for a host where that is an accepted risk. Every command is written to the journal, which the account can't
// rewrite, and to the audit log, which it can.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

const (
	shellName = "sh"
	shellMax  = 4000
	shellTime = 2 * time.Minute
)

func shell(h *Host, args []string) error {
	if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
		return refuse("usage: sh '<command>', as one argument")
	}
	fmt.Fprintf(os.Stderr, "fixctl shell: %q\n", args[0])
	ctx, stop := context.WithTimeout(context.Background(), shellTime)
	defer stop()
	c := exec.CommandContext(ctx, "sh", "-c", args[0])
	c.Dir, c.Stdout, c.Stderr = "/tmp", h.out, h.err
	c.WaitDelay = 5 * time.Second
	return c.Run()
}

// oneLine keeps a command from breaking the audit log, which has a line per change and tabs between its parts.
func oneLine(s string) string { return strings.NewReplacer("\n", `\n`, "\t", " ", "\r", "").Replace(s) }
