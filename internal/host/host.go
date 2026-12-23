// Package host is the part that acts. It decides what is allowed on this machine, keeps the limits, and logs
// every change. On a remote machine it is the forced command of the fixus SSH key.
package host

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/oaaler/fixus/assets"
	"github.com/oaaler/fixus/internal/conf"
	"github.com/oaaler/fixus/internal/fleet"
	"github.com/oaaler/fixus/internal/sys"
)

type Config struct {
	Mode        string
	Engine      string
	ServiceUser string   `toml:"service_user"`
	Quadlets    bool     // may every quadlet be restarted?
	Compose     bool     // docker: may every Compose container be restarted?
	Containers  []string // docker: others that may be
	UserUnits   []string `toml:"user_units"`
	SystemUnits []string `toml:"system_units"`
	Jobs        []string
	Never       conf.Regexp
	Actions     []string
	LogWithSudo bool     `toml:"log_with_sudo"`
	LogsAny     bool     `toml:"logs_any"`  // may the agent read the log of any service, not only those it may touch?
	LogUnits    []string `toml:"log_units"` // more units it may read the log of
	Tailnet     struct { // who may call over the tailnet: see tailnet.go
		Tag    string   // the node must have this tag, such as tag:fixus
		Nodes  []string // and, if given, one of these names
		Socket string   // tailscaled's local API, when it isn't at the usual place
	}
	Socket struct { // who may call the socket: see caller.go
		Unit string // the systemd unit the caller belongs to, such as fixus.service
		User string // the account it runs as, when that isn't this one
	}
	Limits struct {
		ChangesPerHour int           `toml:"changes_per_hour"`
		RestartEvery   conf.Duration `toml:"restart_every"`
		CallsPerMinute int           `toml:"calls_per_minute"`
	}
	Fleet   fleet.Config // playbooks from a release of the fleet config
	Aliases map[string]string
	Health  map[string]string
	Reload  map[string]string
	InUse   map[string]string `toml:"in_use"`
	Env     map[string]string // for your own scripts

	Jellyfin struct{ Media string }
	Stash    struct{ Config string }
	Nzbget   struct {
		Config string
		Read   []string // a command that prints the config, when a plain read isn't possible
	}
	Arr    map[string]struct{ URL, Config string }
	Restic struct{ Secrets, Unit string }

	Upgrade struct {
		Repo, Quadlets, Deploy string
		BackupDir              string `toml:"backup_dir"`
		BackupDays             int    `toml:"backup_days"`
	}
}

// Refusal is what the agent gets to read when something isn't allowed.
type Refusal string

func (r Refusal) Error() string { return "refused: " + string(r) }
func refuse(format string, a ...any) error {
	return Refusal(fmt.Sprintf(format, a...))
}

type Host struct {
	Config
	dir       string // config
	state     string
	remote    bool // only root's config counts
	outside   bool // asked over SSH or a socket
	out, err  io.Writer
	problems  []string // ids of the failing checks, when the agent asks; empty for a person
	args      []string
	actions   []action
	rows      []container
	playbooks []fleet.Playbook

	serviceHome, serviceRuntime string // only when service_user is someone else
}

var (
	word     = regexp.MustCompile(`^[A-Za-z0-9_.@][A-Za-z0-9_.@-]{0,63}$`)
	problem  = regexp.MustCompile(`^@([0-9a-f]{8}(?:\.[0-9a-f]{8})*)$`)
	actionRe = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
)

