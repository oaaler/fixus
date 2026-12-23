package controller

// In the container image the agent is boxed: another user (FIXUS_AGENT_UID) that can't read fixus's files, with no
// network except two sockets. One runs fixus commands for it, the other is a proxy to the few sites it needs.

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/oaaler/fixus/internal/fleet"
	"github.com/oaaler/fixus/internal/wire"
)

const (
	boxEnv       = "FIXUS_AGENT_UID"
	capNetAdmin  = 12
	ambient      = 47 // PR_CAP_AMBIENT
	ambientClear = 4
	noNewPrivs   = 38
)

func boxed() bool { return os.Getenv(boxEnv) != "" }

// box changes cmd so that it runs in the box. It must be closed after the run.
func (c *Controller) box(cmd *exec.Cmd, work string, domains []string, playbooks []fleet.Playbook) (close func(), err error) {
	uid, err := strconv.Atoi(os.Getenv(boxEnv))
	if err != nil || uid < 1 {
		return nil, fmt.Errorf("%s must be the number of a user that isn't root", boxEnv)
	}
	if os.Geteuid() != 0 {
		return nil, errors.New("the agent can only run as another user when fixus is root in its container")
	}
	for _, f := range []string{c.Secrets, c.SSHKey} {
		if info, err := os.Stat(f); f != "" && err == nil && info.Mode().Perm()&0o007 != 0 {
			return nil, fmt.Errorf("%s can be read by the agent: take away the permissions for others (mode 0600 or 0400)", f)
		}
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "fixus-agent-")
	if err != nil {
		return nil, err
	}
	var open []net.Listener
	close = func() {
		for _, l := range open {
			l.Close()
		}
		os.RemoveAll(dir)
	}
	listen := func(name string, answer func(net.Conn)) error {
		path := filepath.Join(dir, name)
		l, err := net.Listen("unix", path)
		if err != nil {
			return err
		}
		open = append(open, l)
		go func() {
			for {
				conn, err := l.Accept()
				if err != nil {
					return
				}
				go answer(conn)
			}
		}()
		return errors.Join(os.Chmod(path, 0o600), os.Chown(path, uid, uid)) // in this order: root may have no power over files of others
	}
	home := filepath.Join(dir, "home")
	err = errors.Join(os.Chmod(dir, 0o711), os.Mkdir(home, 0o700), os.Chown(home, uid, uid),
		listen("fixus", func(conn net.Conn) {
			wire.Answer(conn, func(a []string, o, e io.Writer) int { return inRun(self, work, a, o, e) })
		}),
		listen("web", func(conn net.Conn) { proxy(conn, domains) }))
	if err != nil {
		close()
		return nil, err
	}
	path := cmd.Path
	cmd.Path, cmd.Args = self, append([]string{self, "__agent", path}, cmd.Args[1:]...)
	cmd.Dir = home
	if len(playbooks) > 0 { // root's folder: the agent reads the playbooks and can't change them
		cmd.Dir = filepath.Join(dir, "project")
		if err := fleet.ForAgent(playbooks, cmd.Dir); err != nil {
			close()
			return nil, err
		}
	}
	cmd.Env = slices.DeleteFunc(cmd.Env, func(v string) bool {
		return strings.HasPrefix(v, "HOME=") || strings.HasPrefix(v, "PATH=") || strings.HasPrefix(v, "XDG_") || strings.HasPrefix(v, "FIXUS_")
	})
	cmd.Env = append(cmd.Env, "HOME="+home, "PATH="+os.Getenv("PATH"), "FIXUS_SOCKET="+filepath.Join(dir, "fixus"), "FIXUS_WEB="+filepath.Join(dir, "web"),
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1")
	ids := []syscall.SysProcIDMap{{ContainerID: uid, HostID: uid, Size: 1}}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:                 syscall.CLONE_NEWUSER | syscall.CLONE_NEWNET | syscall.CLONE_NEWPID | syscall.CLONE_NEWIPC,
		UidMappings:                ids,
		GidMappings:                ids,
		GidMappingsEnableSetgroups: true, // to drop root's groups
		Credential:                 &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid)},
		AmbientCaps:                []uintptr{capNetAdmin}, // only over its own empty network, and only until lo is up
	}
	return close, nil
}

