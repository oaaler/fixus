package controller

// A round takes seconds. What needs Claude goes to a worker ("run --worker <folder>"), so a long upgrade
// doesn't keep new failures waiting. A worker's folder has the check names (checks), the lines for Claude
// (todo), everything that fails (failing) and a lock that is held while it works.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/oaaler/fixus/assets"
	"github.com/oaaler/fixus/internal/conf"
	"github.com/oaaler/fixus/internal/sys"
)

func complain(what string, err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, what+":", err)
	}
}

func (c *Controller) runs() string { return filepath.Join(c.runtime, "runs") }

// busy lists the folders of workers that are working, or about to start.
func (c *Controller) busy() (out []string) {
	dirs, _ := filepath.Glob(filepath.Join(c.runs(), "*"))
	for _, d := range dirs {
		if sys.Locked(filepath.Join(d, "lock")) {
			out = append(out, d)
		} else if info, err := os.Stat(d); err == nil && time.Since(info.ModTime()) < 5*time.Minute {
			if _, err := os.Stat(filepath.Join(d, "lock")); err != nil {
				out = append(out, d)
			}
		}
	}
	return out
}

// shared is for files that rounds and workers both change.
func (c *Controller) shared(do func() error) error {
	lock, err := sys.Lock(filepath.Join(c.runtime, "state.lock"), time.Minute)
	if err != nil {
		return err
	}
	defer lock.Close()
	return do()
}
func (c *Controller) metrics() { complain("metrics", c.shared(c.writeMetrics)) }

func (c *Controller) heartbeat(args ...string) {
	if c.Heartbeat != "" {
		cmd := exec.Command(c.Heartbeat, args...)
		cmd.Env, cmd.Stderr = os.Environ(), os.Stderr
		for k, v := range c.Env {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
		complain("heartbeat", cmd.Run())
	}
}
func (c *Controller) tell(title, message string) { complain("notification", c.notify(title, message)) }

// fixed tells a host that a restart helped, so a later failure may restart again.
func (c *Controller) fixed(work, h string) {
	if c.Hosts[h] != "" {
		c.on(h, work, nothing{}, nothing{}, "run-fixed")
	}
}

// Run is "fixus run".
func Run(args []string) (int, error) {
	dry, fake, work := false, "", ""
	for i := 0; i < len(args); i++ {
		value := func() string {
			if i++; i < len(args) {
				return args[i]
			}
			return ""
		}
		switch args[i] {
		case "--dry-run":
			dry = true
		case "--fake":
			if fake = value(); fake == "" {
				return 2, errors.New(`usage: fixus run --fake "name: error"`)
			}
		case "--worker":
			if work = value(); len(sys.Lines(filepath.Join(work, "checks"))) == 0 {
				return 2, errors.New("no work in " + work)
			}
		default:
			return 2, errors.New(`usage: fixus run [--dry-run] [--fake "name: error"]`)
		}
	}
	c, err := open()
	if err != nil {
		return 2, err
	}
	for _, d := range []string{c.file("runs"), filepath.Join(c.runtime, "work"), filepath.Join(c.runtime, "bin"), c.runs()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return 1, err
		}
	}
	if work != "" {
		return c.worker(work)
	}
	r := round{Controller: c, dry: dry, fake: fake, now: time.Now()}
	if dry {
		work, err := r.run()
		if err != nil {
			return 1, err
		}
		if work == "" {
			fmt.Println("nothing to ask Claude")
			return 0, nil
		}
		fmt.Println(c.prompt(work))
		return 0, os.RemoveAll(work)
	}
	lock, err := sys.Lock(filepath.Join(c.runtime, "lock"), 0)
	if err != nil {
		fmt.Println("already running")
		return 0, nil
	}
	defer lock.Close()
	if !c.onDuty() {
		fmt.Println(c.Standby.For + " is on duty")
		return 0, nil
	}
	work, err = r.run()
	c.metrics()
	if err != nil || work == "" {
		return sys.ExitCode(err), err
	}
	// The timer can't fire while this service is busy, so from systemd the worker gets its own unit.
	if os.Getenv("SYSTEMD_EXEC_PID") == fmt.Sprint(os.Getpid()) {
		self, err := os.Executable()
		if err == nil {
			a := []string{"--user", "--quiet", "--collect", "--unit=fixus-run-" + filepath.Base(work)}
			for _, v := range []string{"PATH", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "FIXUS_CONFIG_DIR"} {
				if os.Getenv(v) != "" {
					a = append(a, "--setenv="+v+"="+os.Getenv(v))
				}
			}
			err = exec.Command("systemd-run", append(a, self, "run", "--worker", work)...).Run()
		}
		if err == nil {
			return 0, nil
		}
		complain("systemd-run failed, working here", err)
	}
	lock.Close()
	return c.worker(work)
}

