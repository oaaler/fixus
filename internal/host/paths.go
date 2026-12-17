//go:build !fixustest

package host

import (
	"os"
	"time"
)

// Where a remote host has its config. The tests build with -tags fixustest to use other places.
var (
	etcDir   = "/etc/fixus"
	logDir   = "/var/log/fixus"
	lockWait = 20 * time.Second
)

func safePath() {
	os.Setenv("PATH", "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin")
}
