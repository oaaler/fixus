package controller

// Joining your tailnet from inside the container. tailscaled has no network device there (gVisor has none), so it
// runs in userspace and offers a SOCKS5 proxy on loopback, which the agent can't reach: it is in a network of its
// own. Its state, with the node key, is in the state folder, which the agent can't read either.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// StartTailnet starts tailscaled and joins the tailnet when fixus.toml says [tailnet] up = true. It returns what
// stops tailscaled again. The auth key (TS_AUTHKEY, in your secrets) is needed the first time only.
func StartTailnet(ctx context.Context) (stop func(), err error) {
	c, err := open()
	if err != nil || !c.Tailnet.Up {
		return func() {}, err
	}
	state := filepath.Join(c.state, "tailscale")
	socket := filepath.Join(c.runtime, "tailscaled.sock")
	if err := os.MkdirAll(state, 0o700); err != nil {
		return nil, err
	}
	d := exec.CommandContext(ctx, "tailscaled", "--tun=userspace-networking", "--socks5-server="+c.Tailnet.Socks5,
		"--statedir="+state, "--socket="+socket, "--no-logs-no-support")
	d.Stdout, d.Stderr = os.Stdout, os.Stderr
	d.Cancel = func() error { return d.Process.Signal(os.Interrupt) }
	if err := d.Start(); err != nil {
		return nil, fmt.Errorf("can't start tailscaled: %w", err)
	}
	stop = func() { d.Cancel(); d.Wait() }
	name := c.Tailnet.Hostname
	if name == "" {
		name, _, _ = strings.Cut(c.Standby.Name, ".")
	}
	args := []string{"--socket=" + socket, "up", "--hostname=" + name, "--advertise-tags=" + c.Tailnet.Tag,
		"--accept-dns=false", "--accept-routes=false", "--ssh=false", "--timeout=60s"}
	if key := os.Getenv("TS_AUTHKEY"); key != "" {
		args = append(args, "--auth-key="+key)
	} else if v, err := c.secretValue("TS_AUTHKEY"); err == nil && v != "" {
		args = append(args, "--auth-key="+v)
	}
	up := exec.CommandContext(ctx, "tailscale", args...)
	up.Stdout, up.Stderr = os.Stdout, os.Stderr
	// An already joined node needs no key, and a node that can't join yet still lets the rounds go on.
	if err := up.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "tailnet:", errors.Join(err, errors.New("(rounds go on without it)")))
	}
	return stop, nil
}
