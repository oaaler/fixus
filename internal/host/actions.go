package host

import (
	"bufio"
	"encoding/json"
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
	"github.com/oaaler/fixus/internal/sys"
)

type action struct {
	name, usage, help string
	changes, hidden   bool
	run               func(h *Host, args []string) error
}

func reads(usage, help string, run func(*Host, []string) error) action {
	name, _, _ := strings.Cut(usage, " ")
	return action{name: name, usage: usage, help: help, run: run}
}
func changes(usage, help string, run func(*Host, []string) error) action {
	a := reads(usage, help, run)
	a.changes = true
	return a
}

var core = []action{
	reads("units", "units that may be restarted, and their state (databases: logs only)", units),
	reads("status <unit>", "state of a unit, and its last lines", status),
	reads("logs <unit> [lines]", `log of any service, or "kernel"; default 80, max 300`, logs),
	reads("logs-grep <unit> <word>", "last 80 lines with the word, from the last 5000", logsGrep),
	reads("failed", "every failed unit and container", failed),
	reads("health [name]", "ask the app's own health URL (no name: list them)", health),
	reads("ps", "containers", func(h *Host, _ []string) error {
		return h.show(h.engine("ps", "-a", "--format", "table {{.Names}}\t{{.Status}}\t{{.Image}}"))
	}),
	reads("stats", "container memory and CPU", func(h *Host, _ []string) error {
		return h.show(h.engine("stats", "--no-stream", "--format", "table {{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}"))
	}),
	reads("df", "disk space", func(h *Host, _ []string) error {
		return h.show(exec.Command("df", "-h", "-x", "tmpfs", "-x", "devtmpfs", "-x", "overlay", "-x", "efivarfs"))
	}),
	reads("free", "memory and load", func(h *Host, _ []string) error {
		return errors.Join(h.show(exec.Command("free", "-h")), h.show(exec.Command("uptime")))
	}),
	reads("top [cpu|mem]", "the processes using the most CPU (or memory), with load and memory", top),
	reads("wait <seconds>", "pause, at most 120", wait),
	changes("reload <unit>", "re-read the config without stopping", reload),
	changes("start <unit>", "start a stopped unit; does nothing when it runs", start),
	changes("restart <unit>", "last resort; refused while the app is in use", restart),
	changes("approve <number>", "run something that waits for approval (only a person can)", approve),
	reads("rearm", "after an unknown caller: allow changes again (only a person can)", rearm),
	reads("controllers", "controllers this host has heard from, and how many seconds ago", controllers),
	reads("pending", "what waits for approval", showPending),
	reads("audit [lines]", "every change that was made or refused here", audit),
	reads("evidence <unit>", "status and logs saved just before the last restart", evidence),
	{name: "run-fixed", hidden: true, run: runFixed},
	{name: "beat", hidden: true, run: beat},
}

// Extra actions, switched on by name in host.toml.
var groups = map[string][]action{
	"tailscale": {reads("tailscale", "state, health messages and node key expiry", tailscale)},
	"system": {
		reads("disk-usage", "biggest folders (two levels)", diskUsage),
		changes("reboot", "reboot this host in one minute", reboot),
	},
	"arr": {
		reads("arr-health <app>", "problems the app reports about itself (Sonarr, Radarr, Prowlarr, ...)", arrHealth),
		changes("arr-recheck <app>", "make the app test itself again (Prowlarr: all indexers too)", arrRecheck),
	},
	"shell":  {changes("sh '<command>'", "any command, as the account that runs fixctl; 2 minutes at most", shell)},
	"restic": {changes("restic-unlock", "remove stale locks from the backup repository", resticUnlock)},
	"upgrade": {
		changes("upgrade <component> [version]", "back up, upgrade, wait for health, roll back if unhealthy", startUpgrade),
		reads("job <component>", "state of that upgrade (running, ok, failed, rolled-back) and its last log lines", job),
	},
}