// Open reads the config. What a remote caller triggers must not be changeable by the account it logs in to,
// so then only root's config counts.
func Open(remote bool, out, errOut io.Writer) (*Host, error) {
	h := &Host{remote: remote, out: out, err: errOut, state: filepath.Join(conf.State(), "host")}
	h.Mode, h.Engine, h.Quadlets, h.Compose = "act", "podman", true, true
	h.Never = conf.MustRegexp(`^(.*[-_])?(postgres(ql)?|db|mariadb|mysql)$`)
	h.Limits.ChangesPerHour = 10
	h.Limits.CallsPerMinute = 60
	h.Limits.RestartEvery.UnmarshalText([]byte("24h"))
	h.Upgrade.BackupDays = 30

	h.dir = etcDir
	if !remote && os.Geteuid() != 0 {
		if _, err := os.Stat(filepath.Join(conf.Dir(), "host.toml")); err == nil {
			h.dir = conf.Dir()
		}
	}
	file := filepath.Join(h.dir, "host.toml")
	if _, err := os.Stat(file); err != nil {
		if _, err := os.Stat(filepath.Join(h.dir, "host.conf")); err == nil {
			return nil, refuse("%s still has the old host.conf: run fixus migrate there", h.dir)
		}
		return nil, refuse("no host config at %s", file)
	}
	if err := h.trusted(file); err != nil {
		return nil, err
	}
	if err := conf.Load(file, &h.Config); err != nil {
		return nil, refuse("%v", err)
	}
	if h.Engine != "podman" && h.Engine != "docker" {
		return nil, refuse("host.toml: engine must be podman or docker")
	}
	if h.ServiceUser != "" {
		u, err := user.Lookup(h.ServiceUser)
		if err != nil {
			return nil, refuse("host.toml: %v", err)
		}
		if u.Uid != fmt.Sprint(os.Geteuid()) {
			h.serviceHome, h.serviceRuntime = u.HomeDir, "/run/user/"+u.Uid
		}
	}
	if h.Fleet.Dir != "" {
		h.Fleet.Dir = conf.Path(h.dir, h.Fleet.Dir)
	}
	var err error
	if h.playbooks, err = fleet.Load(h.Fleet); err != nil {
		return nil, refuse("%v", err)
	}
	if err := h.loadActions(); err != nil {
		return nil, err
	}
	return h, nil
}

func (h *Host) trusted(path string) error {
	if !h.remote && os.Geteuid() != 0 {
		return nil
	}
	for _, p := range []string{path, filepath.Dir(path)} {
		info, err := os.Stat(p)
		if err != nil {
			return refuse("%v", err)
		}
		if s, ok := info.Sys().(*syscall.Stat_t); !ok || s.Uid != 0 || info.Mode().Perm()&0o022 != 0 {
			return refuse("%s must be owned by root and not writable by others", p)
		}
	}
	return nil
}

// Run does one action and returns the exit code.
// Run runs an action for a person, or for a controller, on this machine.
func Run(args []string, stdout, stderr io.Writer) int {
	return runFor(args, false, false, stdout, stderr)
}

// Answer runs an action for someone on the other end of SSH or a socket. Who that is can't be checked, so it
// always counts as the agent: all limits apply, and it can't approve. rooted: only root's config counts.
func Answer(args []string, rooted bool, stdout, stderr io.Writer) int {
	return runFor(args, rooted, true, stdout, stderr)
}

func runFor(args []string, remote, outside bool, stdout, stderr io.Writer) int {
	out, errOut := &filter{w: stdout}, &filter{w: stderr}
	err := run(args, remote, outside, out, errOut)
	out.flush()
	errOut.flush()
	if err == nil {
		return 0
	}
	var s silent
	if !errors.As(err, &s) {
		fmt.Fprintln(stderr, Redact(err.Error()))
	}
	var r Refusal
	if errors.As(err, &r) {
		return 2
	}
	return sys.ExitCode(err)
}

func run(args []string, remote, outside bool, out, errOut io.Writer) error {
	h, err := Open(remote, out, errOut)
	if err != nil {
		return err
	}
	h.outside = outside
	if outside {
		if err := os.MkdirAll(h.state, 0o700); err != nil {
			return err
		}
		if err := h.busy(); err != nil {
			return err
		}
	}
	if len(args) > 0 {
		if m := problem.FindStringSubmatch(args[0]); m != nil {
			h.problems, args = strings.Split(m[1], "."), args[1:]
		}
	}
	if outside && len(h.problems) == 0 {
		h.problems = []string{"00000000"} // no failing check was named
	}
	// A shell command is one argument with any text in it; everything else is a few plain words.
	free := len(args) == 2 && args[0] == shellName && len(args[1]) <= shellMax && slices.Contains(h.Actions, "shell")
	if len(args) > 3 {
		return refuse("too many arguments")
	}
	for i, a := range args {
		if !(free && i == 1) && !word.MatchString(a) {
			return refuse("bad argument '%s'", a)
		}
	}
	if len(args) == 0 || args[0] == "help" {
		h.help()
		return nil
	}
	h.args = args
	a, err := h.find(args[0])
	if err != nil {
		return err
	}
	if err := os.MkdirAll(h.state, 0o700); err != nil {
		return err
	}
	if !a.changes {
		return a.run(h, args[1:])
	}
	return h.guard(func() error { return a.run(h, args[1:]) })
}

