package controller

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/oaaler/fixus/assets"
	"github.com/oaaler/fixus/internal/sys"
)

const releases = "https://github.com/oaaler/fixus/releases/download/v"

// programFor is this program, or the same version from GitHub when the other machine has another processor.
func programFor(arch string) (io.ReadCloser, error) {
	if arch == runtime.GOARCH {
		self, err := os.Executable()
		if err != nil {
			return nil, err
		}
		return os.Open(self)
	}
	if arch == "" {
		return nil, errors.New("only x86_64 and aarch64 machines are supported")
	}
	base, name := releases+strings.TrimSpace(assets.Version)+"/", "fixus-linux-"+arch
	sums, err := sys.Get(base+"SHA256SUMS", nil, time.Minute)
	if err != nil {
		return nil, fmt.Errorf("no release of this version: %w", err)
	}
	b, err := sys.Download(base+name, 5*time.Minute)
	if err != nil {
		return nil, err
	}
	for _, l := range sys.Split(string(sums)) {
		if f := strings.Fields(l); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && f[0] == fmt.Sprintf("%x", sha256.Sum256(b)) {
			return io.NopCloser(bytes.NewReader(b)), nil
		}
	}
	return nil, errors.New("the checksum of " + name + " is wrong")
}