// top shows the host's processes by program name only: command lines can hold secrets.
func top(h *Host, args []string) error {
	sort := "%CPU"
	switch {
	case len(args) == 1 && args[0] == "mem":
		sort = "%MEM"
	case len(args) > 1 || len(args) == 1 && args[0] != "cpu":
		return refuse("usage: top [cpu|mem]")
	}
	out, err := sys.Output(exec.Command("top", "-b", "-n", "1", "-w", "160", "-o", sort))
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	// Five lines of totals, a blank one, the header and 20 processes.
	fmt.Fprintln(h.out, strings.Join(lines[:min(len(lines), 27)], "\n"))
	return nil
}

// ---- your own scripts in actions.d/ ----

var declared = regexp.MustCompile(`^#(\+?): *(([a-z][a-z0-9-]*)[^|]*?) *\| *(.*)$`)

func (h *Host) loadActions() error {
	h.actions = slices.Clone(core)
	for _, g := range h.Actions {
		if groups[g] == nil {
			return refuse("host.toml: no such actions '%s'", g)
		}
		h.actions = append(h.actions, groups[g]...)
	}
	for _, file := range fleet.Files(h.playbooks, h.dir, "actions.d") {
		f, err := os.Open(file)
		if err != nil {
			return refuse("%v", err)
		}
		for s := bufio.NewScanner(f); s.Scan(); {
			m := declared.FindStringSubmatch(s.Text())
			if m == nil {
				continue
			}
			if _, err := h.find(m[3]); err == nil {
				f.Close()
				return refuse("%s: there already is an action '%s'", file, m[3])
			}
			name := m[3]
			h.actions = append(h.actions, action{name: name, usage: m[2], help: m[4], changes: m[1] == "+",
				run: func(h *Host, args []string) error {
					c, err := h.script(file, "action_"+strings.ReplaceAll(name, "-", "_"), args...)
					if err != nil {
						return err
					}
					if !strings.HasSuffix(file, ".sh") { // any other language gets the action's name
						c.Args = append([]string{file, name}, args...)
					}
					return quiet(h.show(c))
				}})
		}
		f.Close()
	}
	return nil
}

// silent is for a script that already said what is wrong.
type silent struct{ error }

func (s silent) Unwrap() error { return s.error }
func quiet(err error) error {
	var e *exec.ExitError
	if errors.As(err, &e) && e.ExitCode() == 2 {
		return silent{err}
	}
	return err
}

// scripts lists the files in actions.d/ that define a function.
func (h *Host) scripts(function string) (out []string) {
	for _, f := range fleet.Files(h.playbooks, h.dir, "actions.d") {
		if strings.HasSuffix(f, ".sh") && defines(f, function) {
			out = append(out, f)
		}
	}
	return out
}
func defines(file, function string) bool {
	b, _ := os.ReadFile(file)
	return regexp.MustCompile(`(?m)^\s*(function\s+)?` + regexp.QuoteMeta(function) + `\s*\(\)`).Match(b)
}

// script runs a function from a bash file, with the helpers in lib.sh. Other files are run as they are.
func (h *Host) script(file, function string, args ...string) (*exec.Cmd, error) {
	if err := h.trusted(file); err != nil {
		return nil, err
	}
	c := exec.Command(file, args...)
	if strings.HasSuffix(file, ".sh") {
		code := assets.Lib + "source \"$1\"; fn=$2; shift 2; \"$fn\" \"$@\"\n"
		c = exec.Command("bash", append([]string{"-c", code, filepath.Base(file), file, function}, args...)...)
	}
	c.Env = h.scriptEnv()
	return c, nil
}

func (h *Host) scriptEnv() []string {
	self, _ := os.Executable()
	env := append(os.Environ(), "FIXUS="+self, "FIXUS_DIR="+h.dir, "ENGINE="+h.Engine)
	if h.remote {
		env = append(env, "FIXUS_REMOTE=1")
	}
	if h.serviceHome != "" {
		env = append(env, "SERVICE_USER="+h.ServiceUser, "SERVICE_HOME="+h.serviceHome, "SERVICE_RUNTIME="+h.serviceRuntime)
	}
	for k, v := range h.Env {
		env = append(env, k+"="+v)
	}
	return env
}

