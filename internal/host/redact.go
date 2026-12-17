package host

import (
	"bytes"
	"io"
	"regexp"
	"strings"
)

var (
	keyValue = regexp.MustCompile(`(?i)((?:api[_-]?key|access[_-]?key|token|passw(?:or)?d|secret|session|cookie)\w*["']?\s*[=:]\s*["']?)([^\s"'&,;]{8,})`)
	bearer   = regexp.MustCompile(`(?i)\b(Bearer|Basic)\s+[\w.~+/=-]{8,}`)
	userinfo = regexp.MustCompile(`(://[^:/@\s]*:)[^@/\s]+@`)
)

// Redact masks what looks like a credential: output goes to the agent and into a transcript.
func Redact(s string) string {
	s = bearer.ReplaceAllString(s, "$1 ***")
	s = keyValue.ReplaceAllStringFunc(s, func(m string) string {
		p := keyValue.FindStringSubmatch(m)
		if !strings.ContainsAny(p[2], "0123456789") {
			return m // more likely a word than a key
		}
		return p[1] + "***"
	})
	return userinfo.ReplaceAllString(s, "$1***@")
}

// filter masks line by line, so a credential can't be missed because it was written in two parts.
type filter struct {
	w   io.Writer
	buf []byte
}

func (f *filter) Write(p []byte) (int, error) {
	f.buf = append(f.buf, p...)
	for {
		i := bytes.IndexByte(f.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := f.buf[:i+1]
		if _, err := io.WriteString(f.w, Redact(string(line))); err != nil {
			return 0, err
		}
		f.buf = f.buf[i+1:]
	}
}
func (f *filter) flush() {
	if len(f.buf) > 0 {
		io.WriteString(f.w, Redact(string(f.buf)))
		f.buf = nil
	}
}
