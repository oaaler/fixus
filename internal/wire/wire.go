// Package wire runs a fixus command on the other side of a Unix socket. One connection is one command: a line of
// JSON with the arguments goes in; pieces of stdout and stderr come out, and then the exit code.
package wire

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
)

const (
	stdout, stderr, exit = 1, 2, 3
	maxRequest           = 64 << 10
	lost                 = 255 // as ssh does
)

type request struct{ Args []string }

// Call returns the exit code of the command, or 255 when the other side can't be reached.
func Call(path string, args []string, out, errOut io.Writer) int {
	return CallVia(func() (net.Conn, error) { return net.DialTimeout("unix", path, 10*time.Second) }, args, out, errOut)
}

// CallVia is Call over any connection, such as one through the tailnet.
func CallVia(dial func() (net.Conn, error), args []string, out, errOut io.Writer) int {
	c, err := dial()
	if err != nil {
		fmt.Fprintln(errOut, "can't reach fixus:", err)
		return lost
	}
	defer c.Close()
	err = json.NewEncoder(c).Encode(request{args})
	for r := bufio.NewReader(c); err == nil; {
		var head [5]byte
		if _, err = io.ReadFull(r, head[:]); err != nil {
			break
		}
		n := binary.BigEndian.Uint32(head[1:])
		switch head[0] {
		case stdout:
			_, err = io.CopyN(out, r, int64(n))
		case stderr:
			_, err = io.CopyN(errOut, r, int64(n))
		case exit:
			return int(n)
		default:
			err = fmt.Errorf("unexpected answer")
		}
	}
	fmt.Fprintln(errOut, "lost the connection to fixus:", err)
	return lost
}

type piece struct {
	mu   *sync.Mutex
	w    io.Writer
	kind byte
}

func (p piece) send(n uint32, b []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, err := p.w.Write(append(binary.BigEndian.AppendUint32([]byte{p.kind}, n), b...))
	return err
}

func (p piece) Write(b []byte) (int, error) {
	if err := p.send(uint32(len(b)), b); err != nil {
		return 0, err
	}
	return len(b), nil
}

// Answer reads one command from a connection, runs it with do, and closes the connection.
func Answer(c net.Conn, do func(args []string, out, errOut io.Writer) int) error {
	defer c.Close()
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	var r request
	if err := json.NewDecoder(io.LimitReader(c, maxRequest)).Decode(&r); err != nil {
		return err
	}
	mu := new(sync.Mutex)
	code := do(r.Args, piece{mu, c, stdout}, piece{mu, c, stderr})
	return piece{mu, c, exit}.send(uint32(code), nil)
}