// Helper answers lib.sh: "fixus __host unit <name>" and so on.
func Helper(args []string) int {
	h, err := Open(os.Getenv("FIXUS_REMOTE") != "", os.Stdout, os.Stderr)
	if err == nil {
		err = h.helper(args)
	}
	if err == nil {
		return 0
	}
	var r Refusal
	if errors.As(err, &r) {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	return 1
}
func (h *Host) helper(args []string) error {
	if len(args) < 2 {
		return refuse("bad helper call")
	}
	if args[0] == "uctl" {
		u, err := h.want(args[2:])
		if err != nil {
			return err
		}
		if args[1] == "start" || args[1] == "restart" {
			if err := h.mayStart(u); err != nil {
				return err
			}
			return h.change(args[1], u)
		} else if args[1] == "is-active" {
			fmt.Println(h.active(u))
			return nil
		}
		fmt.Print(h.status(u, 20))
		return nil
	}
	if args[0] == "unit" {
		u, err := h.want(args[1:])
		fmt.Println(u.name)
		return err
	}
	u, err := h.lookup(args[1])
	if err != nil {
		return err
	}
	switch args[0] {
	case "container":
		fmt.Println(u.containerName())
	case "may-start":
		return h.mayStart(u)
	case "in-use":
		why := h.inUse(u)
		if why == "" {
			return errors.New("not in use")
		}
		fmt.Println(why)
	}
	return nil
}
func (u unit) containerName() string {
	if u.c != nil {
		return u.c.name
	}
	return u.name
}

// ---- the standard actions ----

// count is the optional number of lines in args[i].
func count(args []string, i int) int {
	if len(args) > i {
		if n, err := strconv.Atoi(args[i]); err == nil && n >= 0 && n <= 300 {
			return n
		}
	}
	return 80
}

func units(h *Host, _ []string) error {
	note := func(u unit) string {
		if h.protected(u) != "" {
			return ", logs only"
		}
		return ""
	}
	for _, s := range h.SystemUnits {
		u := unit{name: s, system: true}
		state, _ := sys.Output(exec.Command("systemctl", "is-active", s))
		h.say("%-28s %s (system)%s", s, state, note(u))
	}
	out, _ := sys.Output(h.asUser("systemctl", "--user", "list-units", "--all", "--type=service", "--no-legend", "--plain"))
	for _, l := range sys.Split(out) {
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		if u := (unit{name: strings.TrimSuffix(f[0], ".service")}); h.allowed(u) {
			h.say("%-28s %s/%s%s", u.name, f[2], f[3], note(u))
		}
	}
	h.loadContainers()
	for i := range h.rows {
		c := &h.rows[i]
		if u := (unit{name: c.name, c: c}); h.allowed(u) {
			name, also := c.name, ""
			if c.service != "" {
				name, also = c.service, " "+c.name
			}
			h.say("%-28s %s (container%s%s)", name, c.state, also, note(u))
		}
	}
	return nil
}

func status(h *Host, args []string) error {
	u, err := h.want(args)
	if err == nil {
		h.say("%s", strings.TrimRight(h.status(u, 20), "\n"))
	}
	return err
}

func logs(h *Host, args []string) error {
	if len(args) == 0 {
		return refuse("which unit?")
	}
	if err := h.mayRead(args[0]); err != nil {
		return err
	}
	text, err := h.logs(args[0], count(args, 1))
	if err == nil {
		h.say("%s", strings.TrimRight(text, "\n"))
	}
	return err
}

func logsGrep(h *Host, args []string) error {
	if len(args) != 2 {
		return refuse("usage: logs-grep <unit> <word>")
	}
	if err := h.mayRead(args[0]); err != nil {
		return err
	}
	text, err := h.logs(args[0], 5000)
	if err != nil {
		return err
	}
	var found []string
	for _, l := range sys.Split(Redact(text)) { // masked first, so a search can't reveal a secret
		if strings.Contains(strings.ToLower(l), strings.ToLower(args[1])) {
			found = append(found, l)
		}
	}
	if found == nil {
		found = []string{"(no lines with " + args[1] + ")"}
	}
	h.say("%s", strings.Join(sys.Last(found, 80), "\n"))
	return nil
}

func failed(h *Host, _ []string) error {
	h.say("user:")
	h.show(h.asUser("systemctl", "--user", "--failed", "--no-legend", "--plain"))
	h.say("system:")
	h.show(exec.Command("systemctl", "--failed", "--no-legend", "--plain"))
	if h.Engine != "docker" {
		return nil
	}
	h.say("containers:")
	out, err := sys.Output(h.engine("ps", "-a", "--format", `{{.Names}}\t{{.Status}}`))
	bad := regexp.MustCompile(`unhealthy|Restarting|Dead|Exited \([^0]`)
	for _, l := range sys.Split(out) {
		if bad.MatchString(l) {
			h.say("%s", strings.ReplaceAll(l, `\t`, "\t"))
		}
	}
	return err
}

func health(h *Host, args []string) error {
	if len(args) == 0 {
		var names []string
		for n := range h.Health {
			names = append(names, n)
		}
		slices.Sort(names)
		h.say("%s", strings.Join(names, "\n"))
		return nil
	}
	url := h.Health[args[0]]
	if url == "" {
		return refuse("no health URL named %s", args[0])
	}
	code, body, err := sys.Request("GET", url, nil, "", 15*time.Second)
	if err != nil {
		h.say("no answer: %v", err)
		return nil
	}
	h.say("HTTP %d\n%s", code, strings.ToValidUTF8(string(body[:min(len(body), 400)]), ""))
	return nil
}

func wait(h *Host, args []string) error {
	n := 30
	if len(args) > 0 {
		if v, err := strconv.Atoi(args[0]); err == nil && v >= 0 && v <= 120 {
			n = v
		}
	}
	time.Sleep(time.Duration(n) * time.Second)
	h.say("waited %ds", n)
	return nil
}

func start(h *Host, args []string) error {
	u, err := h.want(args)
	if err == nil {
		err = h.mayStart(u)
	}
	if err != nil {
		return err
	}
	now := h.active(u)
	if now == "active" || now == "activating" || now == "reloading" {
		h.say("%s is already %s: nothing done", u.name, now)
		return nil
	}
	if err := h.change("start", u); err != nil {
		return err
	}
	h.say("start of %s requested (was %s); check its status after a wait", u.name, now)
	return nil
}

func (h *Host) evidenceDir() string { return filepath.Join(conf.State(), "evidence") }

func restart(h *Host, args []string) error {
	u, err := h.want(args)
	if err == nil {
		err = h.mayStart(u)
	}
	if err != nil {
		return err
	}
	if h.restartedBefore(u) {
		return refuse("%s was already restarted for this problem and that didn't fix it. Look for another cause, or report needs_human.", u.name)
	}
	if why := h.inUse(u); why != "" {
		return refuse("%s. Try again later, or report it.", why)
	}
	h.saveEvidence(u)
	if err := h.change("restart", u); err != nil {
		return err
	}
	if err := h.recordRestart(u); err != nil {
		return err
	}
	h.say("restart of %s requested; check its status after a wait. Logs from before: evidence %s", u.name, u.name)
	return nil
}

func (h *Host) saveEvidence(u unit) {
	if err := os.MkdirAll(h.evidenceDir(), 0o700); err != nil {
		return
	}
	old, _ := filepath.Glob(filepath.Join(h.evidenceDir(), "*.log"))
	for _, f := range old {
		if info, err := os.Stat(f); err == nil && time.Since(info.ModTime()) > 30*24*time.Hour {
			os.Remove(f)
		}
	}
	text, _ := h.logs(u.name, 300)
	sys.Write(filepath.Join(h.evidenceDir(), u.name+"."+time.Now().Format("20060102-150405")+".log"), Redact(h.status(u, 0)+text), 0o600)
}

func evidence(h *Host, args []string) error {
	u, err := h.want(args)
	if err != nil {
		return err
	}
	files, _ := filepath.Glob(filepath.Join(h.evidenceDir(), u.name+".[0-9]*.log"))
	if len(files) == 0 {
		h.say("nothing saved for %s", u.name)
		return nil
	}
	slices.Sort(files)
	b, err := os.ReadFile(files[len(files)-1])
	h.say("saved as %s\n%s", filepath.Base(files[len(files)-1]), b)
	return err
}

func reload(h *Host, args []string) error {
	u, err := h.want(args)
	if err != nil {
		return err
	}
	kind := h.Reload[u.name]
	switch {
	case kind == "nginx":
		err = h.reloadNginx(u)
	case kind == "prometheus":
		err = h.reloadPrometheus(u)
	case kind != "" && len(h.scripts("reload_"+kind)) > 0:
		var c *exec.Cmd
		if c, err = h.script(h.scripts("reload_" + kind)[0], "reload_"+kind, u.name); err == nil {
			err = quiet(h.show(c))
		}
	default:
		var can []string
		for n := range h.Reload {
			can = append(can, n)
		}
		slices.Sort(can)
		return refuse("%s can't reload (only: %s)", u.name, strings.Join(can, " "))
	}
	if err == nil {
		h.say("%s reloaded", u.name)
	}
	return err
}

func (h *Host) reloadNginx(u unit) error {
	const file = "/etc/nginx/nginx.conf"
	c := u.containerName()
	// A single mounted file: after an edit that replaces it, the container still has the old one.
	src, err := sys.Output(h.engine("inspect", c, "--format", `{{range .Mounts}}{{if eq .Destination "`+file+`"}}{{.Source}}{{end}}{{end}}`))
	if err != nil {
		return err
	}
	if src != "" {
		outside, err1 := sys.Output(h.asUser("cat", src))
		inside, err2 := sys.Output(h.engine("exec", c, "cat", file))
		if err := errors.Join(err1, err2); err != nil {
			return err
		}
		if outside != inside {
			return refuse("the config on disk is newer than the one in the container; that needs a restart")
		}
	}
	if err := h.show(h.engine("exec", c, "nginx", "-t")); err != nil {
		return err
	}
	return h.show(h.engine("exec", c, "nginx", "-s", "reload"))
}

var origin = regexp.MustCompile(`^https?://[^/]+`)

func (h *Host) reloadPrometheus(u unit) error { // needs --web.enable-lifecycle and a health URL
	base := origin.FindString(h.Health[u.name])
	if base == "" {
		return refuse("set the health URL of %s first", u.name)
	}
	if h.engine("exec", u.containerName(), "promtool", "check", "config", "/etc/prometheus/prometheus.yml").Run() != nil {
		return refuse("the Prometheus config has errors")
	}
	code, _, err := sys.Request("POST", base+"/-/reload", nil, "", 30*time.Second)
	if err == nil && code >= 400 {
		err = fmt.Errorf("Prometheus answered HTTP %d", code)
	}
	return err
}

// ---- extra actions ----

func tailscale(h *Host, _ []string) error {
	out, err := sys.Output(exec.Command("tailscale", "status", "--json"))
	if err != nil {
		return err
	}
	var s struct {
		BackendState string
		Health       []string
		Self         struct {
			HostName  string
			Online    bool
			KeyExpiry string
		}
	}
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		return err
	}
	if s.Self.KeyExpiry == "" {
		s.Self.KeyExpiry = "never"
	}
	h.say("state: %s\nself: %s online=%t key expiry: %s", s.BackendState, s.Self.HostName, s.Self.Online, s.Self.KeyExpiry)
	for _, m := range s.Health {
		h.say("health: %s", m)
	}
	return nil
}

