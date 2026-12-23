package fleet

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	c := Config{Dir: dir, Roles: []string{"vps"}}
	if s, err := Load(c); err != nil || s != nil {
		t.Fatalf("before the first release: %v %v", s, err)
	}
	r := filepath.Join(dir, "releases", "v1")
	write(t, r+"/roles/vps.toml", `playbooks = ["coder"]`)
	write(t, r+"/playbooks/coder/SKILL.md", "---\nname: coder\ndescription: x\n---\nbody\n")
	write(t, r+"/playbooks/coder/actions.d/a.sh", "")
	os.Symlink("releases/v1", filepath.Join(dir, "current"))
	s, err := Load(c)
	if err != nil || len(s) != 1 || Lint(r) != nil {
		t.Fatal(s, err, Lint(r))
	}
	local := t.TempDir()
	write(t, local+"/actions.d/a.sh", "")
	write(t, local+"/actions.d/b.sh", "")
	if f := Files(s, local, "actions.d"); len(f) != 2 || filepath.Dir(f[0]) != s[0].Dir+"/actions.d" || f[1] != local+"/actions.d/b.sh" {
		t.Fatal(f)
	}
	project := filepath.Join(t.TempDir(), "p")
	if err := ForAgent(s, project); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(project + "/.claude/skills/coder/SKILL.md"); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"no frontmatter", "---\nname: other\ndescription: x\n---\n", "---\nname: coder\ndescription: x\nallowed-tools: Bash\n---\n"} {
		write(t, r+"/playbooks/coder/SKILL.md", bad)
		if _, err := Load(c); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	write(t, r+"/playbooks/coder/SKILL.md", "---\nname: coder\ndescription: x\n---\n")
	os.Symlink("/etc/passwd", r+"/playbooks/coder/leak")
	if _, err := Load(c); err == nil {
		t.Error("accepted a link")
	}
}
