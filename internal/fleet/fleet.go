// Package fleet reads a release of the fleet config: playbooks, and the roles that say which of them a host has.
// A playbook is a folder for one capability: SKILL.md (a Claude Code skill) and the scripts that go with it.
//
//	<dir>/current -> releases/v1.2.3     (switched in one step by whatever installs releases)
//	  roles/<role>.toml                  playbooks = ["coder", ...]
//	  playbooks/<name>/SKILL.md             for the agent, in Claude Code's format
//	  playbooks/<name>/{actions,upgrades,in-use}.d/   for the host
package fleet

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/oaaler/fixus/internal/conf"
)

// Config is [fleet] in fixus.toml and host.toml.
type Config struct {
	Dir   string
	Roles []string
}

type Playbook struct{ Name, Dir string }

var name = regexp.MustCompile(`^[a-z][a-z0-9-]{0,63}$`)

// Load gives the playbooks of the roles in the current release. Without a config, or before the first release, none.
func Load(c Config) ([]Playbook, error) {
	if c.Dir == "" {
		return nil, nil
	}
	root, err := filepath.EvalSymlinks(filepath.Join(c.Dir, "current"))
	if errors.Is(err, fs.ErrNotExist) {
		if _, err := os.Lstat(filepath.Join(c.Dir, "current")); err != nil {
			return nil, nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("fleet: %w", err)
	}
	return read(root, c.Roles)
}

func read(root string, roles []string) ([]Playbook, error) {
	var names []string
	for _, r := range roles {
		var role struct{ Playbooks []string }
		if !name.MatchString(r) {
			return nil, fmt.Errorf("fleet: a role has only a-z, 0-9 and -: %q", r)
		}
		file := filepath.Join(root, "roles", r+".toml")
		if _, err := os.Stat(file); err != nil {
			return nil, fmt.Errorf("fleet: no role %q: %w", r, err)
		}
		if err := conf.Load(file, &role); err != nil {
			return nil, fmt.Errorf("fleet: %w", err)
		}
		names = append(names, role.Playbooks...)
	}
	slices.Sort(names)
	var out []Playbook
	for _, n := range slices.Compact(names) {
		s := Playbook{Name: n, Dir: filepath.Join(root, "playbooks", n)}
		if !name.MatchString(n) {
			return nil, fmt.Errorf("fleet: a playbook has only a-z, 0-9 and -: %q", n)
		}
		if err := s.check(); err != nil {
			return nil, fmt.Errorf("fleet: playbook %s: %w", n, err)
		}
		out = append(out, s)
	}
	return out, nil
}

// check wants the frontmatter Claude Code reads, and no links: they could point outside the release.
func (s Playbook) check() error {
	b, err := os.ReadFile(filepath.Join(s.Dir, "SKILL.md"))
	if err != nil {
		return err
	}
	head, _, ok := bytes.Cut(bytes.TrimPrefix(b, []byte("---\n")), []byte("\n---\n"))
	if !ok || !bytes.HasPrefix(b, []byte("---\n")) {
		return errors.New("SKILL.md has no frontmatter")
	}
	named, described := false, false
	for line := range strings.SplitSeq(string(head), "\n") {
		k, v, _ := strings.Cut(line, ":")
		switch v = strings.TrimSpace(v); k {
		case "name":
			named = v == s.Name
		case "description":
			described = v != ""
		case "allowed-tools", "hooks":
			return fmt.Errorf("SKILL.md may not set %s", k)
		}
	}
	if !named || !described {
		return errors.New("SKILL.md needs name (the folder's) and description")
	}
	return filepath.WalkDir(s.Dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%s is a link", path)
		}
		return err
	})
}

// Lint checks every role and playbook of a folder that isn't installed yet.
func Lint(root string) error {
	files, _ := filepath.Glob(filepath.Join(root, "roles", "*.toml"))
	if len(files) == 0 {
		return errors.New("fleet: no roles")
	}
	var roles []string
	for _, f := range files {
		roles = append(roles, strings.TrimSuffix(filepath.Base(f), ".toml"))
	}
	for _, r := range roles {
		if _, err := read(root, []string{r}); err != nil {
			return err
		}
	}
	dirs, _ := filepath.Glob(filepath.Join(root, "playbooks", "*"))
	for _, d := range dirs {
		if err := (Playbook{Name: filepath.Base(d), Dir: d}).check(); err != nil {
			return fmt.Errorf("fleet: playbook %s: %w", filepath.Base(d), err)
		}
	}
	return nil
}

// Files lists the files of one kind ("actions.d") for a host: those of the playbooks, then those in its own config
// folder. A file from a playbook replaces a local one of the same name.
func Files(playbooks []Playbook, local, kind string) (out []string) {
	seen := map[string]bool{}
	var dirs []string
	for _, s := range playbooks {
		dirs = append(dirs, filepath.Join(s.Dir, kind))
	}
	for i, d := range append(dirs, filepath.Join(local, kind)) {
		files, _ := filepath.Glob(filepath.Join(d, "*"))
		for _, f := range files {
			if info, err := os.Stat(f); err != nil || info.IsDir() || strings.HasSuffix(f, "~") {
				continue
			}
			if i == len(dirs) && seen[filepath.Base(f)] {
				continue
			}
			seen[filepath.Base(f)] = true
			out = append(out, f)
		}
	}
	return out
}

// ForAgent writes the playbooks' instructions, not their scripts, to <project>/.claude/skills.
func ForAgent(playbooks []Playbook, project string) error {
	for _, dir := range []string{project, filepath.Join(project, ".claude"), filepath.Join(project, ".claude", "skills")} {
		if err := errors.Join(os.MkdirAll(dir, 0o755), os.Chmod(dir, 0o755)); err != nil {
			return err
		}
	}
	for _, s := range playbooks {
		dir := filepath.Join(project, ".claude", "skills", s.Name)
		b, err := os.ReadFile(filepath.Join(s.Dir, "SKILL.md"))
		file := filepath.Join(dir, "SKILL.md")
		if err == nil {
			err = errors.Join(os.MkdirAll(dir, 0o755), os.Chmod(dir, 0o755), os.WriteFile(file, b, 0o644), os.Chmod(file, 0o644))
		}
		if err != nil {
			return err
		}
	}
	return nil
}