func diskUsage(h *Host, _ []string) error {
	c := exec.Command("sudo", "-n", "timeout", "90", "du", "-x", "-B1", "--max-depth=2", "/")
	b, err := c.Output()
	if sys.ExitCode(err) == 124 {
		h.say("(stopped after 90 s: partial)")
	}
	type folder struct {
		size int64
		path string
	}
	var all []folder
	for _, l := range sys.Split(string(b)) {
		if size, path, ok := strings.Cut(l, "\t"); ok {
			n, _ := strconv.ParseInt(size, 10, 64)
			all = append(all, folder{n, path})
		}
	}
	slices.SortFunc(all, func(a, b folder) int { return int((b.size - a.size) >> 10) })
	for _, f := range all[:min(len(all), 25)] {
		h.say("%8.1fG  %s", float64(f.size)/(1<<30), f.path)
	}
	return nil
}

func reboot(h *Host, _ []string) error {
	if j := upgrading(); j != "" {
		return refuse("%s is running", j)
	}
	if err := h.show(exec.Command("sudo", "-n", "systemd-run", "--unit=fixus-reboot", "--collect", "--quiet", "--on-active=60", "systemctl", "reboot")); err != nil {
		return err
	}
	h.say("reboot in 60 s; wait about 3 minutes, then check the monitoring")
	return nil
}

