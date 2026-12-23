package host

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/oaaler/fixus/internal/fleet"
	"github.com/oaaler/fixus/internal/sys"
)

// inUse says why a restart would interrupt something, or nothing. An app that doesn't answer counts as not in
// use, because then restarting it is the fix.
func (h *Host) inUse(u unit) string {
	kind := h.InUse[u.name]
	if kind == "" {
		return ""
	}
	for _, file := range fleet.Files(h.playbooks, h.dir, "in-use.d") {
		if base := filepath.Base(file); base != kind && base != kind+".sh" {
			continue
		}
		c, err := h.script(file, "in_use_"+strings.ReplaceAll(kind, "-", "_"), u.name)
		if err != nil {
			return err.Error()
		}
		c.Stderr = h.err
		b, err := c.Output()
		if code := sys.ExitCode(err); code == 1 {
			return ""
		} else if code != 0 || len(b) == 0 {
			return "the in-use check " + kind + " failed"
		}
		return strings.TrimSpace(string(b))
	}
	switch kind {
	case "jellyfin":
		return h.jellyfinInUse(u)
	case "stash":
		return h.stashInUse(u)
	case "nzbget":
		return h.nzbgetInUse(u)
	}
	return "no in-use check named " + kind // a typo in host.toml must not allow a restart
}

func (h *Host) base(u unit, fallback string) string {
	if b := origin.FindString(h.Health[u.name]); b != "" {
		return b
	}
	return fallback
}

// Someone is watching when the container has media or transcode files open (a library scan counts too). Needs
// no API key. It misses a viewer whose transcode has already finished.
func (h *Host) jellyfinInUse(u unit) string {
	url := h.Health[u.name]
	if url == "" {
		url = "http://127.0.0.1:8096/health"
	}
	if _, err := sys.Get(url, nil, 10*time.Second); err != nil {
		return ""
	}
	media := h.Jellyfin.Media
	if media == "" {
		media = "/data|/media"
	}
	open, err := regexp.Compile(`-> (` + media + `|/cache/transcodes)/.*[^/]$`)
	if err != nil {
		return "host.toml: jellyfin.media is not a regex"
	}
	out, _ := h.engine("exec", u.containerName(), "timeout", "20", "sh", "-c", "ls -l /proc/[0-9]*/fd 2>/dev/null").Output()
	n := 0
	for _, l := range sys.Split(string(out)) {
		if open.MatchString(l) {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("Jellyfin has %d media file(s) open: someone is watching, or it is scanning", n)
}

var stashKey = regexp.MustCompile(`(?m)^api_key: *["']?([^\s"']+)`)

// Stash has tasks running or queued.
func (h *Host) stashInUse(u unit) string {
	headers := map[string]string{"Content-Type": "application/json"}
	if h.Stash.Config == "" {
		return "host.toml: set config under [stash]"
	}
	text, err := sys.Output(h.asUser("cat", h.Stash.Config))
	if err != nil {
		return "can't read " + h.Stash.Config
	}
	if m := stashKey.FindStringSubmatch(text); m != nil {
		headers["ApiKey"] = m[1]
	}
	code, b, err := sys.Request("POST", h.base(u, "http://127.0.0.1:9999")+"/graphql", headers, `{"query":"{ jobQueue { status } }"}`, 15*time.Second)
	if err != nil || code >= 500 {
		return ""
	}
	var r struct {
		Data *struct {
			JobQueue []struct{ Status string }
		}
	}
	if json.Unmarshal(b, &r) != nil || r.Data == nil || code != 200 {
		return fmt.Sprintf("Stash answers (HTTP %d), but its task list can't be read", code)
	}
	n := 0
	for _, j := range r.Data.JobQueue {
		if j.Status == "RUNNING" || j.Status == "READY" || j.Status == "STOPPING" {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("Stash has %d task(s) running or queued", n)
}

// NZBGet is downloading or unpacking.
func (h *Host) nzbgetInUse(u unit) string {
	read := h.Nzbget.Read
	if len(read) == 0 {
		read = []string{"cat"}
	}
	if h.Nzbget.Config == "" {
		return "host.toml: set config under [nzbget]"
	}
	text, err := sys.Output(h.asUser(append(read[:len(read):len(read)], h.Nzbget.Config)...))
	if err != nil {
		return "can't read " + h.Nzbget.Config
	}
	value := func(key string) string {
		for _, l := range sys.Split(text) {
			if v, ok := strings.CutPrefix(l, key+"="); ok {
				return strings.TrimSpace(v)
			}
		}
		return ""
	}
	code, b, err := sys.Request("GET", h.base(u, "http://127.0.0.1:6789")+"/jsonrpc/status",
		map[string]string{"Authorization": Basic(value("ControlUsername"), value("ControlPassword"))}, "", 15*time.Second)
	if err != nil || code >= 500 {
		return ""
	}
	var r struct {
		Result *struct{ DownloadRate, PostJobCount float64 }
	}
	if json.Unmarshal(b, &r) != nil || r.Result == nil || code != 200 {
		return fmt.Sprintf("NZBGet answers (HTTP %d), but its status can't be read", code)
	}
	if r.Result.DownloadRate == 0 && r.Result.PostJobCount == 0 {
		return ""
	}
	return "NZBGet is downloading or unpacking"
}
