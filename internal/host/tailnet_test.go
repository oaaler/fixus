package host

import (
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// A fake tailscaled that knows two nodes.
func fakeTailscaled(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ts.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("addr") {
		case "100.64.0.1:5000":
			w.Write([]byte(`{"Node":{"Name":"fixus-zingol.tail1.ts.net.","Tags":["tag:fixus"]}}`))
		case "100.64.0.2:5000":
			w.Write([]byte(`{"Node":{"Name":"zingol.tail1.ts.net.","Tags":["tag:server"]}}`))
		case "100.64.0.3:5000":
			w.Write([]byte(`{"Node":{"Name":"other.tail1.ts.net.","Tags":["tag:fixus"]}}`))
		default:
			http.Error(w, "no such node", 404)
		}
	}))
	return path
}

func TestTailnetCaller(t *testing.T) {
	sock := fakeTailscaled(t)
	setup(t, "mode = \"act\"\nuser_units = [\"app\"]\n[tailnet]\ntag = \"tag:fixus\"\nnodes = [\"fixus-zingol\"]\nsocket = \""+sock+"\"")
	if err := CheckTailnet(false, "100.64.0.1:5000"); err != nil {
		t.Fatalf("the fixus node was refused: %v", err)
	}
	for remote, want := range map[string]string{
		"100.64.0.2:5000": "has no tag:fixus", // your own machine, not the container
		"100.64.0.3:5000": "isn't one of the nodes",
		"100.64.0.9:5000": "HTTP 404",
	} {
		if err := CheckTailnet(false, remote); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", remote, err, want)
		}
	}
	if got := ask(true, "restart app"); !strings.Contains(got, "read-only") {
		t.Errorf("an unknown node didn't lock the host: %q", got)
	}
}

func TestNoTailnetWithoutATag(t *testing.T) {
	setup(t, `mode = "act"`)
	if err := CheckTailnet(false, "100.64.0.1:5000"); err == nil || !strings.Contains(err.Error(), "no [tailnet] tag") {
		t.Fatalf("got %v", err)
	}
}
