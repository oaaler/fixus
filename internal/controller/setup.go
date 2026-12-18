package controller

import (
	"bufio"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/term"

	"github.com/oaaler/fixus/assets"
	"github.com/oaaler/fixus/internal/conf"
	"github.com/oaaler/fixus/internal/host"
	"github.com/oaaler/fixus/internal/secrets"
	"github.com/oaaler/fixus/internal/sys"
)

var stdin = bufio.NewReader(os.Stdin)

func ask(question, fallback string) string {
	if fallback != "" {
		question += " [" + fallback + "]"
	}
	fmt.Print(question + ": ")
	line, _ := stdin.ReadString('\n')
	return pick(strings.TrimSpace(line), fallback)
}

func askSecret(f secrets.File, key, question string) error {
	fmt.Print(question + " (empty to skip): ")
	var value string
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		b, err := term.ReadPassword(fd)
		if err != nil {
			return err
		}
		value = string(b)
	} else {
		value, _ = stdin.ReadString('\n')
	}
	fmt.Println()
	if value = strings.TrimSpace(value); value == "" {
		return nil
	}
	return f.Save(key, value)
}

func address(s string) (string, error) {
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" || strings.ContainsAny(s, " \"\\") {
		return "", errors.New("that isn't an address")
	}
	return strings.TrimRight(s, "/"), nil
}

// initialize is "fixus init".
func initialize() error {
	dir := conf.Dir()
	file := filepath.Join(dir, configFile)
	for _, f := range []string{configFile, "fixus.conf"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err == nil {
			return fmt.Errorf("%s exists already. Edit it, or remove it to start over. Another machine: fixus host add", filepath.Join(dir, f))
		}
	}
	for _, d := range []string{"actions.d", "in-use.d"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			return err
		}
	}
	store := secrets.File{Path: filepath.Join(dir, "secrets.env")}
	kind := ask("Monitoring (gatus, uptime-kuma, alertmanager)", "gatus")
	if monitors[kind] == "" {
		return fmt.Errorf("for your own monitor, copy examples/fixus.toml to %s", file)
	}
	if kind == "uptime-kuma" {
		if err := askSecret(store, "KUMA_API_KEY", "Uptime Kuma API key"); err != nil {
			return err
		}
	}
	where, err := address(ask("Its address", monitors[kind]))
	if err != nil {
		return err
	}
	c := &Controller{dir: dir}
	c.Monitor, c.MonitorURL, c.Secrets = kind, where, store.Path
	if all, err := c.checks(true); err != nil {
		fmt.Println("  No answer there. Saved anyway; check it with: fixus monitor")
	} else {
		fmt.Printf("  It answers: %d checks.\n", len(all))
	}
	notifier, topic := ask("Notifications (stdout, pushover, ntfy)", "stdout"), ""
	if !slices.Contains(notifiers, notifier) {
		return fmt.Errorf("for your own notifier, copy examples/fixus.toml to %s", file)
	}
	switch notifier {
	case "pushover":
		if err := askSecret(store, "PUSHOVER_APP_TOKEN", "Pushover app token"); err != nil {
			return err
		}
		if err := askSecret(store, "PUSHOVER_USER_KEY", "Pushover user key"); err != nil {
			return err
		}
	case "ntfy":
		t, err := address(ask("ntfy topic address", ""))
		if err != nil {
			return err
		}
		topic = fmt.Sprintf("notifier_url = %q\n", t)
	}
	if err := askSecret(store, "CLAUDE_CODE_OAUTH_TOKEN", "Claude Code token from 'claude setup-token', or empty to use your own login"); err != nil {
		return err
	}
	text := fmt.Sprintf(`# Every setting is in examples/fixus.toml.
monitor = %q
monitor_url = %q
notifier = %q
%sweb_domains = ["github.com"]      # sites fixus may read, such as release notes

[hosts]
home = "local"
`, kind, where, notifier, topic)
	units := filepath.Join(filepath.Dir(dir), "systemd/user")
	err = errors.Join(sys.Write(file, text, 0o644), host.WriteConfig(dir, ""), missing(filepath.Join(dir, "runbook.md"), assets.Runbook),
		os.MkdirAll(units, 0o755), missing(filepath.Join(units, "fixus.service"), assets.Service), missing(filepath.Join(units, "fixus.timer"), assets.Timer))
	if err != nil {
		return err
	}
	exec.Command("systemctl", "--user", "daemon-reload").Run()
	fmt.Printf("\nWrote %s. On this machine fixus may restart:\n", file)
	host.Run([]string{"units"}, os.Stdout, os.Stderr)
	fmt.Printf(`
It starts in watch mode: fixus only tells you what it would do. Change mode in %[1]s/host.toml
when you trust it. What you would do yourself goes in %[1]s/runbook.md.

  fixus doctor
  fixus run --dry-run --fake "Media / Jellyfin: status 502"
  systemctl --user enable --now fixus.timer
`, dir)
	return nil
}

func missing(path, text string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	}
	return sys.Write(path, text, 0o644)
}