var (
	xmlKey  = regexp.MustCompile(`<ApiKey>(.*?)</ApiKey>`)
	yamlKey = regexp.MustCompile(`(?ms)^auth:.*?^  apikey: *['"]?([^\s'"]+)`)
)

func (h *Host) arr(app, method, path, body string) ([]byte, error) {
	a, ok := h.Arr[app]
	if !ok {
		var names []string
		for n := range h.Arr {
			names = append(names, n)
		}
		slices.Sort(names)
		return nil, refuse("unknown app '%s' (only: %s)", app, strings.Join(names, " "))
	}
	text, err := sys.Output(h.asUser("cat", a.Config))
	if err != nil {
		return nil, err
	}
	m := xmlKey.FindStringSubmatch(text)
	if m == nil {
		m = yamlKey.FindStringSubmatch(text)
	}
	if m == nil {
		return nil, refuse("no API key found for %s", app)
	}
	code, b, err := sys.Request(method, strings.TrimSuffix(a.URL, "/")+"/"+path, map[string]string{"X-Api-Key": m[1], "Content-Type": "application/json"}, body, 2*time.Minute)
	if err == nil && code >= 400 {
		err = fmt.Errorf("%s answered HTTP %d", app, code)
	}
	return b, err
}

func first(args []string) string {
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

func arrHealth(h *Host, args []string) error {
	app := first(args)
	if app == "bazarr" {
		b, err := h.arr(app, "GET", "system/health", "")
		var r struct {
			Data []struct{ Object, Issue string }
		}
		if err = errors.Join(err, json.Unmarshal(b, &r)); err != nil {
			return err
		}
		for _, d := range r.Data {
			h.say("%s: %s", d.Object, d.Issue)
		}
	} else {
		b, err := h.arr(app, "GET", "health", "")
		if err != nil {
			return err
		}
		var r []struct{ Type, Source, Message string }
		if err := json.Unmarshal(b, &r); err != nil {
			return err
		}
		for _, d := range r {
			h.say("%s %s: %s", d.Type, d.Source, d.Message)
		}
	}
	h.say("(end of list)")
	return nil
}

func arrRecheck(h *Host, args []string) error {
	app := first(args)
	if app == "bazarr" {
		return refuse("Bazarr has no recheck; see arr-health")
	}
	if app == "prowlarr" {
		b, err := h.arr(app, "POST", "indexer/testall", "")
		var r []struct {
			ID                 int
			IsValid            bool
			ValidationFailures []struct{ ErrorMessage string }
		}
		if json.Unmarshal(b, &r) != nil && err != nil { // it answers 400 when an indexer fails
			return err
		}
		for _, i := range r {
			result := "ok"
			if !i.IsValid {
				result = "failed:"
				for _, f := range i.ValidationFailures {
					result += " " + f.ErrorMessage + ";"
				}
			}
			h.say("indexer %d: %s", i.ID, result)
		}
	}
	if _, err := h.arr(app, "POST", "command", `{"name":"CheckHealth"}`); err != nil {
		return err
	}
	h.say("recheck started; see arr-health in a minute")
	return nil
}

func resticUnlock(h *Host, _ []string) error {
	if h.Restic.Unit == "" || h.Restic.Secrets == "" {
		return refuse("host.toml: set unit and secrets under [restic]")
	}
	if h.asUser("systemctl", "--user", "is-active", "-q", h.Restic.Unit+".service").Run() == nil {
		return refuse("the backup is running")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	// Decrypts and runs as the backup's own user, in one process: the secrets never reach argv or disk.
	c := h.asUser(self, "__with-secrets", h.Restic.Secrets, "restic", "unlock")
	c.Env = h.scriptEnv()
	return h.show(c)
}
