//go:build fixustest

package host

import (
	"os"
	"time"
)

var (
	etcDir   = os.Getenv("FIXUS_TEST_ETC")
	logDir   = os.Getenv("FIXUS_TEST_LOG")
	lockWait = time.Duration(0)
)

func safePath() {}
