// Package conf reads fixus's TOML files. A setting it doesn't know is an error, so a typo can't go unnoticed.
package conf

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Duration is written as "30m", "12h" or "2d".
type Duration struct{ time.Duration }

func (d *Duration) UnmarshalText(b []byte) (err error) {
	d.Duration, err = ParseDuration(string(b))
	return err
}

func ParseDuration(s string) (time.Duration, error) {
	if n, ok := strings.CutSuffix(s, "d"); ok {
		if days, err := strconv.Atoi(n); err == nil && days >= 0 {
			return time.Duration(days) * 24 * time.Hour, nil
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%q is not a time like 30m, 12h or 2d", s)
	}
	return d, nil
}

// Regexp matches nothing when it is empty.
type Regexp struct{ re *regexp.Regexp }

func (r *Regexp) UnmarshalText(b []byte) (err error) {
	r.re = nil
	if len(b) > 0 {
		r.re, err = regexp.Compile(string(b))
	}
	return err
}
func (r Regexp) Match(s string) bool { return r.re != nil && r.re.MatchString(s) }
func MustRegexp(s string) Regexp     { return Regexp{regexp.MustCompile(s)} }

func Load(path string, into any) error {
	md, err := toml.DecodeFile(path, into)
	var syntax toml.ParseError
	if errors.As(err, &syntax) {
		return fmt.Errorf("%s: line %d: %s", path, syntax.Position.Line, syntax.Message)
	} else if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if unknown := md.Undecoded(); len(unknown) > 0 {
		return fmt.Errorf("%s: unknown setting %q", path, unknown[0].String())
	}
	return nil
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}
func Home() string { h, _ := os.UserHomeDir(); return h }
func Dir() string {
	return env("FIXUS_CONFIG_DIR", filepath.Join(env("XDG_CONFIG_HOME", filepath.Join(Home(), ".config")), "fixus"))
}
func State() string {
	return filepath.Join(env("XDG_STATE_HOME", filepath.Join(Home(), ".local/state")), "fixus")
}

// Runtime has the locks and running work. A second fixus with its own config folder doesn't share them.
func Runtime() string {
	name := "fixus"
	if dir := os.Getenv("FIXUS_CONFIG_DIR"); dir != "" {
		name += fmt.Sprintf("-%x", sha256.Sum256([]byte(filepath.Clean(dir))))[:9]
	}
	return filepath.Join(env("XDG_RUNTIME_DIR", fmt.Sprintf("/run/user/%d", os.Getuid())), name)
}

// Path makes "~/x" and paths relative to the config folder absolute.
func Path(dir, p string) string {
	switch {
	case p == "" || filepath.IsAbs(p):
		return p
	case strings.HasPrefix(p, "~/"):
		return filepath.Join(Home(), p[2:])
	}
	return filepath.Join(dir, p)
}
