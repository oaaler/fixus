package host

// Who may use the socket. The file permission lets in everything that runs as the same account, and that is more
// than the one container that should. So the host asks the kernel who is calling (uid, and which systemd unit
// the process belongs to), refuses anyone else, writes it down, and goes read-only until a person says "rearm".

import (
	"fmt"
	"os"
	"os/user"
	"strconv"
	"strings"
	"time"

	"github.com/oaaler/fixus/internal/sys"
)

// CheckCaller returns nil for the caller that host.toml names (or any, when nothing is named, as before),
// and a refusal for the others, after it locked the host.
func CheckCaller(rooted bool, pid, uid int) error {
	h, err := Open(rooted, nil, nil)
	if err != nil {
		return err
	}
	if why := h.callerProblem(pid, uid); why != "" {
		h.lockAgainst(fmt.Sprintf("pid=%d uid=%d %s", pid, uid, why))
		return refuse("unknown caller on the socket (%s). This host is read-only until a person runs 'fixctl rearm' on it.", why)
	}
	return nil
}

func (h *Host) callerProblem(pid, uid int) string {
	want := os.Geteuid()
	if h.Socket.User != "" {
		u, err := user.Lookup(h.Socket.User)
		if err != nil {
			return "socket user " + h.Socket.User + " is unknown"
		}
		want, _ = strconv.Atoi(u.Uid)
	}
	if uid != want {
		return fmt.Sprintf("wrong account (wanted %d)", want)
	}
	if h.Socket.Unit == "" {
		return ""
	}
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return "can't tell which unit it belongs to"
	}
	cgroup := strings.TrimSpace(string(b))
	for _, part := range strings.FieldsFunc(cgroup, func(r rune) bool { return r == '/' || r == '\n' || r == ':' }) {
		if part == h.Socket.Unit {
			return ""
		}
	}
	return "not in " + h.Socket.Unit + ", but in " + cgroup
}

func (h *Host) lockFile() string { return h.file("locked") }

func (h *Host) lockAgainst(detail string) {
	if os.MkdirAll(h.state, 0o700) != nil {
		return
	}
	if sys.Write(h.lockFile(), fmt.Sprintf("%d\t%s\n", time.Now().Unix(), detail), 0o600) != nil {
		return
	}
	line := fmt.Sprintf("%d\tcaller\trefused\t%s", time.Now().Unix(), detail)
	sys.Write(h.file("audit"), sys.Join(sys.Last(append(sys.Lines(h.file("audit")), line), 1000)), 0o600)
	fmt.Fprintln(os.Stderr, "fixctl: unknown caller on the socket:", detail)
}

// locked says why this host only reads, or "".
func (h *Host) locked() string {
	l := sys.Lines(h.lockFile())
	if len(l) == 0 {
		return ""
	}
	t, rest, _ := strings.Cut(l[0], "\t")
	n, _ := strconv.ParseInt(t, 10, 64)
	return fmt.Sprintf("%s at %s", rest, time.Unix(n, 0).Format("2006-01-02 15:04"))
}

func rearm(h *Host, _ []string) error {
	if h.outside {
		return refuse("only a person who is logged in on this machine can rearm")
	}
	if h.locked() == "" {
		h.say("not locked")
		return nil
	}
	h.say("was locked: %s", h.locked())
	return os.Remove(h.lockFile())
}

// mayRead: what the agent may read logs of. Everything that fixus may touch, the kernel, and what host.toml adds.
func (h *Host) mayRead(name string) error {
	if !h.outside || h.LogsAny || name == "kernel" {
		return nil
	}
	u, err := h.lookup(name)
	if err != nil {
		return err
	}
	for _, n := range h.LogUnits {
		if n == u.name {
			return nil
		}
	}
	if !h.allowed(u) {
		return refuse("%s is not a unit fixus may read (see 'units')", u.name)
	}
	return nil
}

// busy: how many calls came in over the socket in the last minute, which no run needs more than 60 of.
func (h *Host) busy() error {
	now, n := time.Now().Unix(), 0
	keep := []string{strconv.FormatInt(now, 10)}
	for _, l := range sys.Lines(h.file("calls")) {
		if t, _ := strconv.ParseInt(l, 10, 64); t > now-60 {
			keep = append(keep, l)
			n++
		}
	}
	if n >= h.Limits.CallsPerMinute {
		return refuse("more than %d calls in a minute; slow down", h.Limits.CallsPerMinute)
	}
	return sys.Write(h.file("calls"), sys.Join(keep), 0o600)
}