func (h *Host) help() {
	name, _ := os.Hostname()
	h.say("fixus %s on %s, mode: %s. Actions (* = changes something):", strings.TrimSpace(assets.Version), name, h.Mode)
	for _, a := range h.actions {
		if !a.hidden {
			mark := " "
			if a.changes {
				mark = "*"
			}
			h.say("%s %-26s %s", mark, a.usage, a.help)
		}
	}
}

func (h *Host) find(name string) (action, error) {
	i := slices.IndexFunc(h.actions, func(a action) bool { return a.name == name })
	if i < 0 || !actionRe.MatchString(name) {
		return action{}, refuse("unknown action '%s' (try help)", name)
	}
	return h.actions[i], nil
}

func (h *Host) say(format string, a ...any) { fmt.Fprintf(h.out, format+"\n", a...) }

// ---- commands ----

func (h *Host) asUser(args ...string) *exec.Cmd {
	if h.serviceHome == "" {
		return exec.Command(args[0], args[1:]...)
	}
	c := exec.Command("sudo", append([]string{"-n", "-u", h.ServiceUser, "HOME=" + h.serviceHome, "XDG_RUNTIME_DIR=" + h.serviceRuntime}, args...)...)
	c.Dir = "/tmp"
	return c
}
func (h *Host) engine(args ...string) *exec.Cmd {
	return h.asUser(append([]string{h.Engine}, args...)...)
}

// show runs a command and passes on what it prints.
func (h *Host) show(c *exec.Cmd) error {
	c.Stdout, c.Stderr = h.out, h.err
	return c.Run()
}

// both returns everything a command prints, also when it fails.
func both(c *exec.Cmd) string { b, _ := c.CombinedOutput(); return string(b) }

// ---- units: systemd services and, with Docker, containers ----

type container struct{ name, service, image, state string }

func (h *Host) loadContainers() {
	if h.Engine != "docker" || h.rows != nil {
		return
	}
	h.rows = []container{}
	out, err := sys.Output(h.engine("ps", "-a", "--format", `{{.Names}}\t{{.Label "com.docker.compose.service"}}\t{{.Image}}\t{{.State}}`))
	if err != nil {
		fmt.Fprintln(h.err, "can't list containers:", err)
	}
	for _, l := range sys.Split(out) {
		if f := strings.Split(strings.ReplaceAll(l, `\t`, "\t"), "\t"); len(f) == 4 {
			h.rows = append(h.rows, container{f[0], f[1], f[2], f[3]})
		}
	}
}

// container finds one by its name or its Compose service, so "jellyfin" finds "media-jellyfin-1".
func (h *Host) container(name string) (*container, error) {
	h.loadContainers()
	var found []string
	var last *container
	for i := range h.rows {
		if h.rows[i].name == name {
			return &h.rows[i], nil
		} else if h.rows[i].service == name {
			last, found = &h.rows[i], append(found, h.rows[i].name)
		}
	}
	if len(found) > 1 {
		return nil, refuse("%s is more than one container, use the full name: %s", name, strings.Join(found, " "))
	}
	return last, nil
}

type unit struct {
	name   string
	c      *container
	system bool
}

func (h *Host) lookup(name string) (unit, error) {
	name = strings.TrimSuffix(name, ".service")
	if a := h.Aliases[name]; a != "" {
		name = a
	}
	u := unit{name: name, system: slices.Contains(h.SystemUnits, name)}
	if !u.system && !slices.Contains(h.UserUnits, name) {
		var err error
		if u.c, err = h.container(name); err != nil {
			return u, err
		}
	}
	return u, nil
}

// want is a unit that this host allows.
func (h *Host) want(args []string) (unit, error) {
	if len(args) == 0 || args[0] == "" {
		return unit{}, refuse("which unit?")
	}
	u, err := h.lookup(args[0])
	if err == nil && !h.allowed(u) {
		err = refuse("%s is not a unit fixus may touch (see 'units')", u.name)
	}
	return u, err
}