// onDuty is true unless this is a standby and the main controller was heard from recently.
func (c *Controller) onDuty() bool {
	if c.Standby.For == "" {
		return true
	}
	for _, h := range c.hostNames() {
		var b bytes.Buffer
		c.on(h, "", &b, nothing{}, "controllers")
		for _, l := range sys.Split(b.String()) {
			if f := strings.Fields(l); len(f) == 2 && f[0] == c.Standby.For && time.Duration(number(f[1]))*time.Second < c.Standby.After.Duration {
				return false
			}
		}
	}
	return true
}

type round struct {
	*Controller
	dry  bool
	fake string
	now  time.Time
}

// run returns the folder for a worker, or nothing when there is nothing to do.
func (r *round) run() (string, error) {
	real := !r.dry && r.fake == ""
	failing := []string{r.fake}
	if r.fake == "" {
		var err error
		failing, err = r.failing()
		if !r.dry {
			l := fmt.Sprintf("%d\t%.0f\t%d\n", r.now.Unix(), b2f(err == nil), len(failing))
			complain("state", sys.Write(r.file("round"), l, 0o600))
		}
		if err != nil { // nothing to act on; let the monitor's own watcher alert
			fmt.Fprintln(os.Stderr, err)
			return "", nil
		}
	}
	if real {
		for _, h := range r.Standby.BeatTo {
			if r.Hosts[h] == "" || r.on(h, "", nothing{}, os.Stderr, "beat", r.Standby.Name) != 0 {
				fmt.Fprintf(os.Stderr, "couldn't tell %s that this controller is alive\n", h)
			}
		}
		if paused(r.state) {
			fmt.Println("paused")
			r.heartbeat("true")
			return "", nil
		}
	}

	var lines, current []string
	for _, l := range failing {
		if !r.SkipChecks.Match(l) {
			lines, current = append(lines, l), append(current, checkOf(l))
		}
	}
	if real {
		r.settleKnown(current) // before new ones are tried
		dirs, _ := filepath.Glob(filepath.Join(r.runs(), "*"))
		for _, d := range dirs {
			if !slices.Contains(r.busy(), d) { // its worker died
				os.RemoveAll(d)
			}
		}
	}
	// Which of those are worth a run? Failing twice in a row, not busy, and not tried recently.
	busy, before, waiting := r.busy(), sys.Lines(r.file("prev")), sys.Lines(r.file("needs-you"))
	var working []string
	for _, d := range busy {
		working = append(working, sys.Lines(filepath.Join(d, "checks"))...)
	}
	tried := map[string]int64{}
	for _, l := range sys.Lines(r.file("attempts")) {
		if t, name, ok := strings.Cut(l, "\t"); ok {
			tried[name] = number(t)
		}
	}
	var todo []string
	for i, line := range lines {
		name := current[i]
		if r.fake == "" {
			wait := r.Limits.RetryAfter
			if r.SlowChecks.Match(name) || slices.Contains(waiting, name) {
				wait = r.Limits.SlowRetryAfter
			}
			if !slices.Contains(before, name) || slices.Contains(working, name) || r.now.Sub(time.Unix(tried[name], 0)) < wait.Duration {
				continue
			}
		}
		if fix := r.KnownFixes[name]; fix != "" && real {
			if r.knownFix(name, fix) {
				continue // the next round shows whether it helped
			}
			line += " (already tried, didn't help: fixus " + fix + ")"
		}
		todo = append(todo, line)
	}
	if real {
		complain("state", r.shared(func() error {
			// Green again: forget its "needs you", so a new failure is tried right away.
			still := slices.DeleteFunc(sys.Lines(r.file("needs-you")), func(n string) bool { return !slices.Contains(current, n) })
			return errors.Join(sys.Write(r.file("prev"), sys.Join(current), 0o600), sys.Write(r.file("needs-you"), sys.Join(still), 0o600))
		}))
	}
	if len(todo) == 0 {
		if !r.dry {
			r.heartbeat("true")
		}
		return "", nil
	}

	var names []string
	for _, l := range todo {
		names = append(names, checkOf(l))
	}
	if real {
		if len(busy) >= r.Limits.Parallel {
			fmt.Printf("%d runs busy, next round\n", len(busy))
			r.heartbeat("true")
			return "", nil
		}
		n := len(busy)
		for _, h := range r.history() {
			if h.T >= r.now.Unix()-3600 && !h.Known {
				n++
			}
		}
		if n >= r.Limits.RunsPerHour {
			if _, err := os.Stat(r.file("limited")); err != nil {
				r.tell("fixus: waiting", fmt.Sprintf("%d runs in the last hour (runs_per_hour). Not looked at yet: %s", n, strings.Join(names, ", ")))
				complain("state", sys.Write(r.file("limited"), "", 0o600))
			}
			r.heartbeat("true")
			return "", nil
		}
		os.Remove(r.file("limited"))
		attempts := sys.Lines(r.file("attempts"))
		for _, n := range names {
			attempts = append(attempts, fmt.Sprintf("%d\t%s", r.now.Unix(), n))
		}
		if err := sys.Write(r.file("attempts"), sys.Join(sys.Last(attempts, 500)), 0o600); err != nil {
			return "", err // without this it would ask Claude again every round
		}
	}
	work, err := os.MkdirTemp(r.runs(), r.now.Format("20060102-150405-"))
	if err != nil {
		return "", err
	}
	if r.fake != "" {
		err = sys.Write(filepath.Join(work, "fake"), "", 0o600)
	}
	return work, errors.Join(err, sys.Write(filepath.Join(work, "todo"), sys.Join(todo), 0o600),
		sys.Write(filepath.Join(work, "failing"), sys.Join(failing), 0o600), sys.Write(filepath.Join(work, "checks"), sys.Join(names), 0o600))
}

