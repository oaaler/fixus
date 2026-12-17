package controller

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/oaaler/fixus/assets"
	"github.com/oaaler/fixus/internal/conf"
	"github.com/oaaler/fixus/internal/host"
	"github.com/oaaler/fixus/internal/sys"
)

// Migrate turns the config of the bash version (0.3 and older) into TOML. The old files stay.

type oldConfig struct {
	text      map[string]string
	list      map[string][]string
	table     map[string]map[string]string
	functions []string
}

func readOld(file string) (*oldConfig, error) {
	out, err := exec.Command("bash", "-c", assets.MigrateLib, "migrate", file).Output()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	o := &oldConfig{map[string]string{}, map[string][]string{}, map[string]map[string]string{}, nil}
	f := strings.Split(string(out), "\x00")
	for i := 0; i+3 < len(f); i += 4 {
		name, key, value := f[i+1], f[i+2], f[i+3]
		switch f[i] {
		case "text":
			o.text[name] = value
		case "list":
			o.list[name] = append(o.list[name], value)
		case "map":
			if o.table[name] == nil {
				o.table[name] = map[string]string{}
			}
			o.table[name][key] = value
		case "function":
			o.functions = append(o.functions, name)
		}
	}
	return o, nil
}

var bare = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func quote(s string) string {
	if strings.ContainsAny(s, "\\\"") && !strings.ContainsAny(s, "'\n") {
		return "'" + s + "'"
	}
	return strconv.Quote(s)
}
func quoteAll(l []string) string {
	q := make([]string, len(l))
	for i, s := range l {
		q[i] = quote(s)
	}
	return "[" + strings.Join(q, ", ") + "]"
}
func key(s string) string {
	if bare.MatchString(s) {
		return s
	}
	return quote(s)
}

type writer struct {
	strings.Builder
	old  *oldConfig
	done map[string]bool
}

func (w *writer) set(name, value string) { fmt.Fprintf(w, "%s = %s\n", name, value) }
func (w *writer) text(old, name string) {
	w.done[old] = true
	if v, ok := w.old.text[old]; ok && v != "" {
		w.set(name, quote(v))
	}
}
func (w *writer) yes(old, name string) {
	w.done[old] = true
	if v, ok := w.old.text[old]; ok {
		w.set(name, strconv.FormatBool(v == "yes"))
	}
}
func (w *writer) int(old, name string) {
	w.done[old] = true
	if v := w.old.text[old]; v != "" {
		w.set(name, fmt.Sprint(number(v)))
	}
}
func (w *writer) seconds(old, name string) {
	w.done[old] = true
	if v := w.old.text[old]; v != "" {
		w.set(name, quote(v+"s"))
	}
}
func (w *writer) list(old, name string) {
	w.done[old] = true
	if v := w.old.list[old]; len(v) > 0 {
		w.set(name, quoteAll(v))
	}
}
func (w *writer) section(name string, fill func()) {
	before := w.Len()
	fmt.Fprintf(w, "\n[%s]\n", name)
	empty := w.Len()
	if fill(); w.Len() == empty {
		s := w.String()[:before]
		w.Reset()
		w.WriteString(s)
	}
}
func (w *writer) table(old, name string) {
	w.done[old] = true
	w.section(name, func() {
		for _, k := range slices.Sorted(maps.Keys(w.old.table[old])) {
			w.set(key(k), quote(w.old.table[old][k]))
		}
	})
}

// rest goes to [env], for scripts that use it. Lower case names were only helpers in the config itself.
func (w *writer) rest() {
	w.section("env", func() {
		for _, k := range slices.Sorted(maps.Keys(w.old.text)) {
			if !w.done[k] && strings.ToUpper(k) == k {
				w.set(k, quote(w.old.text[k]))
			}
		}
	})
	for _, m := range [][]string{slices.Sorted(maps.Keys(w.old.list)), slices.Sorted(maps.Keys(w.old.table))} {
		for _, k := range m {
			if !w.done[k] && strings.ToUpper(k) == k {
				fmt.Printf("  not converted: %s (put it in the script that uses it)\n", k)
			}
		}
	}
}

func controllerTOML(o *oldConfig) string {
	w := &writer{old: o, done: map[string]bool{}}
	w.text("MONITOR", "monitor")
	for _, u := range []string{"GATUS_URL", "KUMA_URL", "ALERTMANAGER_URL"} {
		w.text(u, "monitor_url")
	}
	w.text("NOTIFIER", "notifier")
	w.text("NTFY_URL", "notifier_url")
	w.text("HEARTBEAT", "heartbeat")
	w.text("SECRETS", "secrets")
	w.yes("ALLOW_PLAIN_SECRETS", "plain_secrets")
	w.text("RUNBOOK", "runbook")
	w.text("NOTES", "notes")
	w.text("SSH_KEY", "ssh_key")
	w.text("KNOWN_HOSTS", "known_hosts")
	w.list("WEB_DOMAINS", "web_domains")
	w.text("SKIP_CHECKS", "skip_checks")
	w.text("SLOW_CHECKS", "slow_checks")
	w.table("HOSTS", "hosts")
	w.table("KNOWN_FIXES", "known_fixes")
	w.section("claude", func() {
		w.text("MODEL", "model")
		w.int("MAX_TURNS", "max_turns")
		w.text("TIME_LIMIT", "time_limit")
	})
	w.section("limits", func() {
		w.int("MAX_RUNS_PER_HOUR", "runs_per_hour")
		w.int("MAX_PARALLEL", "parallel")
		w.seconds("RETRY_AFTER", "retry_after")
		w.seconds("SLOW_RETRY_AFTER", "slow_retry_after")
	})
	w.section("metrics", func() {
		w.text("METRICS_FILE", "file")
		w.text("METRICS_OTLP", "otlp")
	})
	w.section("standby", func() {
		w.text("CONTROLLER", "name")
		w.list("BEAT_TO", "beat_to")
		w.text("STANDBY_FOR", "for")
		w.seconds("STANDBY_AFTER", "after")
	})
	w.rest()
	return w.String()
}

