// Package controller asks the monitoring what fails, lets an agent look at it, and tells you what happened.
package controller

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/oaaler/fixus/internal/conf"
	"github.com/oaaler/fixus/internal/fleet"
	"github.com/oaaler/fixus/internal/host"
	"github.com/oaaler/fixus/internal/secrets"
	"github.com/oaaler/fixus/internal/sys"
	"github.com/oaaler/fixus/internal/wire"
)

type Config struct {
	Watch        bool // change nothing, on any host
	Monitor      string
	MonitorURL   string `toml:"monitor_url"`
	Notifier     string
	NotifierURL  string      `toml:"notifier_url"`
	Agent        string      // claude, or a program of your own
	AgentSecrets []string    `toml:"agent_secrets"`
	Heartbeat    string      // a command, run with "true" or "false <reason>"
	WebDomains   []string    `toml:"web_domains"`
	SkipChecks   conf.Regexp `toml:"skip_checks"`
	SlowChecks   conf.Regexp `toml:"slow_checks"`
	Secrets      string
	PlainSecrets bool `toml:"plain_secrets"`
	Runbook      string
	Notes        string
	SSHKey       string `toml:"ssh_key"`
	KnownHosts   string `toml:"known_hosts"`
	Hosts        map[string]string
	KnownFixes   map[string]string `toml:"known_fixes"`
	Env          map[string]string // for your own programs
	Fleet        fleet.Config      // playbooks for the agent, of the roles of the hosts it looks after
	Claude       struct {
		Model    string
		MaxTurns int `toml:"max_turns"`
	}
	Limits struct {
		RunsPerHour    int `toml:"runs_per_hour"`
		Parallel       int
		RetryAfter     conf.Duration `toml:"retry_after"`
		SlowRetryAfter conf.Duration `toml:"slow_retry_after"`
		WaitRetryAfter conf.Duration `toml:"waiting_retry_after"`
		TimeLimit      conf.Duration `toml:"time_limit"`
	}
	Metrics struct{ File, OTLP string }
	// This program as a node of your tailnet, from inside a container: see docs/tailnet.md.
	Tailnet struct {
		Up       bool   // start tailscaled here and join
		Hostname string // its name on the tailnet; default: this host's name
		Tag      string // the tag the node is joined with, from your ACL; default tag:fixus
		Socks5   string // where it offers its proxy; default 127.0.0.1:1055
	}
	Standby struct {
		Name   string
		BeatTo []string `toml:"beat_to"`
		For    string
		After  conf.Duration
	}
}

type Controller struct {
	Config
	dir, state, runtime string
	secret              map[string]string
}

const configFile = "fixus.toml"

func open() (*Controller, error) {
	c := &Controller{dir: conf.Dir(), state: conf.State(), runtime: conf.Runtime()}
	file := filepath.Join(c.dir, configFile)
	if _, err := os.Stat(file); err != nil {
		if _, err := os.Stat(filepath.Join(c.dir, "fixus.conf")); err == nil {
			return nil, fmt.Errorf("%s still has the old fixus.conf: run fixus migrate", c.dir)
		}
		return nil, fmt.Errorf("no config at %s (run fixus init)", file)
	}
	c.Monitor, c.Notifier = "gatus", "stdout"
	c.Secrets, c.Runbook, c.Notes, c.KnownHosts = "secrets.env", "runbook.md", "notes.md", "~/.ssh/known_hosts"
	c.SlowChecks = conf.MustRegexp("^Updates / ")
	c.Agent, c.Claude.Model, c.Claude.MaxTurns, c.Limits.TimeLimit.Duration = "claude", "sonnet", 80, 75*time.Minute
	c.Limits.RunsPerHour, c.Limits.Parallel = 6, 2
	c.Limits.RetryAfter.Duration, c.Limits.SlowRetryAfter.Duration, c.Limits.WaitRetryAfter.Duration = time.Hour, 24*time.Hour, 7*24*time.Hour
	c.Metrics.File = filepath.Join(c.state, "metrics.prom")
	name, _ := os.Hostname()
	c.Standby.Name, _, _ = strings.Cut(name, ".")
	c.Standby.After.Duration = 20 * time.Minute
	c.Tailnet.Tag, c.Tailnet.Socks5 = "tag:fixus", "127.0.0.1:1055"
	if err := conf.Load(file, &c.Config); err != nil {
		return nil, err
	}
	if c.Tailnet.Up {
		sys.Socks5 = c.Tailnet.Socks5
	}
	if c.Fleet.Dir != "" {
		c.Fleet.Dir = conf.Path(c.dir, c.Fleet.Dir)
	}
	for _, p := range []*string{&c.Secrets, &c.Runbook, &c.Notes, &c.KnownHosts, &c.SSHKey, &c.Heartbeat, &c.Metrics.File} {
		*p = conf.Path(c.dir, *p)
	}
	if len(c.Hosts) == 0 {
		return nil, fmt.Errorf("%s: no [hosts]", file)
	}
	for name := range c.Hosts {
		if !hostName.MatchString(name) {
			return nil, fmt.Errorf("%s: a host name has only a-z, 0-9 and -: %q", file, name)
		}
	}
	return c, nil
}

var hostName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func (c *Controller) file(name string) string { return filepath.Join(c.state, name) }
func (c *Controller) secretsFile() secrets.File {
	return secrets.File{Path: c.Secrets, Plain: c.PlainSecrets}
}
func (c *Controller) hostNames() (names []string) {
	for h := range c.Hosts {
		names = append(names, h)
	}
	slices.Sort(names)
	return names
}

