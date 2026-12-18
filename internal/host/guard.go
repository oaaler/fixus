package host

// What every action that changes something goes through. The host keeps these rules itself, so they hold for
// any number of controllers. A controller puts "@<id>.<id>" in front of what the agent runs, one id per failing
// check. Without that it is a person, and only the lock and the log apply, but only on the machine itself: what
// comes in over SSH or a socket is never believed to be a person.

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oaaler/fixus/internal/sys"
)

func (h *Host) file(name string) string { return filepath.Join(h.state, name) }
func (h *Host) inRun() bool             { return len(h.problems) > 0 }

func (h *Host) guard(do func() error) (err error) {
	lock, err := sys.Lock(h.file("lock"), lockWait)
	if err != nil {
		return refuse("another change is busy on this host; try again in a minute")
	}
	defer lock.Close()
	defer func() {
		who, what := "person", "done"
		if h.inRun() {
			who = "run"
		}
		if err != nil {
			what = "refused or failed"
		}
		lines := append(sys.Lines(h.file("audit")), fmt.Sprintf("%d\t%s\t%s\t%s", time.Now().Unix(), who, what, oneLine(strings.Join(h.args, " "))))
		if e := sys.Write(h.file("audit"), sys.Join(sys.Last(lines, 1000)), 0o600); e != nil {
			err = errors.Join(err, fmt.Errorf("the change can't be logged: %w", e))
		}
	}()
	if h.inRun() {
		if err := h.mayChange(); err != nil {
			return err
		}
	}
	return do()
}

func (h *Host) mayChange() error {
	if why := h.locked(); why != "" {
		return refuse("this host is read-only since an unknown caller used the socket (%s). Report needs_human: a person must run 'fixctl rearm' on it.", why)
	}
	if h.args[0] == "approve" {
		return refuse("only a person who is logged in on this machine can approve")
	}
	switch h.Mode {
	case "act":
	case "watch":
		return refuse("this host is in watch mode, so nothing was done. Report needs_human with the command you would have run.")
	case "ask":
		if h.args[0] == shellName {
			return refuse("shell commands can't be approved in ask mode. Report needs_human with the command.")
		}
		return h.ask()
	default:
		return refuse("host.toml: mode must be act, ask or watch")
	}
	if job := upgrading(); job != "" && !(h.args[0] == "upgrade" && len(h.args) > 1 && job == jobName(h.args[1])) {
		return refuse("%s is running, which can make other checks fail. Wait until it is done (job), then look again.", job)
	}
	n, since := 0, time.Now().Add(-time.Hour).Unix()
	for _, l := range sys.Lines(h.file("audit")) {
		f := strings.Split(l, "\t")
		if t, _ := strconv.ParseInt(f[0], 10, 64); len(f) == 4 && t >= since && f[1] == "run" && f[2] == "done" {
			n++
		}
	}
	if n >= h.Limits.ChangesPerHour {
		return refuse("already %d changes in the last hour on this host. Report needs_human.", n)
	}
	return nil
}

func jobName(component string) string { return "fixus-upgrade-" + component }

// upgrading is the unit of an upgrade that is running.
func upgrading() string {
	out, _ := sys.Output(exec.Command("systemctl", "list-units", "fixus-upgrade-*", "--state=active,activating", "--plain", "--no-legend"))
	if f := strings.Fields(out); len(f) > 0 {
		return strings.TrimSuffix(f[0], ".service")
	}
	return ""
}

// ---- ask mode: remember what was asked; a person runs "approve <number>" ----

func (h *Host) pending() map[string]string { // number -> command
	out := map[string]string{}
	entries, _ := os.ReadDir(h.file("pending"))
	for _, e := range entries {
		path := filepath.Join(h.file("pending"), e.Name())
		if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > 48*time.Hour {
			os.Remove(path)
		} else if l := sys.Lines(path); len(l) == 1 {
			out[e.Name()] = l[0]
		}
	}
	return out
}

