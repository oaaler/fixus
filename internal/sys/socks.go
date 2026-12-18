package sys

// The tailnet from inside a container: tailscaled runs there without a network device (gVisor has none) and offers
// a SOCKS5 proxy on loopback. Only addresses of the tailnet go through it; everything else connects as before.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Socks5 is the address of that proxy, or "" when this program is on the tailnet by itself or not at all.
var Socks5 string

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// OnTailnet says whether a host name or address is one the proxy should reach.
func OnTailnet(host string) bool {
	if a, err := netip.ParseAddr(host); err == nil {
		return cgnat.Contains(a) || a.Is6() && strings.HasPrefix(a.String(), "fd7a:115c:a1e0:")
	}
	return strings.HasSuffix(strings.TrimSuffix(host, "."), ".ts.net")
}

func proxyFor(r *http.Request) (*url.URL, error) {
	if Socks5 == "" || !OnTailnet(r.URL.Hostname()) {
		return nil, nil
	}
	return &url.URL{Scheme: "socks5", Host: Socks5}, nil
}

// DialTailnet connects to host:port, through the proxy when the address is on the tailnet.
func DialTailnet(ctx context.Context, addr string) (net.Conn, error) {
	var d net.Dialer
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	if Socks5 == "" || !OnTailnet(host) {
		return d.DialContext(ctx, "tcp", addr)
	}
	c, err := d.DialContext(ctx, "tcp", Socks5)
	if err != nil {
		return nil, fmt.Errorf("the tailnet proxy %s isn't there: %w", Socks5, err)
	}
	if dl, ok := ctx.Deadline(); ok {
		c.SetDeadline(dl)
	}
	if err := socks5Connect(c, addr); err != nil {
		c.Close()
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return c, nil
}

// socks5Connect is the client side of RFC 1928 with no login: connect, by name or address.
func socks5Connect(c net.Conn, addr string) error {
	host, p, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	port, err := strconv.Atoi(p)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("bad port in %q", addr)
	}
	if _, err := c.Write([]byte{5, 1, 0}); err != nil {
		return err
	}
	var reply [2]byte
	if _, err := readFull(c, reply[:]); err != nil || reply != [2]byte{5, 0} {
		return errors.New("the proxy wants a login, or isn't SOCKS5")
	}
	req := []byte{5, 1, 0}
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Is4() {
			req = append(req, 1)
		} else {
			req = append(req, 4)
		}
		req = append(req, ip.AsSlice()...)
	} else {
		if len(host) > 255 {
			return errors.New("host name too long")
		}
		req = append(append(req, 3, byte(len(host))), host...)
	}
	if _, err := c.Write(append(req, byte(port>>8), byte(port))); err != nil {
		return err
	}
	var head [4]byte
	if _, err := readFull(c, head[:]); err != nil {
		return err
	}
	if head[1] != 0 {
		return fmt.Errorf("the proxy couldn't connect to %s (code %d)", addr, head[1])
	}
	skip := map[byte]int{1: 4, 4: 16}[head[3]]
	if head[3] == 3 {
		var n [1]byte
		if _, err := readFull(c, n[:]); err != nil {
			return err
		}
		skip = int(n[0])
	}
	_, err = readFull(c, make([]byte, skip+2))
	return err
}

func readFull(c net.Conn, b []byte) (int, error) {
	n := 0
	for n < len(b) {
		m, err := c.Read(b[n:])
		n += m
		if err != nil {
			return n, err
		}
	}
	return n, nil
}
