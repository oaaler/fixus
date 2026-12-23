package controller

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oaaler/fixus/assets"
	"github.com/oaaler/fixus/internal/conf"
	"github.com/oaaler/fixus/internal/fleet"
	"github.com/oaaler/fixus/internal/host"
	"github.com/oaaler/fixus/internal/sys"
)

const usage = `fixus: fix failing checks with an AI agent, whose only command is this one.
  fixus run                      one round: monitor, agent, fix, notify (from a timer); --dry-run, --fake
  fixus serve [5m]               a round every 5 minutes, for where there is no systemd timer
  fixus init                     set up this machine, step by step
  fixus host add <name> <user@host[:port]> [--from <address>]   set up another machine, or update fixus there
  fixus <host> <action> [args]   run an action on a host ("fixus <host> help" lists them)
  fixus monitor [--all]          what the monitoring says is failing
  fixus hosts                    the hosts in your config
  fixus needs                    what fixus was missing to solve things, most wanted first
  fixus history [n]              the last runs: when, result, checks, what happened
  fixus pause [2h], resume       do nothing for a while
  fixus doctor                   check the setup
  fixus lint <folder>            check a fleet config before it is installed
  fixus migrate [folder]         turn the old fixus.conf and host.conf into TOML
  fixus version`

// Names that can't be used for a host.
var commands = []string{"run", "serve", "init", "host", "hosts", "monitor", "needs", "history", "pause", "resume", "doctor", "lint", "migrate", "version", "help"}