func hostTOML(o *oldConfig) string {
	w := &writer{old: o, done: map[string]bool{}}
	w.text("MODE", "mode")
	w.text("ENGINE", "engine")
	w.text("SERVICE_USER", "service_user")
	w.yes("ALLOW_QUADLETS", "quadlets")
	w.yes("ALLOW_COMPOSE", "compose")
	w.list("CONTAINERS", "containers")
	w.list("USER_UNITS", "user_units")
	w.list("SYSTEM_UNITS", "system_units")
	w.list("NO_RESTART_LIMIT", "jobs")
	w.text("NO_RESTART", "never")
	w.list("ACTIONS", "actions")
	w.yes("LOG_WITH_SUDO", "log_with_sudo")
	w.section("limits", func() {
		w.int("MAX_CHANGES_PER_HOUR", "changes_per_hour")
		w.seconds("RESTART_LIMIT", "restart_every")
	})
	w.table("ALIASES", "aliases")
	w.table("HEALTH", "health")
	w.table("RELOAD", "reload")
	w.table("IN_USE", "in_use")
	w.section("jellyfin", func() { w.text("JELLYFIN_MEDIA", "media") })
	w.section("stash", func() { w.text("STASH_CONFIG", "config") })
	w.section("nzbget", func() { w.text("NZBGET_CONFIG", "config"); w.list("NZBGET_READ", "read") })
	w.done["ARR"] = true
	for _, app := range slices.Sorted(maps.Keys(o.table["ARR"])) {
		if f := strings.Fields(o.table["ARR"][app]); len(f) == 2 {
			w.section("arr."+app, func() { w.set("url", quote(f[0])); w.set("config", quote(f[1])) })
		}
	}
	w.section("restic", func() { w.text("RESTIC_SECRETS", "secrets"); w.text("RESTIC_UNIT", "unit") })
	w.section("upgrade", func() {
		w.text("REPO", "repo")
		w.text("QUADLETS", "quadlets")
		w.text("DEPLOY", "deploy")
		w.text("BACKUP_DIR", "backup_dir")
		w.int("BACKUP_DAYS", "backup_days")
	})
	w.rest()
	return w.String()
}

// recipeTOML converts an upgrade of an image. ok is false when the recipe has functions of its own.
func recipeTOML(o *oldConfig) (text string, ok bool) {
	w := &writer{old: o, done: map[string]bool{}}
	w.text("IMAGE", "image")
	w.text("TAG_SUFFIX", "tag_suffix")
	w.text("VERSION_RE", "version")
	w.list("UNITS", "units")
	w.text("COMPOSE", "compose")
	w.text("READY_URL", "ready_url")
	w.seconds("READY_TIMEOUT", "ready_timeout")
	if db := o.list["DB"]; len(db) == 3 {
		w.section("database", func() {
			w.set("container", quote(db[0]))
			w.set("user", quote(db[1]))
			w.set("name", quote(db[2]))
		})
	}
	return w.String(), !slices.ContainsFunc(o.functions, func(f string) bool { return f == "upgrade" || f == "ready" })
}

func Migrate(dir string) error {
	did := false
	write := func(from, to string, convert func(*oldConfig) string, into any) error {
		old := filepath.Join(dir, from)
		if _, err := os.Stat(old); err != nil {
			return nil
		}
		file := filepath.Join(dir, to)
		if _, err := os.Stat(file); err == nil {
			return fmt.Errorf("%s exists already", file)
		}
		fmt.Printf("%s -> %s\n", old, file)
		o, err := readOld(old)
		if err != nil {
			return err
		}
		did = true
		text := "# Converted from " + from + " by fixus migrate. Every setting is in the examples and docs of fixus.\n" + convert(o)
		if err := sys.Write(file, text, 0o644); err != nil {
			return err
		}
		return conf.Load(file, into)
	}
	err := errors.Join(write("fixus.conf", configFile, controllerTOML, &Config{}), write("host.conf", "host.toml", hostTOML, &host.Config{}))
	recipes, _ := filepath.Glob(filepath.Join(dir, "upgrades.d", "*.sh"))
	for _, file := range recipes {
		o, e := readOld(file)
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		if o.text["IMAGE"] == "" {
			continue // upgrade() of its own still works
		}
		text, ok := recipeTOML(o)
		to := strings.TrimSuffix(file, ".sh") + ".toml"
		if !ok {
			fmt.Printf("%s: has functions of its own. Put ready() into ready_command and what follows upgrade_image into after, in %s\n", file, to)
			text = "# TODO: ready_command or after, see " + filepath.Base(file) + "\n" + text
		} else {
			fmt.Printf("%s -> %s\n", file, to)
		}
		did, err = true, errors.Join(err, sys.Write(to, text, 0o644))
	}
	if err == nil && !did {
		fmt.Println("nothing to convert in " + dir)
	} else if err == nil {
		fmt.Println("The old files are still there; fixus doesn't read them any more.")
	}
	return err
}
