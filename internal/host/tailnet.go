package host

// A caller over the tailnet is who Tailscale says it is. The host asks its own tailscaled "who has this address"
// (whois), and lets in only a node with the tag from host.toml (and, if given, one of the names). The tailnet has
// already checked the node key by then, and an address of the tailnet can't be forged from another machine.

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const tailscaleSocket = "/var/run/tailscale/tailscaled.sock"

// CheckTailnet returns nil when remote (ip:port, as the listener saw it) is a node that may call.
func CheckTailnet(rooted bool, remote string) error {
	h, err := Open(rooted, nil, nil)
	if err != nil {
		return err
	}
	if h.Tailnet.Tag == "" {
		return refuse("host.toml has no [tailnet] tag, so nobody may call over the tailnet")
	}
	if why := h.tailnetProblem(remote); why != "" {
		h.lockAgainst("tailnet " + remote + " " + why)
		return refuse("unknown caller on the tailnet (%s). This host is read-only until a person runs 'fixctl rearm' on it.", why)
	}
	return nil
}

func (h *Host) tailnetProblem(remote string) string {
	socket := h.Tailnet.Socket
	if socket == "" {
		socket = tailscaleSocket
	}
	c := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", socket)
		},
	}}
	res, err := c.Get("http://local-tailscaled.sock/localapi/v0/whois?addr=" + url.QueryEscape(remote))
	if err != nil {
		return "tailscaled can't say who it is: " + err.Error()
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Sprintf("tailscaled can't say who it is (HTTP %d)", res.StatusCode)
	}
	var who struct {
		Node struct {
			Name string
			Tags []string
		}
	}
	if json.NewDecoder(http.MaxBytesReader(nil, res.Body, 1<<20)).Decode(&who) != nil {
		return "tailscaled gave an answer that isn't understood"
	}
	if !slices.Contains(who.Node.Tags, h.Tailnet.Tag) {
		return fmt.Sprintf("%s has no %s", who.Node.Name, h.Tailnet.Tag)
	}
	if len(h.Tailnet.Nodes) > 0 {
		short, _, _ := strings.Cut(who.Node.Name, ".")
		if !slices.Contains(h.Tailnet.Nodes, short) {
			return short + " isn't one of the nodes that may call"
		}
	}
	return ""
}