func (h *Host) allowed(u unit) bool {
	switch {
	case u.system || slices.Contains(h.UserUnits, u.name):
		return true
	case u.c != nil:
		return slices.Contains(h.Containers, u.name) || slices.Contains(h.Containers, u.c.name) || h.Compose && u.c.service != ""
	case !h.Quadlets:
		return false
	}
	path, _ := sys.Output(h.asUser("systemctl", "--user", "show", "-p", "FragmentPath", "--value", u.name+".service"))
	return strings.Contains(path, "/systemd/generator/")
}

var databaseImage = regexp.MustCompile(`(^|/)[^/]*(postgres|postgis|timescale|mariadb|mysql|mongo)[^/]*$`)

// protected says why a unit is never started or restarted, or nothing.
func (h *Host) protected(u unit) string {
	if h.Never.Match(u.name) {
		return "never started or restarted by fixus"
	}
	if u.c != nil {
		if h.Never.Match(u.c.name) || u.c.service != "" && h.Never.Match(u.c.service) {
			return "never started or restarted by fixus"
		}
		if databaseImage.MatchString(u.c.image) { // it can have any name
			return "a database: never started or restarted by fixus"
		}
	}
	return ""
}
func (h *Host) mayStart(u unit) error {
	if why := h.protected(u); why != "" {
		return refuse("%s is %s", u.name, why)
	}
	return nil
}

func (h *Host) systemctl(u unit, args ...string) *exec.Cmd {
	if u.system {
		if reads := args[0] == "is-active" || args[0] == "status"; reads && !h.LogWithSudo {
			return exec.Command("systemctl", args...)
		}
		return exec.Command("sudo", append([]string{"-n", "systemctl"}, args...)...)
	}
	return h.asUser(append([]string{"systemctl", "--user"}, args...)...)
}

const inspect = `{{.Name}} ({{.Config.Image}}): {{.State.Status}}{{if .State.Health}}, {{.State.Health.Status}}{{end}}; started {{.State.StartedAt}}, finished {{.State.FinishedAt}}, exit code {{.State.ExitCode}}, out of memory {{.State.OOMKilled}}, restarts {{.RestartCount}} {{.State.Error}}`

func (h *Host) status(u unit, lines int) string {
	if u.c != nil {
		return both(h.engine("inspect", "-f", inspect, u.c.name))
	}
	return both(h.systemctl(u, "status", "--no-pager", "-n", fmt.Sprint(lines), u.name+".service"))
}

func (h *Host) active(u unit) string {
	if u.c == nil {
		s, _ := sys.Output(h.systemctl(u, "is-active", u.name+".service"))
		return s
	}
	s, _ := sys.Output(h.engine("inspect", "-f", "{{.State.Status}}", u.c.name))
	switch s {
	case "running":
		return "active"
	case "restarting":
		return "activating"
	}
	return "inactive"
}

// change starts or restarts a unit.
func (h *Host) change(verb string, u unit) error {
	if u.c != nil {
		_, err := sys.Output(h.engine(verb, u.c.name))
		return err
	}
	_, err := sys.Output(h.systemctl(u, verb, "--no-block", u.name+".service"))
	return err
}

// logs of any service, since reading is harmless.
func (h *Host) logs(name string, lines int) (string, error) {
	u, err := h.lookup(name)
	if err != nil {
		return "", err
	}
	n, service := fmt.Sprint(lines), u.name+".service"
	system := func(args ...string) string {
		args = append([]string{"journalctl"}, args...)
		if h.LogWithSudo {
			args = append([]string{"sudo", "-n"}, args...)
		}
		return both(exec.Command(args[0], args[1:]...))
	}
	switch {
	case u.name == "kernel":
		return system("-k", "-n", n, "--no-pager"), nil
	case u.c != nil:
		return both(h.engine("logs", "--timestamps", "--tail", n, u.c.name)), nil
	case !u.system && h.asUser("systemctl", "--user", "cat", service).Run() == nil:
		return both(h.asUser("journalctl", "--user", "-u", service, "-n", n, "--no-pager")), nil
	case exec.Command("systemctl", "cat", service).Run() == nil:
		return system("-u", service, "-n", n, "--no-pager"), nil
	}
	for _, file := range h.scripts("more_logs") {
		c, err := h.script(file, "more_logs", u.name, n)
		if err != nil {
			return "", err
		}
		var b bytes.Buffer
		c.Stdout = &b
		if c.Run() == nil {
			return b.String(), nil
		}
	}
	return "", refuse("no service named %s here (see 'units' and 'failed')", u.name)
}
