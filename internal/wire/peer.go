package wire

import (
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// Peer is who is on the other end of a Unix socket, as the kernel says: it can't be faked by the caller.
type Peer struct{ PID, UID int }

func PeerOf(c net.Conn) (Peer, error) {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return Peer{}, fmt.Errorf("not a Unix socket")
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return Peer{}, err
	}
	var cred *unix.Ucred
	var serr error
	if err := raw.Control(func(fd uintptr) { cred, serr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }); err != nil {
		return Peer{}, err
	}
	if serr != nil {
		return Peer{}, serr
	}
	return Peer{int(cred.Pid), int(cred.Uid)}, nil
}