var (
	destination = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_.@-]*?)(?::([0-9]+))?$`)
	machines    = map[string]string{"x86_64": "amd64", "aarch64": "arm64"}
)

// addHost is "fixus host add". Doing it again updates fixus there.
// from: the one address this machine's key may log in from (the "from=" of authorized_keys); empty for any.
func addHost(name, dest, from string) error {
	if from != "" && !regexp.MustCompile(`^[0-9a-fA-F.:/*]+$`).MatchString(from) {
		return errors.New("--from takes an address such as 100.81.200.31, or a range such as 100.64.0.0/10")
	}
	if !hostName.MatchString(name) {
		return errors.New("a host name has only a-z, 0-9 and -")
	}
	if slices.Contains(commands, name) {
		return fmt.Errorf("'%s' is a fixus command, pick another name", name)
	}
	m := destination.FindStringSubmatch(dest)
	if m == nil {
		return errors.New("usage: fixus host add <name> <user@host[:port]>")
	}
	c, err := open()
	if err != nil {
		return err
	}
	if c.SSHKey != "" {
		return errors.New("fixus.toml sets ssh_key; remove that so every host gets its own key")
	}
	if err := os.MkdirAll(c.runtime, 0o700); err != nil {
		return err
	}
	options := []string{"-o", "ControlMaster=auto", "-o", "ControlPath=" + c.runtime + "/cm-%C", "-o", "ControlPersist=60"}
	if m[2] != "" {
		options = append(options, "-p", m[2])
	}
	ssh := func(args ...string) *exec.Cmd {
		s := exec.Command("ssh", append(slices.Clone(options), args...)...)
		s.Stderr = os.Stderr
		return s
	}
	defer func() { exec.Command("ssh", append(slices.Clone(options), "-O", "exit", m[1])...).Run() }()
	// Your own SSH settings may have an alias; fixus itself doesn't read them.
	out, err := sys.Output(exec.Command("ssh", append(slices.Clone(options), "-G", m[1])...))
	if err != nil {
		return err
	}
	set := map[string]string{}
	for _, l := range sys.Split(out) {
		if k, v, ok := strings.Cut(l, " "); ok && set[k] == "" {
			set[k] = v
		}
	}
	target := set["user"] + "@" + set["hostname"] + ":" + set["port"]
	if known := c.Hosts[name]; known != "" && known != target {
		return fmt.Errorf("%s is already %s", name, known)
	}

	fmt.Printf("1. Connecting to %s with your own SSH login\n", target)
	s := ssh(m[1], "uname -m")
	s.Stdin = os.Stdin
	b, err := s.Output()
	if err != nil {
		return fmt.Errorf("can't log in: %w", err)
	}
	fmt.Println("2. Installing fixctl there, owned by root (sudo may ask for your password)")
	program, err := programFor(machines[strings.TrimSpace(string(b))])
	if err != nil {
		return err
	}
	defer program.Close()
	s = ssh(m[1], `umask 077; d=$(mktemp -d) && cat > "$d/fixus" && chmod 755 "$d/fixus" && echo "$d"`)
	s.Stdin = program
	b, err = s.Output()
	tmp := strings.TrimSpace(string(b))
	if err != nil || !regexp.MustCompile(`^/[A-Za-z0-9/._-]+$`).MatchString(tmp) {
		return fmt.Errorf("copying failed: %v", err)
	}
	s = ssh("-t", m[1], fmt.Sprintf("sudo %[1]s/fixus install-host; r=$?; rm -rf %[1]s; exit $r", tmp))
	s.Stdin, s.Stdout = os.Stdin, os.Stdout
	if err := s.Run(); err != nil {
		return fmt.Errorf("installing failed: %w", err)
	}
	if c.Hosts[name] != "" && c.on(name, "", nothing{}, nothing{}, "help") == 0 {
		fmt.Printf("%s is up to date\n", name)
		return nil
	}

	fmt.Println("3. Making a key that can run only fixctl")
	tmpKey, err := os.MkdirTemp(c.runtime, "key-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpKey)
	if _, err := sys.Output(exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "fixus-"+name, "-f", tmpKey+"/key")); err != nil {
		return err
	}
	private, err1 := os.ReadFile(tmpKey + "/key")
	public, err2 := os.ReadFile(tmpKey + "/key.pub")
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	if err := c.secretsFile().Save(keyName(name), base64.StdEncoding.EncodeToString(private)); err != nil {
		return fmt.Errorf("can't save the key in %s: %w", c.Secrets, err)
	}
	os.Remove(c.keyFile(name))
	// Only adds a line. The first echo is for a file that doesn't end with a newline.
	s = ssh(m[1], `umask 077; mkdir -p ~/.ssh; f=~/.ssh/authorized_keys; [ ! -s $f ] || [ -z "$(tail -c1 $f)" ] || echo >> $f; cat >> $f`)
	keyOptions := `restrict,command="/usr/local/sbin/fixctl"`
	if from != "" {
		keyOptions = `from="` + from + `",` + keyOptions
	}
	s.Stdin = strings.NewReader(keyOptions + " " + string(public))
	if err := s.Run(); err != nil {
		return fmt.Errorf("adding the key failed: %w", err)
	}
	if c.Hosts[name] == "" {
		file := filepath.Join(c.dir, configFile)
		text, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if err := writeThrough(file, addToTable(string(text), "hosts", fmt.Sprintf("%s = %q", name, target)), 0o644); err != nil {
			return err
		}
	}
	fmt.Println("4. Trying it")
	if c, err = open(); err != nil {
		return err
	}
	if c.on(name, "", os.Stdout, os.Stderr, "units") != 0 {
		return fmt.Errorf("%s doesn't answer yet. See docs/remote-host.md", name)
	}
	fmt.Printf(`
%[1]s works, and fixus may read everything there. A new host is in watch mode: to let it fix things,
set mode = "act" (or "ask") in /etc/fixus/host.toml on %[1]s. The list above is what it could restart.
`, name)
	return nil
}