func checkOf(line string) string { name, _, _ := strings.Cut(line, ": "); return name }

// ---- known fixes: "known" has <state> <check> <command>; "wait" until the next round shows if it helped ----

func (r *round) asRun(name string, do func(work string)) {
	d := filepath.Join(r.runs(), "known")
	if errors.Join(os.MkdirAll(d, 0o700), sys.Write(filepath.Join(d, "checks"), name+"\n", 0o600)) == nil {
		do(d)
	}
	os.RemoveAll(d)
}

func (r *round) settleKnown(current []string) {
	var keep []string
	for _, l := range sys.Lines(r.file("known")) {
		f := strings.SplitN(l, "\t", 3)
		if len(f) != 3 {
			continue
		}
		name, fix := f[1], strings.Fields(f[2])
		if slices.Contains(current, name) {
			keep = append(keep, "failed\t"+name+"\t"+f[2])
		} else if f[0] == "wait" && len(fix) > 1 {
			summary := "Known fix, without Claude: fixus " + f[2]
			complain("history", r.remember(record{T: r.now.Unix(), Run: r.now.Format("20060102-150405"), Result: "fixed", Checks: []string{name},
				Summary: summary, Known: true, Actions: []used{{Host: fix[0], Action: fix[1]}}}))
			r.tell("fixus: fixed", name+"\n"+summary)
			r.asRun(name, func(work string) { r.fixed(work, fix[0]) })
		}
	}
	complain("state", sys.Write(r.file("known"), sys.Join(keep), 0o600))
}

