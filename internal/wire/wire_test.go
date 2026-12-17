package wire

import (
	"bytes"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
)

func TestCall(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go Answer(c, func(args []string, out, errOut io.Writer) int {
				fmt.Fprint(out, strings.Join(args, "|"))
				fmt.Fprint(errOut, "oops")
				out.Write(bytes.Repeat([]byte("x"), 1<<20))
				return 2
			})
		}
	}()
	var out, errOut bytes.Buffer
	code := Call(path, []string{"a b", "", "c\n"}, &out, &errOut)
	if code != 2 || !strings.HasPrefix(out.String(), "a b||c\nxxx") || out.Len() != 1<<20+7 || errOut.String() != "oops" {
		t.Errorf("got %d, %d bytes, %q", code, out.Len(), errOut.String())
	}
	if code := Call(path, []string{strings.Repeat("x", maxRequest)}, &out, &errOut); code != lost {
		t.Errorf("a huge request: got %d", code)
	}
	l.Close()
	if code := Call(path, nil, &out, &errOut); code != lost {
		t.Errorf("nobody there: got %d", code)
	}
}