func (h *Host) ask() error {
	command, number := strings.Join(h.args, " "), ""
	for n, c := range h.pending() {
		if c == command {
			number = n
		}
	}
	if number == "" {
		last := 0
		if l := sys.Lines(h.file("last-number")); len(l) > 0 {
			last, _ = strconv.Atoi(l[0])
		}
		number = strconv.Itoa(last + 1)
		if err := errors.Join(os.MkdirAll(h.file("pending"), 0o700), sys.Write(h.file("last-number"), number+"\n", 0o600),
			sys.Write(filepath.Join(h.file("pending"), number), command+"\n", 0o600)); err != nil {
			return err
		}
	}
	if h.outside {
		return refuse(`this needs approval. Report needs_human and say: log in on that machine and run "fixctl approve %s".`, number)
	}
	return refuse(`this needs approval. Report needs_human and say: approve with "fixus <host> approve %s".`, number)
}

// approve only gets here for a person: see mayChange.
func approve(h *Host, args []string) error {
	var command string
	if len(args) > 0 {
		command = h.pending()[args[0]]
	}
	if command == "" {
		return refuse("nothing pending with that number (see 'pending')")
	}
	if err := os.Remove(filepath.Join(h.file("pending"), args[0])); err != nil {
		return err
	}
	h.args = strings.Fields(command)
	h.say("approved: %s", command)
	a, err := h.find(h.args[0])
	if err != nil {
		return err
	}
	return a.run(h, h.args[1:])
}

func showPending(h *Host, _ []string) error {
	p := h.pending()
	numbers := make([]string, 0, len(p))
	for n := range p {
		numbers = append(numbers, n)
	}
	slices.Sort(numbers)
	for _, n := range numbers {
		when := ""
		if info, err := os.Stat(filepath.Join(h.file("pending"), n)); err == nil {
			when = info.ModTime().Format("2006-01-02 15:04")
		}
		h.say("%s  %s  (%s)", n, p[n], when)
	}
	return nil
}

func audit(h *Host, args []string) error {
	for _, l := range sys.Last(sys.Lines(h.file("audit")), count(args, 0)) {
		if f := strings.SplitN(l, "\t", 4); len(f) == 4 {
			t, _ := strconv.ParseInt(f[0], 10, 64)
			h.say("%s  %-6s  %s  (%s)", time.Unix(t, 0).Format("2006-01-02 15:04"), f[1], f[3], f[2])
		}
	}
	return nil
}

// ---- one restart per unit and problem, until that problem is reported as fixed ----

func (h *Host) restartedBefore(u unit) bool {
	if !h.inRun() || slices.Contains(h.Jobs, u.name) {
		return false
	}
	since := time.Now().Add(-h.Limits.RestartEvery.Duration).Unix()
	for _, l := range sys.Lines(h.file("restarts")) { // time, unit, problem
		f := strings.Split(l, "\t")
		if t, _ := strconv.ParseInt(f[0], 10, 64); len(f) == 3 && t >= since && f[1] == u.name && slices.Contains(h.problems, f[2]) {
			return true
		}
	}
	return false
}

func (h *Host) recordRestart(u unit) error {
	for _, p := range h.problems {
		if err := sys.Append(h.file("restarts"), fmt.Sprintf("%d\t%s\t%s\n", time.Now().Unix(), u.name, p)); err != nil {
			return err
		}
	}
	return nil
}

// runFixed is called by the controller after a run that ended as fixed.
func runFixed(h *Host, _ []string) error {
	var keep []string
	for _, l := range sys.Lines(h.file("restarts")) {
		if f := strings.Split(l, "\t"); len(f) == 3 && !slices.Contains(h.problems, f[2]) {
			keep = append(keep, l)
		}
	}
	return sys.Write(h.file("restarts"), sys.Join(keep), 0o600)
}

// ---- controllers tell the hosts that they are alive, so a standby knows when to take over ----

func beat(h *Host, args []string) error {
	if len(args) != 1 || strings.ContainsAny(args[0][:1], ".-@") {
		return refuse("usage: beat <controller>")
	}
	path := filepath.Join(h.file("controllers"), args[0])
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return sys.Write(path, "", 0o600)
}

func controllers(h *Host, _ []string) error {
	entries, _ := os.ReadDir(h.file("controllers"))
	for _, e := range entries {
		if info, err := e.Info(); err == nil {
			h.say("%s %d", e.Name(), int(time.Since(info.ModTime()).Seconds()))
		}
	}
	return nil
}
