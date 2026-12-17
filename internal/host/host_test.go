package host

import (
	"bytes"
	"strings"
	"testing"
)

func TestRedact(t *testing.T) {
	for in, want := range map[string]string{
		"api_key=abc123def456":                 "api_key=***",
		`"token": "abc123def456"`:              `"token": "***"`,
		"password: correcthorsebattery":        "password: correcthorsebattery", // no digit: more likely a word
		"token=short1":                         "token=short1",
		"Authorization: Bearer abcdefgh.ijkl":  "Authorization: Bearer ***",
		"postgres://user:pa55@db:5432/app":     "postgres://user:***@db:5432/app",
		"session expired for user 12345678901": "session expired for user 12345678901",
	} {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFilterJoinsPieces(t *testing.T) {
	var b bytes.Buffer
	f := &filter{w: &b}
	for _, p := range []string{"one\ntoken=abc", "123def", "456\nlast"} {
		f.Write([]byte(p))
	}
	f.flush()
	if got := b.String(); got != "one\ntoken=***\nlast" {
		t.Errorf("got %q", got)
	}
}

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		old, new string
		want     bool
	}{{"1.9.0", "1.10.0", true}, {"1.10.0", "1.9.0", false}, {"1.0", "1.0", false}, {"1.0", "1.0.1", true}, {"2026.11", "2026.2", false}, {"", "1", true}, {"1.0-alpha", "1.0-beta", true}} {
		if got := newer(c.old, c.new); got != c.want {
			t.Errorf("newer(%q, %q) = %t", c.old, c.new, got)
		}
	}
}

func TestDatabaseImages(t *testing.T) {
	for image, want := range map[string]bool{"postgres:16": true, "docker.io/library/mariadb:11": true, "ghcr.io/x/timescaledb-ha:pg16": true, "nginx:1": false, "ghcr.io/mongo-fans/web:1": false} {
		if databaseImage.MatchString(image) != want {
			t.Errorf("%s: want %t", image, want)
		}
	}
}

func TestWords(t *testing.T) {
	for _, bad := range []string{"", "-rf", "a b", "a;b", "$(id)", "a/b", strings.Repeat("a", 65), "a\nb", "é"} {
		if word.MatchString(bad) {
			t.Errorf("%q was accepted", bad)
		}
	}
}