// Main is the fixus command.
func Main(args []string) int {
	code, err := dispatch(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	return code
}

func dispatch(args []string) (int, error) {
	if len(args) == 0 {
		args = []string{"help"}
	}
	inside, rest := os.Getenv("FIXUS_INSIDE_RUN"), args[1:]
	if inside != "" && slices.Contains([]string{"run", "serve", "pause", "resume", "init", "host", "migrate", "lint"}, args[0]) {
		return 2, host.Refusal("not from inside a run")
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Println(usage)
		return 0, nil
	case "version", "--version":
		fmt.Println(strings.TrimSpace(assets.Version))
		return 0, nil
	case "run":
		return Run(rest)
	case "serve":
		return fail(Serve(rest))
	case "lint":
		if len(rest) != 1 {
			return 2, errors.New("usage: fixus lint <folder of a fleet config>")
		}
		return fail(fleet.Lint(rest[0]))
	case "init":
		return fail(initialize())
	case "host":
		usage := errors.New("usage: fixus host add <name> <user@host[:port]> [--from <address>]")
		if len(rest) != 3 && len(rest) != 5 || rest[0] != "add" || len(rest) == 5 && rest[3] != "--from" {
			return 2, usage
		}
		from := ""
		if len(rest) == 5 {
			from = rest[4]
		}
		return fail(addHost(rest[1], rest[2], from))
	case "migrate":
		dir := conf.Dir()
		if len(rest) > 0 {
			dir = rest[0]
		}
		return fail(Migrate(dir))
	}
	c, err := open()
	if err != nil {
		return 2, err
	}
	switch args[0] {
	case "hosts":
		for _, h := range c.hostNames() {
			fmt.Printf("%s\t%s\n", h, c.Hosts[h])
		}
	case "monitor":
		return c.showMonitor(len(rest) > 0 && rest[0] == "--all")
	case "needs":
		c.showNeeds()
	case "history":
		return c.showHistory(rest)
	case "pause":
		return fail(c.pause(rest))
	case "resume":
		if err := os.Remove(c.file("paused")); err != nil && !errors.Is(err, os.ErrNotExist) {
			return 1, err
		}
		fmt.Println("fixus is on")
	case "doctor":
		return c.doctor(), nil
	default:
		if c.Hosts[args[0]] == "" {
			return 2, fmt.Errorf("unknown host or command '%s' (hosts: %s)", args[0], strings.Join(c.hostNames(), " "))
		}
		if len(rest) == 0 {
			rest = []string{"help"}
		}
		if inside != "" && (rest[0] == "run-fixed" || rest[0] == "beat") {
			return 2, host.Refusal("not from inside a run")
		}
		code := c.on(args[0], inside, os.Stdout, os.Stderr, rest...)
		if inside != "" {
			noteAction(inside, args[0], rest[0], code)
		}
		return code, nil
	}
	return 0, nil
}

func fail(err error) (int, error) {
	if err != nil {
		return 2, err
	}
	return 0, nil
}

func (c *Controller) showMonitor(all bool) (int, error) {
	checks, err := c.checks(all)
	if err != nil {
		return 2, err
	}
	code := 0
	for _, k := range checks {
		switch {
		case all:
			fmt.Println(strings.TrimSuffix(fmt.Sprintf("%-4s  %s: %s", k.state, k.name, k.detail), ": "))
		case k.state == "FAIL":
			fmt.Println(k.line())
			code = 1
		}
	}
	return code, nil
}

func (c *Controller) showNeeds() {
	all := c.wishes()
	if all == nil {
		fmt.Println("nothing yet")
	}
	for _, w := range all {
		fmt.Printf("%dx %s (last %s)\n   add: %s\n   why: %s\n   for: %s\n", w.n, w.slug, w.last, w.what, w.why, w.checks)
	}
}

func (c *Controller) showHistory(args []string) (int, error) {
	n := 20
	if len(args) > 0 {
		var err error
		if n, err = strconv.Atoi(args[0]); err != nil || n < 1 {
			return 2, errors.New("usage: fixus history [n]")
		}
	}
	h := c.history()
	if h == nil {
		fmt.Println("no runs yet")
	}
	for _, r := range sys.Last(h, n) {
		fmt.Printf("%s  %s  %s\n    %s\n", time.Unix(r.T, 0).Format("2006-01-02 15:04"), r.Result, strings.Join(r.Checks, ", "), r.Summary)
	}
	return 0, nil
}

func (c *Controller) pause(args []string) error {
	until, text := int64(0), "paused until: fixus resume"
	if len(args) > 0 {
		d, err := conf.ParseDuration(args[0])
		if err != nil {
			return errors.New("usage: fixus pause [30m|12h|2d]")
		}
		end := time.Now().Add(d)
		until, text = end.Unix(), "paused until "+end.Format("2006-01-02 15:04")
	}
	if err := errors.Join(os.MkdirAll(c.state, 0o700), sys.Write(c.file("paused"), fmt.Sprintln(until), 0o600)); err != nil {
		return err
	}
	fmt.Println(text + "\nA run that is already busy goes on.")
	return nil
}

func (c *Controller) doctor() (code int) {
	check := func(what string, err error) {
		if err == nil {
			fmt.Println("ok    " + what)
		} else {
			code = 1
			fmt.Printf("FAIL  %s: %v\n", what, err)
		}
	}
	a := c.agent()
	_, err := exec.LookPath(a.command)
	check("agent "+a.command+" is installed", err)
	if boxed() {
		check("the agent can be boxed", c.tryBox())
	}
	if c.Agent != "claude" {
		for _, k := range a.secrets {
			if v, err := c.secretValue(k); v == "" {
				check("agent secret "+k, fmt.Errorf("it is not set %v", err))
			}
		}
	}
	info, err := os.Stat(c.Runbook)
	if err == nil && info.Size() == 0 {
		err = errors.New("it is empty")
	}
	check("runbook at "+c.Runbook, err)
	if c.Fleet.Dir != "" {
		playbooks, err := fleet.Load(c.Fleet)
		check(fmt.Sprintf("%d playbooks from %s", len(playbooks), c.Fleet.Dir), err)
	}
	if _, err := os.Stat(c.Secrets); err != nil {
		fmt.Println("--    no secrets file (optional)")
	} else {
		_, err := c.secretsFile().Load()
		check("secrets in "+c.Secrets+" can be read", err)
	}
	err = nil
	if !slices.Contains(notifiers, c.Notifier) {
		_, err = exec.LookPath(conf.Path(c.dir, c.Notifier))
	} else if key := map[string]string{"pushover": "PUSHOVER_APP_TOKEN", "ntfy": "NTFY_URL"}[c.Notifier]; key != "" && c.NotifierURL == "" {
		if v, e := c.secretValue(key); v == "" {
			err = fmt.Errorf("%s is not set %v", key, e)
		}
	}
	check("notifier "+c.Notifier, err)
	_, err = c.checks(false)
	check("monitor "+c.Monitor+" answers", err)
	for fixed, fix := range c.KnownFixes {
		if f := strings.Fields(fix); len(f) < 2 || c.Hosts[f[0]] == "" {
			check("known fix for "+fixed, errors.New("it should be <host> <action> <unit>"))
		}
	}
	for _, h := range c.hostNames() {
		var b strings.Builder
		err = nil
		if c.on(h, "", nothing{}, &b, "help") != 0 {
			err = errors.New(strings.TrimSpace(b.String()))
		}
		check(fmt.Sprintf("host %s answers (%s)", h, c.Hosts[h]), err)
	}
	return code
}

// addToTable puts a line into a table of a TOML file, and leaves the rest as it is.
func addToTable(text, table, line string) string {
	at := regexp.MustCompile(`(?m)^\[` + table + `\][^\n]*\n`).FindStringIndex(text)
	if at == nil {
		return strings.TrimRight(text, "\n") + "\n\n[" + table + "]\n" + line + "\n"
	}
	return text[:at[1]] + line + "\n" + text[at[1]:]
}

func writeThrough(path, text string, mode os.FileMode) error { // also when it is a link to a file in your own repo
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}
	return sys.Write(path, text, mode)
}
