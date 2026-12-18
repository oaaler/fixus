// fixus lets an AI agent fix failing checks, without giving it a shell.
package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/oaaler/fixus/internal/controller"
	"github.com/oaaler/fixus/internal/host"
	"github.com/oaaler/fixus/internal/secrets"
	"github.com/oaaler/fixus/internal/sys"
	"github.com/oaaler/fixus/internal/wire"
)

func main() { os.Exit(run(filepath.Base(os.Args[0]), os.Args[1:])) }

func run(name string, args []string) int {
	// In the box only process 1 starts something; every other fixus is the agent's, and asks the real one.
	if socket := os.Getenv("FIXUS_SOCKET"); socket != "" {
		if os.Getpid() == 1 && len(args) > 1 && args[0] == "__agent" {
			return controller.Boxed(args[1:])
		}
		return wire.Call(socket, args, os.Stdout, os.Stderr)
	}
	switch name {
	case "fixctl", "fixus-host": // the forced command of the SSH key; fixus-host is the old name, kept so keys installed before the rename work
		if len(args) == 0 || !strings.HasPrefix(args[0], "__") && args[0] != "install-host" {
			return host.Main(args)
		}
	case "fixus-edit": // the editor that sops starts
		if len(args) != 1 {
			return 2
		}
		return report(secrets.Edit(args[0]))
	}
	if len(args) > 0 {
		// The agent may run every "fixus ..." command, so it must not reach these. Scripts have FIXUS_DIR; it doesn't.
		if (strings.HasPrefix(args[0], "__") || args[0] == "install-host") && os.Getenv("FIXUS_INSIDE_RUN") != "" && os.Getenv("FIXUS_DIR") == "" {
			return report(host.Refusal("not from inside a run"))
		}
		switch args[0] {
		case "install-host":
			return report(host.Install())
		case "__upgrade":
			return host.Upgrade(args[1:])
		case "__host": // asked by a script, see assets/lib.sh
			return host.Helper(args[1:])
		case "__answer": // one command from a container, on a socket that systemd accepted
			// With --root the rules must be root's, as for a command over SSH.
			strict := len(args) > 1 && args[1] == "--root"
			c, err := net.FileConn(os.Stdin)
			if err != nil {
				return report(err)
			}
			var allowed func() error // who is on the other end, asked of the kernel or of the tailnet
			if tcp, ok := c.(*net.TCPConn); ok {
				allowed = func() error { return host.CheckTailnet(strict, tcp.RemoteAddr().String()) }
			} else {
				peer, err := wire.PeerOf(c)
				if err != nil {
					return report(err)
				}
				allowed = func() error { return host.CheckCaller(strict, peer.PID, peer.UID) }
			}
			return report(wire.Answer(c, func(args []string, out, errOut io.Writer) int {
				if err := allowed(); err != nil {
					fmt.Fprintln(errOut, err)
					return 2
				}
				return host.Answer(args, strict, out, errOut)
			}))
		case "__get":
			if len(args) != 2 {
				return 2
			}
			b, err := sys.Get(args[1], nil, 10*time.Second)
			os.Stdout.Write(b)
			return report(err)
		case "__secrets", "__with-secrets":
			if len(args) < 2 {
				return 2
			}
			return withSecrets(args[0], args[1], args[2:])
		}
	}
	return controller.Main(args)
}

func withSecrets(how, file string, command []string) int {
	all, err := secrets.File{Path: file, Plain: os.Getenv("ALLOW_PLAIN_SECRETS") == "yes"}.Load()
	if err != nil {
		return report(err)
	}
	if how == "__secrets" {
		for k, v := range all {
			if os.Getenv(k) == "" {
				fmt.Printf("%s=%s\x00", k, v)
			}
		}
		return 0
	}
	if len(command) == 0 {
		return 2
	}
	c := exec.Command(command[0], command[1:]...)
	c.Env = os.Environ()
	for k, v := range all {
		c.Env = append(c.Env, k+"="+v)
	}
	c.Stdout, c.Stderr = os.Stdout, os.Stderr
	err = c.Run()
	if err != nil && c.ProcessState == nil {
		return report(err)
	}
	return sys.ExitCode(err)
}

func report(err error) int {
	if err == nil {
		return 0
	}
	fmt.Fprintln(os.Stderr, err)
	return 2
}
