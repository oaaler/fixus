package controller

// "fixus serve" is the timer for where there is no systemd, such as a container.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/oaaler/fixus/internal/conf"
)

// Serve starts a round every few minutes. A round that starts the agent goes on next to the following ones.
func Serve(args []string) error {
	every := 5 * time.Minute
	if len(args) > 0 {
		var err error
		if every, err = conf.ParseDuration(args[0]); err != nil || every < time.Second || len(args) > 1 {
			return errors.New("usage: fixus serve [5m]")
		}
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	stopTailnet, err := StartTailnet(ctx)
	if err != nil {
		return err
	}
	defer stopTailnet()
	fmt.Printf("a round every %s\n", every)
	var rounds sync.WaitGroup
	for tick := time.NewTicker(every); ; {
		rounds.Go(func() {
			cmd := exec.CommandContext(ctx, self, "run")
			cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
			cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
			cmd.WaitDelay = 10 * time.Second
			if err := cmd.Run(); err != nil && ctx.Err() == nil {
				fmt.Fprintln(os.Stderr, "round:", err)
			}
		})
		select {
		case <-ctx.Done():
			rounds.Wait()
			return nil
		case <-tick.C:
		}
	}
}
