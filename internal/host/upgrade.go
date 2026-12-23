package host

import (
	"encoding/base64"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/oaaler/fixus/assets"
	"github.com/oaaler/fixus/internal/conf"
	"github.com/oaaler/fixus/internal/fleet"
	"github.com/oaaler/fixus/internal/sys"
)

// Basic is the Authorization header for a login.
func Basic(user, password string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
}

// recipe finds upgrades.d/<component>.toml (an image) or .sh (anything else).
func (h *Host) recipe(args []string) (string, error) {
	if c := first(args); actionRe.MatchString(c) {
		files := fleet.Files(h.playbooks, h.dir, "upgrades.d")
		for _, ext := range []string{".toml", ".sh"} {
			for _, f := range files {
				if filepath.Base(f) == c+ext {
					return f, nil
				}
			}
		}
	}
	return "", refuse("no upgrade recipe '%s'", first(args))
}
func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// startUpgrade runs it as root in its own systemd unit, so a dropped SSH connection can't stop it half way.
func startUpgrade(h *Host, args []string) error {
	if _, err := h.recipe(args); err != nil {
		return err
	}
	if h.dir != etcDir {
		return refuse("upgrades need the root-owned config in %s", etcDir)
	}
	name, began := jobName(args[0]), time.Now().Add(-time.Second)
	active := func() bool { return exec.Command("systemctl", "is-active", "-q", name).Run() == nil }
	if active() {
		h.say("already running: job %s", args[0])
		return nil
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	exec.Command("sudo", "-n", "systemctl", "reset-failed", name).Run()
	if err := h.show(exec.Command("sudo", append([]string{"-n", "systemd-run", "--unit=" + name, "--collect", "--quiet", self, "__upgrade"}, args...)...)); err != nil {
		return err
	}
	time.Sleep(2 * time.Second)
	if info, err := os.Stat(filepath.Join(logDir, args[0]+".status")); !active() && (err != nil || info.ModTime().Before(began)) {
		return fmt.Errorf("the job stopped right away; see: logs %s", name)
	}
	h.say("started; poll with: job %s (and wait in between)", args[0])
	return nil
}

func job(h *Host, args []string) error {
	if _, err := h.recipe(args); err != nil {
		return err
	}
	state := "never run"
	if l := sys.Lines(filepath.Join(logDir, args[0]+".status")); len(l) > 0 {
		state = l[0]
	}
	if strings.HasPrefix(state, "running") && exec.Command("systemctl", "is-active", "-q", jobName(args[0])).Run() != nil {
		state = "failed: stopped before it finished (" + state + ")"
	}
	h.say("%s", strings.Join(append([]string{"status: " + state}, sys.Last(sys.Lines(filepath.Join(logDir, args[0]+".log")), 25)...), "\n"))
	return nil
}

// ---- the upgrade itself, as root ----

// Recipe is upgrades.d/<component>.toml.
type Recipe struct {
	Image        string
	TagSuffix    string `toml:"tag_suffix"`
	Version      conf.Regexp
	Units        []string                               // quadlets (without .container) or Compose services that use the image
	Compose      string                                 // the Compose file, instead of quadlets
	ReadyURL     string                                 `toml:"ready_url"`
	ReadyCommand string                                 `toml:"ready_command"` // bash; instead of ready_url
	ReadyTimeout conf.Duration                          `toml:"ready_timeout"`
	After        string                                 // bash, as the owner of the services, when it worked
	Database     struct{ Container, User, Name string } // optional: dumped first, restored on a rollback
}

type upgrade struct {
	*Host
	Recipe
	component, version, statusFile string
	log                            io.Writer
}

func (u *upgrade) print(format string, a ...any) {
	fmt.Fprintf(u.log, "[%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
}
func (u *upgrade) status(format string, a ...any) {
	s := fmt.Sprintf(format, a...)
	if err := sys.Write(u.statusFile, s+"\n", 0o644); err != nil {
		u.print("%v", err)
	}
	u.print("%s", s)
}

// Upgrade is "fixus __upgrade <component> [version]".
func Upgrade(args []string) int {
	safePath()
	if os.Getenv("HOME") == "" { // a systemd job has none
		os.Setenv("HOME", "/root")
	}
	if os.Geteuid() != 0 || len(args) < 1 || len(args) > 2 {
		fmt.Fprintln(os.Stderr, "run by root, through the upgrade action")
		return 2
	}
	h, err := Open(false, os.Stdout, os.Stderr)
	var file string
	if err == nil {
		file, err = h.recipe(args)
	}
	if err == nil {
		err = os.MkdirAll(logDir, 0o755)
	}
	var logFile *os.File
	if err == nil {
		logFile, err = os.Create(filepath.Join(logDir, args[0]+".log"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	u := &upgrade{Host: h, component: args[0], log: io.MultiWriter(os.Stdout, logFile), statusFile: filepath.Join(logDir, args[0]+".status")}
	if len(args) == 2 {
		u.version = args[1]
	}
	if h.Upgrade.BackupDir == "" {
		home := h.serviceHome
		if home == "" {
			home = conf.Home()
		}
		h.Upgrade.BackupDir = filepath.Join(home, "backup/pre-upgrade")
	}
	if strings.HasSuffix(file, ".sh") {
		err = u.script(file)
	} else {
		err = u.run(file)
	}
	if err != nil {
		if err != errReported {
			u.status("failed: %v", err)
		}
		return 1
	}
	return 0
}

var errReported = fmt.Errorf("already reported")

func (u *upgrade) script(file string) error {
	if err := u.trusted(file); err != nil {
		return err
	}
	u.status("running %s", u.version)
	c := exec.Command("bash", "-c", assets.Lib+assets.UpgradeLib+`source "$1"; version=$2 component=$3
[[ -z $VERSION_RE || $version =~ $VERSION_RE ]] || die "'$version' doesn't look like a version of $component"
upgrade
`, filepath.Base(file), file, u.version, u.component)
	c.Env = append(u.scriptEnv(), "FIXUS_STATUS="+u.statusFile, "BACKUP_DIR="+u.Upgrade.BackupDir, "REPO="+u.Upgrade.Repo)
	c.Stdout, c.Stderr = u.log, u.log
	if err := c.Run(); err != nil {
		if l := sys.Lines(u.statusFile); len(l) > 0 && !strings.HasPrefix(l[0], "running") {
			return errReported
		}
		return fmt.Errorf("the recipe stopped: %v", err)
	}
	return nil
}

var digits = regexp.MustCompile(`\d+|\D+`)

// newer compares like sort -V does: numbers by value, the rest as text.
func newer(old, new string) bool {
	a, b := digits.FindAllString(old, -1), digits.FindAllString(new, -1)
	for i := range min(len(a), len(b)) {
		x, errX := strconv.Atoi(a[i])
		y, errY := strconv.Atoi(b[i])
		switch {
		case errX == nil && errY == nil && x != y:
			return y > x
		case (errX != nil || errY != nil) && a[i] != b[i]:
			return b[i] > a[i]
		}
	}
	return len(b) > len(a)
}

func (u *upgrade) git(args ...string) (string, error) {
	return sys.Output(u.asUser(append([]string{"git", "-C", u.Upgrade.Repo}, args...)...))
}
func (u *upgrade) shell(command string) error {
	c := u.asUser("bash", "-c", command)
	c.Stdout, c.Stderr = u.log, u.log
	return c.Run()
}
func (u *upgrade) do(c *exec.Cmd) error { c.Stdout, c.Stderr = u.log, u.log; return c.Run() }

func (u *upgrade) ready() bool {
	if u.ReadyCommand == "" {
		_, err := sys.Get(u.ReadyURL, nil, 10*time.Second)
		return err == nil
	}
	c := exec.Command("bash", "-c", u.ReadyCommand)
	c.Env = u.scriptEnv()
	return u.do(c) == nil
}
func (u *upgrade) waitReady() bool {
	for end := time.Now().Add(u.ReadyTimeout.Duration); !u.ready(); {
		left := time.Until(end)
		if left <= 0 {
			return false
		}
		time.Sleep(min(left, 10*time.Second))
	}
	return true
}

func (u *upgrade) run(file string) error {
	u.ReadyTimeout.Duration = 15 * time.Minute
	u.Version = conf.MustRegexp(`^[0-9][0-9.]*$`)
	if err := u.trusted(file); err != nil {
		return err
	}
	if err := conf.Load(file, &u.Recipe); err != nil {
		return err
	}
	if !u.Version.Match(u.version) {
		return fmt.Errorf("'%s' doesn't look like a version of %s", u.version, u.component)
	}
	u.status("running %s", u.version)
	up := u.Upgrade
	if up.Repo == "" || up.Quadlets == "" && u.Compose == "" || up.Deploy == "" && u.Compose == "" || u.Image == "" || len(u.Units) == 0 || u.ReadyURL+u.ReadyCommand == "" {
		return fmt.Errorf("repo, quadlets and deploy (or compose), image, units and ready_url must be set")
	}

	// Where the version is written down, and how to deploy it
	start, files := `Image=()`, []string{}
	compose := func(args ...string) error {
		return u.do(u.engine(append(append([]string{"compose", "-f", u.Compose}, args...), u.Units...)...))
	}
	deploy := func() error { return u.shell(up.Deploy) }
	stop := func() error {
		return u.do(u.asUser(append([]string{"systemctl", "--user", "stop"}, services(u.Units)...)...))
	}
	restart := func() error {
		return u.do(u.asUser(append([]string{"systemctl", "--user", "start"}, services(u.Units)...)...))
	}
	if u.Compose != "" {
		start, files = `[ \t]*(?:- +)?image:[ \t]*(["']?)`, []string{u.Compose}
		if up.Deploy == "" {
			deploy = func() error { return compose("up", "-d") }
		}
		stop, restart = func() error { return compose("stop") }, func() error { return nil }
	} else {
		for _, unit := range u.Units {
			files = append(files, filepath.Join(up.Quadlets, unit+".container"))
		}
	}
	line := regexp.MustCompile(`(?m)^(` + start + `)` + regexp.QuoteMeta(u.Image) + `:([^"'\s]*?)` + regexp.QuoteMeta(u.TagSuffix) + `(["']?[ \t]*)$`)

	if changed, err := u.git(append([]string{"status", "--porcelain", "--"}, files...)...); err != nil {
		return err
	} else if changed != "" {
		return fmt.Errorf("uncommitted changes: %s", changed)
	}
	texts := map[string]string{}
	old := ""
	read := func() error {
		old = ""
		for _, f := range files {
			b, err := os.ReadFile(f)
			m := line.FindStringSubmatch(string(b))
			if err != nil || m == nil {
				return fmt.Errorf("no line with %s in %s (%v)", u.Image, f, err)
			}
			texts[f] = string(b)
			if old == "" {
				old = m[3]
			}
		}
		return nil
	}
	if err := read(); err != nil {
		return err
	}
	if !newer(old, u.version) {
		return fmt.Errorf("%s is not newer than '%s'", u.version, old)
	}
	u.print("%s %s -> %s: pulling", u.component, old, u.version)
	if err := u.do(u.engine("pull", "-q", u.Image+":"+u.version+u.TagSuffix)); err != nil {
		return fmt.Errorf("image not found")
	}
	dump := ""
	if u.Database.Container != "" {
		var err error
		if dump, err = u.dump(); err != nil {
			return fmt.Errorf("database dump failed, nothing changed (%v)", err)
		}
		u.print("dump: %s", dump)
	}

	if _, err := u.git("pull", "-q", "--ff-only"); err != nil {
		return fmt.Errorf("git pull failed, nothing changed (%v)", err)
	}
	before, err := u.git("rev-parse", "HEAD")
	if err != nil {
		return fmt.Errorf("git failed, nothing changed (%v)", err)
	}
	if err := read(); err != nil { // the pull may have changed them
		return err
	}
	change := func() error {
		for f, text := range texts {
			c := u.asUser("tee", f) // keeps the owner
			c.Stdin = strings.NewReader(line.ReplaceAllString(text, "${1}"+strings.ReplaceAll(u.Image+":"+u.version+u.TagSuffix, "$", "$$")+"${4}"))
			if _, err := sys.Output(c); err != nil {
				return err
			}
		}
		if _, err := u.git(append([]string{"commit", "-q", "-m", u.component + ": " + u.version + " (fixus)", "--"}, files...)...); err != nil {
			return err
		}
		_, err := u.git("push", "-q")
		return err
	}
	if err := change(); err != nil {
		u.git("reset", "-q", "--keep", before)
		u.git(append([]string{"checkout", "-q", "--"}, files...)...)
		return fmt.Errorf("repo change failed and undone, nothing deployed (%v)", err)
	}
	commit, err := u.git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if err := deploy(); err != nil {
		u.print("deploying reported: %v", err)
	}
	if u.waitReady() {
		if u.After != "" {
			if err := u.shell(u.After); err != nil {
				u.print("the command after the upgrade reported: %v", err)
			}
		}
		u.status("ok %s -> %s", old, u.version)
		return nil
	}

	u.print("not healthy after %s: rolling back to %s", u.ReadyTimeout, old)
	report := func(what string, err error) {
		if err != nil {
			u.print("%s reported: %v", what, err)
		}
	}
	report("stopping", stop())
	if dump != "" {
		report("restoring the database", u.restore(dump))
	}
	_, err = u.git("pull", "-q", "--ff-only")
	report("git pull", err)
	if _, err = u.git("revert", "--no-edit", commit); err == nil {
		_, err = u.git("push", "-q")
	}
	report("git revert", err)
	report("deploying", deploy())
	report("starting", restart())
	if u.waitReady() {
		u.status("rolled-back to %s (%s never became healthy)", old, u.version)
	} else {
		if dump == "" {
			dump = "none"
		}
		u.status("failed: %s isn't healthy after the rollback either; dump: %s", old, dump)
	}
	return errReported
}

func services(units []string) (out []string) {
	for _, u := range units {
		out = append(out, u+".service")
	}
	return out
}

func (u *upgrade) databaseContainer() (string, error) {
	c, err := u.container(u.Database.Container)
	if err != nil || c == nil {
		return u.Database.Container, err
	}
	return c.name, nil
}

func (u *upgrade) dump() (string, error) {
	dir := u.Upgrade.BackupDir
	name, err := u.databaseContainer()
	if err != nil {
		return "", err
	}
	if _, err := sys.Output(u.asUser("mkdir", "-p", dir)); err != nil {
		return "", err
	}
	u.asUser("find", dir, "-maxdepth", "1", "-name", "*.dump", "-mtime", fmt.Sprintf("+%d", u.Upgrade.BackupDays), "-delete").Run()
	path := filepath.Join(dir, name+"-"+time.Now().Format("20060102-150405")+".dump")
	from := u.engine("exec", name, "pg_dump", "-U", u.Database.User, "-Fc", "--clean", "--if-exists", u.Database.Name)
	to := u.asUser("tee", path)
	pipe, err := from.StdoutPipe()
	if err != nil {
		return "", err
	}
	from.Stderr, to.Stderr, to.Stdin = u.log, u.log, pipe
	if err := to.Start(); err != nil {
		return "", err
	}
	errFrom := from.Start()
	errTo := to.Wait()
	if errFrom == nil {
		errFrom = from.Wait()
	}
	if errFrom != nil || errTo != nil {
		return "", fmt.Errorf("%v %v", errFrom, errTo)
	}
	size, err := sys.Output(u.asUser("stat", "-c", "%s", path))
	if err != nil || size == "0" {
		return "", fmt.Errorf("the dump is empty")
	}
	return path, nil
}

// restore puts the dump into an empty database, so no new tables are left over.
func (u *upgrade) restore(dump string) error {
	name, err := u.databaseContainer()
	if err != nil {
		return err
	}
	d := u.Database
	if err := u.do(u.engine("exec", name, "dropdb", "-U", d.User, "--force", "--if-exists", d.Name)); err != nil {
		return err
	}
	if err := u.do(u.engine("exec", name, "createdb", "-U", d.User, "-O", d.User, d.Name)); err != nil {
		return err
	}
	f, err := os.Open(dump)
	if err != nil {
		return err
	}
	defer f.Close()
	c := u.engine("exec", "-i", name, "pg_restore", "-U", d.User, "-d", d.Name, "--no-owner")
	c.Stdin = f
	return u.do(c)
}

// Install is "sudo fixus install-host": this program, root-owned, and a first config.
func Install() error {
	if os.Geteuid() != 0 {
		return fmt.Errorf("run this with sudo")
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	const lib, link = "/usr/local/lib/fixctl", "/usr/local/sbin/fixctl"
	b, err := os.ReadFile(self)
	if err == nil {
		err = os.MkdirAll(lib, 0o755)
	}
	for _, dir := range []string{"", "actions.d", "in-use.d", "upgrades.d"} {
		if err == nil {
			err = os.MkdirAll(filepath.Join(etcDir, dir), 0o755)
		}
	}
	if err == nil {
		err = sys.Write(lib+"/fixctl", string(b), 0o755)
	}
	if err != nil {
		return err
	}
	os.Remove(link)
	if err := os.Symlink(lib+"/fixctl", link); err != nil {
		return err
	}
	// Keys made before the rename run /usr/local/sbin/fixus-host; keep them working.
	os.Remove("/usr/local/sbin/fixus-host")
	if err := os.Symlink(lib+"/fixctl", "/usr/local/sbin/fixus-host"); err != nil {
		return err
	}
	return WriteConfig(etcDir, os.Getenv("SUDO_USER"))
}

// WriteConfig makes a host.toml in watch mode, unless there is a config already.
func WriteConfig(dir, owner string) error {
	if exists(filepath.Join(dir, "host.toml")) || exists(filepath.Join(dir, "host.conf")) {
		return nil
	}
	text, engine := assets.HostConfig, "podman"
	if v, err := exec.Command("docker", "--version").Output(); err == nil && strings.HasPrefix(string(v), "Docker") {
		engine = "docker"
		text = strings.Replace(text, `engine = "podman"                # or docker`, `engine = "docker"                # or podman`, 1)
	}
	if owner != "" && owner != "root" {
		text = strings.Replace(text, `service_user = ""`, fmt.Sprintf("service_user = %q", owner), 1)
	}
	fmt.Printf("created %s/host.toml (watch mode, %s)\n", dir, engine)
	return sys.Write(filepath.Join(dir, "host.toml"), text, 0o644)
}

// Main is fixctl: the forced command of the SSH key, or a person who is logged in here.
func Main(args []string) int {
	command, remote := os.LookupEnv("SSH_ORIGINAL_COMMAND")
	if remote {
		args = strings.Fields(command)
	}
	if remote || os.Geteuid() == 0 {
		safePath()
	}
	if remote {
		return Answer(args, true, os.Stdout, os.Stderr)
	}
	return Run(args, os.Stdout, os.Stderr)
}