// knownFix is true when it was applied now.
func (r *round) knownFix(name, fix string) (ok bool) {
	for _, l := range sys.Lines(r.file("known")) {
		if f := strings.SplitN(l, "\t", 3); len(f) == 3 && f[1] == name {
			return false
		}
	}
	f := strings.Fields(fix)
	if len(f) > 1 && r.Hosts[f[0]] != "" {
		r.asRun(name, func(work string) { ok = r.on(f[0], work, os.Stdout, os.Stderr, f[1:]...) == 0 }) // limited like Claude is
	}
	state := "failed"
	if ok {
		state = "wait"
	}
	complain("state", sys.Append(r.file("known"), state+"\t"+name+"\t"+fix+"\n"))
	return ok
}

// ---- a worker ----

func (c *Controller) prompt(work string) string {
	read := func(file string) string { b, _ := os.ReadFile(file); return strings.TrimRight(string(b), "\n") }
	bullets := func(l []string) string {
		if len(l) == 0 {
			return ""
		}
		return "- " + strings.Join(l, "\n- ")
	}
	var others, slugs []string
	for _, d := range c.busy() {
		if d != work {
			others = append(others, sys.Lines(filepath.Join(d, "checks"))...)
		}
	}
	busy := ""
	if others != nil {
		busy = "\nOther fixus runs are working on these; leave them alone, and expect changes from them:\n" + bullets(others) + "\n"
	}
	for _, w := range c.wishes() {
		slugs = append(slugs, w.slug)
	}
	return strings.NewReplacer(
		"{{TODO}}", bullets(sys.Lines(filepath.Join(work, "todo"))), "{{FAILING}}", read(filepath.Join(work, "failing")), "{{BUSY}}", busy,
		"{{HOSTS}}", bullets(c.hostNames()), "{{SLUGS}}", strings.Join(slugs[:min(len(slugs), 60)], " "),
		"{{NOTES}}", read(c.Notes), "{{RUNBOOK}}", read(c.Runbook)).Replace(assets.Prompt)
}

func (c *Controller) worker(work string) (int, error) {
	lock, err := sys.Lock(filepath.Join(work, "lock"), 10*time.Second)
	if err != nil {
		fmt.Println("already running")
		return 0, nil
	}
	err = c.work(work)
	err = errors.Join(err, os.RemoveAll(work))
	lock.Close()
	c.metrics()
	return sys.ExitCode(err), err
}

var (
	resultLine = regexp.MustCompile(`RESULT: (fixed|not_fixed|needs_human)(?: - )?(.*)`)
	needsLine  = regexp.MustCompile("(?m)^[\\s*`-]*NEEDS:\\s*([^|\\n]*)\\|([^|\\n]*)\\|(.*)$")
	titles     = map[string]string{"fixed": "fixed", "needs_human": "needs you", "not_fixed": "couldn't fix"}
)

