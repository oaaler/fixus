package controller

import (
	"io"
	"net"
	"strings"
	"testing"
)

func TestProxyRefuses(t *testing.T) {
	for _, request := range []string{
		"CONNECT evil.test:443 HTTP/1.1\r\nHost: evil.test:443\r\n\r\n",
		"CONNECT good.test:22 HTTP/1.1\r\nHost: good.test:443\r\n\r\n",
		"CONNECT good.test.evil.test:443 HTTP/1.1\r\nHost: good.test:443\r\n\r\n",
		"CONNECT good.test HTTP/1.1\r\nHost: good.test\r\n\r\n",
		"GET http://good.test/ HTTP/1.1\r\nHost: good.test:443\r\n\r\n",
	} {
		a, b := net.Pipe()
		go proxy(b, []string{"good.test"})
		go io.WriteString(a, request)
		if got, _ := io.ReadAll(a); !strings.HasPrefix(string(got), "HTTP/1.1 403") {
			t.Errorf("%q: got %q", request, got)
		}
	}
}

func TestJoinWaitsForTheAnswer(t *testing.T) {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	go func() { // answers only after it has read everything
		c, _ := l.Accept()
		b, _ := io.ReadAll(c)
		c.Write(append([]byte("got "), b...))
		c.Close()
	}()
	front, _ := net.Listen("tcp", "127.0.0.1:0")
	defer front.Close()
	go func() {
		a, _ := front.Accept()
		b, _ := net.Dial("tcp", l.Addr().String())
		join(a, a, b)
	}()
	c, _ := net.Dial("tcp", front.Addr().String())
	io.WriteString(c, "hello")
	c.(*net.TCPConn).CloseWrite()
	if got, _ := io.ReadAll(c); string(got) != "got hello" {
		t.Errorf("got %q", got)
	}
}
