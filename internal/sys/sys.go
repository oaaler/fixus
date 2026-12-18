// Package sys has small helpers for files, locks and web requests.
package sys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// ExitCode of a command that ran; 1 when it couldn't be started.
func ExitCode(err error) int {
	var e *exec.ExitError
	if err == nil {
		return 0
	} else if errors.As(err, &e) && e.ExitCode() > 0 {
		return e.ExitCode()
	}
	return 1
}

// Output runs a command and returns what it prints, without the last newline.
func Output(c *exec.Cmd) (string, error) {
	out, err := c.Output()
	var e *exec.ExitError
	if errors.As(err, &e) && len(e.Stderr) > 0 {
		err = fmt.Errorf("%w: %s", err, strings.TrimSpace(string(e.Stderr)))
	}
	return strings.TrimRight(string(out), "\n"), err
}

// Lock waits for a lock on a file. It is released when the file is closed or the program ends.
func Lock(path string, wait time.Duration) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	for end := time.Now().Add(wait); ; time.Sleep(100 * time.Millisecond) {
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			return f, nil
		} else if time.Now().After(end) {
			f.Close()
			return nil, err
		}
	}
}

func Locked(path string) bool {
	if _, err := os.Stat(path); err != nil {
		return false
	}
	f, err := Lock(path, 0)
	if err == nil {
		f.Close()
	}
	return err != nil
}

// Write replaces a file in one step.
func Write(path, text string, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(text)
	if err = errors.Join(err, f.Chmod(mode), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func Append(path, text string) error {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.WriteString(text)
	return errors.Join(err, f.Close())
}

// Lines of a file, without empty ones. A missing file has none.
func Lines(path string) []string { b, _ := os.ReadFile(path); return Split(string(b)) }

func Split(text string) (out []string) {
	for l := range strings.SplitSeq(text, "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func Last[T any](s []T, n int) []T { return s[max(0, len(s)-n):] }

func Join(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

// Request returns the status and at most 4 MB of the answer.
func Request(method, url string, headers map[string]string, body string, timeout time.Duration) (int, []byte, error) {
	return request(method, url, headers, body, timeout, 4<<20)
}

// Download is for a file of up to 64 MB.
func Download(url string, timeout time.Duration) ([]byte, error) {
	code, b, err := request("GET", url, nil, "", timeout, 64<<20)
	if err == nil && code != http.StatusOK {
		err = fmt.Errorf("HTTP %d", code)
	}
	return b, err
}

func request(method, url string, headers map[string]string, body string, timeout time.Duration, limit int64) (int, []byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewBufferString(body))
	if err != nil {
		return 0, nil, err
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	res, err := (&http.Client{Transport: &http.Transport{Proxy: proxyFor}}).Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, limit))
	return res.StatusCode, b, err
}

// Get is a request that must succeed.
func Get(url string, headers map[string]string, timeout time.Duration) ([]byte, error) {
	code, b, err := Request("GET", url, headers, "", timeout)
	if err == nil && code >= 400 {
		err = fmt.Errorf("HTTP %d", code)
	}
	return b, err
}