func (c *Controller) work(work string) error {
	began, run := time.Now(), filepath.Base(work)
	checks := sys.Lines(filepath.Join(work, "checks"))
	log, errFile := c.file("runs/"+run+".jsonl"), c.file("runs/"+run+".err")
	_, err := os.Stat(filepath.Join(work, "fake"))
	real := err != nil
	if _, err := c.secretValue(""); err != nil {
		return err
	}
	for _, h := range c.hostNames() {
		if c.Hosts[h] != "local" {
			c.sshKey(h) // without one it is just unreachable
		}
	}
	c.metrics()

	claudeErr := c.claude(work, log, errFile)
	old, _ := filepath.Glob(c.file("runs/*"))
	for _, f := range old {
		if info, err := os.Stat(f); err == nil && time.Since(info.ModTime()) > 30*24*time.Hour {
			os.Remove(f)
		}
	}

	// Read the report, remember the outcome, tell the user.
	report, r := transcript(log)
	r.T, r.Run, r.Checks = began.Unix(), run, checks
	names := strings.Join(checks, ", ")
	keep := func(result, summary string) {
		if r.Result, r.Summary = result, summary; real {
			complain("history", c.remember(r))
		}
	}
	found := resultLine.FindAllStringSubmatch(report, -1)
	if found == nil {
		why := fmt.Sprintf("claude exit %d, no result", sys.ExitCode(claudeErr))
		keep("failed", why)
		b, _ := os.ReadFile(errFile)
		c.tell("fixus: failed", fmt.Sprintf("%s\n%s. %s", names, why, b[max(0, len(b)-300):]))
		c.heartbeat("false", why+" ("+run+")")
		return errors.New(why)
	}
	result, summary := found[len(found)-1][1], strings.TrimSpace(found[len(found)-1][2])
	wish := ""
	clean := func(s string) string { return strings.TrimSpace(strings.NewReplacer("\t", " ", "`", "").Replace(s)) }
	for i, n := range needsLine.FindAllStringSubmatch(report, 3) {
		what := clean(n[2])
		if i == 0 {
			wish = "\nWould have helped: " + what[:min(len(what), 200)]
		}
		if real {
			complain("wishes", sys.Append(c.file("needs.tsv"), strings.Join([]string{began.Format("2006-01-02"), names, strings.ToLower(clean(n[1])), what, clean(n[3])}, "\t")+"\n"))
		}
	}
	if result == "fixed" {
		var told []string
		for _, a := range r.Actions {
			if a.Action == "restart" && !slices.Contains(told, a.Host) {
				told = append(told, a.Host)
				c.fixed(work, a.Host)
			}
		}
	}
	if real {
		complain("state", c.shared(func() error {
			l := slices.DeleteFunc(sys.Lines(c.file("needs-you")), func(n string) bool { return slices.Contains(checks, n) })
			if result == "needs_human" {
				l = append(l, checks...)
			}
			return sys.Write(c.file("needs-you"), sys.Join(l), 0o600)
		}))
	}
	keep(result, summary)
	c.tell("fixus: "+titles[result], fmt.Sprintf("%s\n%s%s\n(runs/%s.jsonl)", names, summary, wish, run))
	c.heartbeat("true")
	return nil
}

func (c *Controller) claude(work, log, errFile string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	bin := filepath.Join(c.runtime, "bin")
	link := filepath.Join(bin, "fixus") // Claude's only command is this program
	if now, _ := os.Readlink(link); now != self {
		os.Remove(link)
		if err := os.Symlink(self, link); err != nil {
			return err
		}
	}
	allowed, tools := []string{"Bash(fixus:*)"}, "Bash"
	for _, d := range c.WebDomains {
		allowed, tools = append(allowed, "WebFetch(domain:"+d+")"), "Bash,WebFetch"
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.Claude.TimeLimit.Duration)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", append([]string{"-p", c.prompt(work),
		"--model", c.Claude.Model, "--max-turns", fmt.Sprint(c.Claude.MaxTurns), "--tools", tools, "--permission-mode", "dontAsk",
		"--setting-sources", "project", "--strict-mcp-config", "--no-session-persistence", "--output-format", "stream-json", "--verbose",
		"--allowedTools"}, allowed...)...)
	cmd.Dir = filepath.Join(c.runtime, "work") // outside $HOME, so no personal CLAUDE.md is picked up
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 20 * time.Second
	// Only these variables reach Claude: no notifier tokens, no SSH key.
	cmd.Env = []string{"FIXUS_INSIDE_RUN=" + work, "HOME=" + conf.Home(), "PATH=" + bin + ":" + os.Getenv("PATH"), "LANG=" + pick(os.Getenv("LANG"), "C.UTF-8")}
	for _, v := range []string{"XDG_RUNTIME_DIR", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "FIXUS_CONFIG_DIR"} {
		if os.Getenv(v) != "" {
			cmd.Env = append(cmd.Env, v+"="+os.Getenv(v))
		}
	}
	for _, v := range []string{"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"} {
		if token, _ := c.secretValue(v); token != "" {
			cmd.Env = append(cmd.Env, v+"="+token)
			break
		}
	}
	out, err1 := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	errOut, err2 := os.OpenFile(errFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	defer out.Close()
	defer errOut.Close()
	cmd.Stdout, cmd.Stderr = out, errOut
	err = cmd.Run()
	if err != nil && cmd.ProcessState == nil {
		fmt.Fprintln(errOut, err)
	}
	return err
}