// secrets are read once, when they are first needed.
func (c *Controller) secretValue(key string) (string, error) {
	if c.secret == nil {
		all, err := c.secretsFile().Load()
		if err != nil {
			return "", err
		}
		c.secret = all
	}
	return secrets.Get(c.secret, key), nil
}

// scriptEnv is what your own monitor and notifier get: everything, with the secrets.
func (c *Controller) scriptEnv() []string {
	env := os.Environ()
	c.secretValue("") // an unreadable file is reported by doctor
	for _, m := range []map[string]string{c.secret, c.Env} {
		for k, v := range m {
			if os.Getenv(k) == "" {
				env = append(env, k+"="+v)
			}
		}
	}
	return env
}

func paused(state string) bool {
	l := sys.Lines(filepath.Join(state, "paused"))
	if len(l) == 0 {
		return false
	}
	until := number(l[0])
	if until == 0 || until > time.Now().Unix() {
		return true
	}
	os.Remove(filepath.Join(state, "paused"))
	return false
}

// problemIDs has 8 hex digits for each check of a run, joined by dots. It tells a host what a change is about.
func problemIDs(run string) (string, error) {
	var ids []string
	for _, c := range sys.Lines(filepath.Join(run, "checks")) {
		ids = append(ids, fmt.Sprintf("%x", sha256.Sum256([]byte(c+"\n")))[:8])
	}
	if ids == nil {
		return "", host.Refusal("this run has ended")
	}
	return "@" + strings.Join(ids, "."), nil
}

// ---- running an action on a host ----

func keyName(h string) string {
	return "FIXUS_SSH_KEY_" + strings.ToUpper(strings.ReplaceAll(h, "-", "_")) + "_B64"
}
func (c *Controller) keyFile(h string) string { return filepath.Join(c.runtime, "ssh-"+h+".key") }

// sshKey returns a file. A key from the secrets is written to memory only.
func (c *Controller) sshKey(h string) (string, error) {
	if c.SSHKey != "" {
		_, err := os.Stat(c.SSHKey)
		return c.SSHKey, err
	}
	file := c.keyFile(h)
	if _, err := os.Stat(file); err == nil {
		return file, nil
	}
	key, err := c.secretValue(keyName(h))
	if err == nil && key == "" {
		key, err = c.secretValue("FIXUS_SSH_KEY_B64") // one key for every host
	}
	if err == nil && key == "" {
		err = fmt.Errorf("no SSH key for %s in %s (fixus host add makes one)", h, c.Secrets)
	}
	if err != nil {
		return "", err
	}
	text, err := base64.StdEncoding.DecodeString(key)
	if err != nil {
		return "", fmt.Errorf("%s is not valid base64", keyName(h))
	}
	return file, errors.Join(os.MkdirAll(c.runtime, 0o700), sys.Write(file, string(text), 0o600))
}

// onlyReads asks the host: its help marks what changes something with a *. What isn't listed doesn't count as reading.
func (c *Controller) onlyReads(h, action string) bool {
	var b strings.Builder
	if action == "help" || action == "controllers" {
		return true
	}
	c.on(h, "", &b, nothing{}, "help")
	for _, l := range sys.Split(b.String()) {
		if f := strings.Fields(l); strings.HasPrefix(l, "  ") && f[0] == action {
			return true
		}
	}
	return false
}

// on runs an action on a host and returns its exit code. inside is the folder of a run, when the agent asks.
func (c *Controller) on(h, inside string, out, errOut io.Writer, args ...string) int {
	if c.Watch && !c.onlyReads(h, args[0]) {
		fmt.Fprintln(errOut, host.Refusal("this fixus only watches, so nothing was done. Report needs_human with the command you would have run."))
		return 2
	}
	if inside != "" {
		ids, err := problemIDs(inside)
		if err != nil {
			fmt.Fprintln(errOut, err)
			return 2
		}
		args = append([]string{ids}, args...)
	}
	dest := c.Hosts[h]
	if socket, ok := strings.CutPrefix(dest, "unix:"); ok {
		return wire.Call(socket, args, out, errOut)
	}
	if dest == "local" {
		return host.Run(args, out, errOut)
	}
	if addr, ok := strings.CutPrefix(dest, "tailnet:"); ok { // tailnet:<name or address>:<port>
		return wire.CallVia(func() (net.Conn, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return sys.DialTailnet(ctx, addr)
		}, args, out, errOut)
	}
	port := "22"
	if i := strings.LastIndexByte(dest, ':'); i > 0 {
		dest, port = dest[:i], dest[i+1:]
	}
	key, err := c.sshKey(h)
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	// -F /dev/null: your own SSH config and keys are never used
	ssh := exec.Command("ssh", append([]string{"-F", "/dev/null", "-i", key, "-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "ConnectTimeout=10",
		"-o", "StrictHostKeyChecking=yes", "-o", "UserKnownHostsFile=" + c.KnownHosts, "-p", port, "--", dest}, args...)...)
	ssh.Stdout, ssh.Stderr = out, errOut
	err = ssh.Run()
	if err != nil && sys.ExitCode(err) == 1 && ssh.ProcessState == nil {
		fmt.Fprintln(errOut, err)
	}
	return sys.ExitCode(err)
}
