package sys

import (
	"context"
	"io"
	"net"
	"testing"
)

func TestOnTailnet(t *testing.T) {
	for host, want := range map[string]bool{"100.76.236.120": true, "100.127.0.1": true, "100.128.0.1": false, "192.168.1.8": false,
		"vps.tail1234.ts.net": true, "example.com": false, "fd7a:115c:a1e0::1": true} {
		if OnTailnet(host) != want {
			t.Errorf("%s: want %v", host, want)
		}
	}
}

// The proxy is asked for a tailnet address by name or number, and never for another.
func TestDialThroughProxy(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	got := make(chan string, 2)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				b := make([]byte, 3)
				io.ReadFull(c, b)
				c.Write([]byte{5, 0})
				h := make([]byte, 4)
				io.ReadFull(c, h)
				switch h[3] {
				case 1:
					a := make([]byte, 6)
					io.ReadFull(c, a)
					got <- net.IP(a[:4]).String() + ":" + string(rune('0'+a[5]%10))
				case 3:
					n := make([]byte, 1)
					io.ReadFull(c, n)
					a := make([]byte, int(n[0])+2)
					io.ReadFull(c, a)
					got <- string(a[:n[0]])
				}
				c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				io.Copy(io.Discard, c)
			}()
		}
	}()
	Socks5 = l.Addr().String()
	defer func() { Socks5 = "" }()
	for _, addr := range []string{"100.76.236.120:7022", "vps.tail1234.ts.net:7022"} {
		c, err := DialTailnet(context.Background(), addr)
		if err != nil {
			t.Fatalf("%s: %v", addr, err)
		}
		c.Close()
		if g := <-got; g == "" {
			t.Errorf("%s: the proxy was asked for nothing", addr)
		}
	}
	// Not on the tailnet: connects itself, so the proxy isn't asked.
	own, _ := net.Listen("tcp", "127.0.0.1:0")
	defer own.Close()
	go func() { c, _ := own.Accept(); c.Close() }()
	c, err := DialTailnet(context.Background(), own.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	select {
	case g := <-got:
		t.Errorf("the proxy was asked for %s, which isn't on the tailnet", g)
	default:
	}
}
