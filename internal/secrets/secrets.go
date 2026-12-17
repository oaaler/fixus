// Package secrets reads and changes an env file that is encrypted with sops and age. Plain text only ever is
// in memory, or in a file system that lives in memory.
package secrets

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/oaaler/fixus/internal/conf"
	"github.com/oaaler/fixus/internal/sys"
)

type File struct {
	Path  string
	Plain bool // an unencrypted file is fine
}

var (
	encrypted = regexp.MustCompile(`(?m)^sops_|^sops:|"sops":|ENC\[AES256_GCM`)
	pair      = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_]*)=(.*)$`)
	forbidden = regexp.MustCompile(`^(sops_.*|PATH|IFS|SHELLOPTS|BASH.*|LD_.*)$`)
)

func ageKey() string {
	if f := os.Getenv("SOPS_AGE_KEY_FILE"); f != "" {
		return f
	}
	return filepath.Join(conf.Home(), ".config/sops/age/keys.txt")
}
func sops(args ...string) *exec.Cmd {
	c := exec.Command("sops", args...)
	c.Env = append(os.Environ(), "SOPS_AGE_KEY_FILE="+ageKey())
	return c
}

// Load returns every KEY=value. A missing file has none. Values are never run as shell code.
func (f File) Load() (map[string]string, error) {
	out := map[string]string{}
	text, err := os.ReadFile(f.Path)
	if errors.Is(err, os.ErrNotExist) || f.Path == "" {
		return out, nil
	} else if err != nil {
		return nil, err
	}
	if encrypted.Match(text) {
		plain, err := sys.Output(sops("-d", "--output-type", "dotenv", f.Path))
		if err != nil {
			return nil, fmt.Errorf("sops can't decrypt %s: %w", f.Path, err)
		}
		text = []byte(plain)
	} else if !f.Plain {
		return nil, fmt.Errorf("refused: %s is not encrypted (encrypt it with sops, or set plain_secrets = true)", f.Path)
	}
	for _, line := range sys.Split(string(text)) {
		m := pair.FindStringSubmatch(line)
		if m == nil || forbidden.MatchString(m[1]) {
			continue
		}
		if v := m[2]; len(v) > 1 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
			m[2] = v[1 : len(v)-1]
		}
		if m[2] != "" {
			out[m[1]] = m[2]
		}
	}
	return out, nil
}

// Get prefers a variable that is already set.
func Get(all map[string]string, key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return all[key]
}

// Save adds or replaces one value.
func (f File) Save(key, value string) error {
	if strings.ContainsAny(value, "\n\x00") {
		return fmt.Errorf("the value of %s has a line break", key)
	}
	text, err := os.ReadFile(f.Path)
	switch {
	case errors.Is(err, os.ErrNotExist) && !f.Plain:
		return f.create(key + "=" + value + "\n")
	case err != nil && !errors.Is(err, os.ErrNotExist):
		return err
	}
	if e := filepath.Ext(f.Path); e == ".json" || e == ".yaml" || e == ".yml" {
		return fmt.Errorf("add %s to %s yourself: only env files can be changed here", key, f.Path)
	}
	if !encrypted.Match(text) {
		if !f.Plain {
			return fmt.Errorf("refused: %s is not encrypted", f.Path)
		}
		return sys.Write(f.Path, replace(string(text), key, value), 0o600)
	}
	// sops decrypts into $TMPDIR, calls this program as its editor, and keeps the recipients of the file.
	run := filepath.Dir(conf.Runtime())
	tmp, err := os.MkdirTemp(run, "fixus-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.Symlink(self, filepath.Join(tmp, "fixus-edit")); err != nil {
		return err
	}
	target, err := filepath.EvalSymlinks(f.Path)
	if err != nil {
		return err
	}
	c := sops("--input-type", "dotenv", "--output-type", "dotenv", target)
	editor := filepath.Join(tmp, "fixus-edit")
	c.Env = append(c.Env, "TMPDIR="+tmp, "EDITOR="+editor, "SOPS_EDITOR="+editor, "FIXUS_KEY="+key, "FIXUS_VALUE="+value)
	_, err = sys.Output(c)
	return err
}

func replace(text, key, value string) string {
	var out []string
	for _, l := range sys.Split(text) {
		if !strings.HasPrefix(l, key+"=") {
			out = append(out, l)
		}
	}
	return sys.Join(append(out, key+"="+value))
}

// Edit is what sops runs as its editor.
func Edit(file string) error {
	text, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	return os.WriteFile(file, []byte(replace(string(text), os.Getenv("FIXUS_KEY"), os.Getenv("FIXUS_VALUE"))), 0o600)
}

func (f File) create(text string) error {
	for _, tool := range []string{"sops", "age-keygen"} {
		if _, err := exec.LookPath(tool); err != nil {
			return errors.New("install sops and age first")
		}
	}
	if _, err := os.Stat(ageKey()); err != nil {
		if err := os.MkdirAll(filepath.Dir(ageKey()), 0o700); err != nil {
			return err
		}
		if _, err := sys.Output(exec.Command("age-keygen", "-o", ageKey())); err != nil {
			return err
		}
	}
	recipients, err := sys.Output(exec.Command("age-keygen", "-y", ageKey()))
	if err != nil {
		return err
	}
	c := sops("-e", "--age", strings.Join(sys.Split(recipients), ","), "--input-type", "dotenv", "--output-type", "dotenv", "/dev/stdin")
	c.Dir, c.Stdin = "/", bytes.NewBufferString(text)
	out, err := sys.Output(c)
	if err != nil {
		return err
	}
	return sys.Write(f.Path, out+"\n", 0o600)
}