// inRun runs a command for the agent the way it would run it without a box.
func inRun(self, work string, args []string, out, errOut io.Writer) int {
	cmd := exec.Command(self, args...)
	cmd.Env = append(os.Environ(), "FIXUS_INSIDE_RUN="+work)
	cmd.Stdout, cmd.Stderr = out, errOut
	if err := cmd.Run(); cmd.ProcessState == nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	return max(cmd.ProcessState.ExitCode(), 0)
}

// proxy passes one connection on to port 443 of a site in the list. TLS stays between the agent and the site.
func proxy(conn net.Conn, domains []string) {
	defer conn.Close()
	conn.SetReadDeadline(time.Now().Add(30 * time.Second))
	in := bufio.NewReader(conn)
	r, err := http.ReadRequest(in)
	if err != nil {
		return
	}
	host, port, _ := net.SplitHostPort(r.Host)
	if r.Method != http.MethodConnect || port != "443" || !slices.Contains(domains, strings.ToLower(host)) {
		fmt.Fprintf(os.Stderr, "the agent may not reach %q\n", r.Host)
		fmt.Fprint(conn, "HTTP/1.1 403 Forbidden\r\nContent-Length: 0\r\n\r\n")
		return
	}
	site, err := net.DialTimeout("tcp", r.Host, 20*time.Second)
	if err != nil {
		fmt.Fprint(conn, "HTTP/1.1 502 Bad Gateway\r\nContent-Length: 0\r\n\r\n")
		return
	}
	conn.SetReadDeadline(time.Time{})
	fmt.Fprint(conn, "HTTP/1.1 200 OK\r\n\r\n")
	join(conn, in, site)
}

// join passes bytes both ways. When one side has sent everything, the other may still finish its answer.
func join(a net.Conn, fromA io.Reader, b net.Conn) {
	done := make(chan struct{}, 2)
	pass := func(to net.Conn, from io.Reader) {
		io.Copy(to, from)
		if half, ok := to.(interface{ CloseWrite() error }); ok {
			half.CloseWrite()
		}
		done <- struct{}{}
	}
	go pass(b, fromA)
	go pass(a, b)
	<-done
	end := time.Now().Add(time.Minute)
	a.SetReadDeadline(end)
	b.SetReadDeadline(end)
	<-done
	a.Close()
	b.Close()
}

// Boxed is the first process in the box. It connects the proxy to a port, gives up its last privilege and starts
// the agent. Only process 1 may do this, or the agent could use it to run anything.
func Boxed(args []string) int {
	if err := loopback(); err != nil {
		fmt.Fprintln(os.Stderr, "can't switch on the network in the box:", err)
		return 1
	}
	for _, a := range [][3]uintptr{{ambient, ambientClear, 0}, {noNewPrivs, 1, 0}} {
		if _, _, e := syscall.AllThreadsSyscall6(syscall.SYS_PRCTL, a[0], a[1], a[2], 0, 0, 0); e != 0 {
			fmt.Fprintln(os.Stderr, "can't give up privileges:", e)
			return 1
		}
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	web := os.Getenv("FIXUS_WEB")
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				out, err := net.Dial("unix", web)
				if err != nil {
					conn.Close()
					return
				}
				join(conn, conn, out)
			}()
		}
	}()
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	at := "http://" + l.Addr().String()
	cmd.Env = append(os.Environ(), "HTTPS_PROXY="+at, "https_proxy="+at)
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGTERM, syscall.SIGINT)
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	go func() {
		for s := range stop {
			cmd.Process.Signal(s)
		}
	}()
	cmd.Wait()
	return max(cmd.ProcessState.ExitCode(), 0)
}

func loopback() error {
	s, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM, 0)
	if err != nil {
		return err
	}
	defer syscall.Close(s)
	var req struct {
		name  [syscall.IFNAMSIZ]byte
		flags uint16
		_     [22]byte
	}
	copy(req.name[:], "lo")
	req.flags = syscall.IFF_UP | syscall.IFF_RUNNING
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(s), syscall.SIOCSIFFLAGS, uintptr(unsafe.Pointer(&req)))
	runtime.KeepAlive(&req)
	if e != 0 {
		return e
	}
	return nil
}

// tryBox runs "fixus version" in the box, which needs the user, the namespaces and the socket to work.
func (c *Controller) tryBox() error {
	cmd := exec.Command("fixus", "version")
	if cmd.Err != nil {
		return cmd.Err
	}
	done, err := c.box(cmd, "doctor", nil, nil)
	if err != nil {
		return err
	}
	defer done()
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w %s(the container must allow user namespaces, which gVisor does)", err, b)
	}
	return nil
}
