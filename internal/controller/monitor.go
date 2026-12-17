package controller

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/oaaler/fixus/internal/conf"
	"github.com/oaaler/fixus/internal/host"
	"github.com/oaaler/fixus/internal/sys"
)

var (
	monitors     = map[string]string{"gatus": "http://127.0.0.1:8080", "uptime-kuma": "http://127.0.0.1:3001", "alertmanager": "http://127.0.0.1:9093"}
	notifiers    = []string{"stdout", "pushover", "ntfy"}
	errNoMonitor = errors.New("the monitoring can't be reached")
	spaces       = regexp.MustCompile(`\s+`)
)

type check struct{ name, state, detail string } // state: ok, FAIL, or anything else

func (c check) line() string {
	if c.detail == "" {
		return c.name + ": failing"
	}
	return c.name + ": " + c.detail
}

// checks returns every check that the monitor lists. Your own monitor only lists what fails.
func (c *Controller) checks(all bool) ([]check, error) {
	var out []check
	var err error
	switch c.Monitor {
	case "gatus":
		out, err = c.gatus()
	case "uptime-kuma":
		out, err = c.kuma()
	case "alertmanager":
		out, err = c.alertmanager()
	default:
		return c.ownMonitor(all)
	}
	if err != nil {
		return nil, fmt.Errorf("%w at %s: %v", errNoMonitor, c.MonitorURL, err)
	}
	slices.SortStableFunc(out, func(a, b check) int { return strings.Compare(a.name, b.name) })
	return out, nil
}

func (c *Controller) failing() ([]string, error) {
	all, err := c.checks(false)
	var out []string
	for _, k := range all {
		if k.state == "FAIL" {
			out = append(out, k.line())
		}
	}
	return out, err
}

// ownMonitor prints "name: detail" for each failing check and exits with 0 (all fine), 1 (something fails) or
// 2 (can't be reached).
func (c *Controller) ownMonitor(all bool) ([]check, error) {
	path := conf.Path(c.dir, c.Monitor)
	m := exec.Command(path)
	if all {
		m.Args = append(m.Args, "--all")
	}
	m.Env = c.scriptEnv()
	b, err := m.Output()
	if code := sys.ExitCode(err); code > 1 || m.ProcessState == nil {
		return nil, fmt.Errorf("%w: %s: %v", errNoMonitor, path, err)
	}
	var out []check
	for _, l := range sys.Split(string(b)) {
		name, detail, _ := strings.Cut(l, ": ")
		out = append(out, check{name, "FAIL", detail})
	}
	return out, nil
}

func (c *Controller) ask(path string, headers map[string]string) ([]byte, error) {
	return sys.Get(strings.TrimSuffix(c.MonitorURL, "/")+path, headers, 15*time.Second)
}

func (c *Controller) gatus() ([]check, error) {
	type result struct {
		Success         bool
		Errors          []string
		EndpointResults []struct {
			Name    string
			Success bool
			Errors  []string
		}
	}
	type item struct {
		Name, Group string
		Results     []result
	}
	var out []check
	for _, kind := range []string{"endpoints", "suites"} {
		var items []item
		b, err := c.ask("/api/v1/"+kind+"/statuses?pageSize=1", nil)
		if err == nil {
			err = json.Unmarshal(b, &items)
		}
		if err != nil && kind == "endpoints" {
			return nil, err
		} // older Gatus versions have no suites
		for _, i := range items {
			k := check{name: strings.TrimLeft(i.Group, " ") + " / " + i.Name, state: "none"}
			if n := len(i.Results); n > 0 {
				r := i.Results[n-1]
				k.state, k.detail = "ok", strings.Join(r.Errors, "; ")
				if !r.Success {
					k.state = "FAIL"
				}
				for _, step := range r.EndpointResults {
					if !step.Success {
						k.detail = fmt.Sprintf("step %q: %s", step.Name, strings.Join(step.Errors, "; "))
						break
					}
				}
			}
			k.detail = strings.TrimSpace(spaces.ReplaceAllString(k.detail, " "))
			out = append(out, k)
		}
	}
	return out, nil
}

var (
	kumaStatus = regexp.MustCompile(`(?m)^monitor_status\{(.*)\} ([0-9]+)`)
	kumaName   = regexp.MustCompile(`(?:^|,)monitor_name="((?:[^"\\]|\\.)*)"`)
)

func (c *Controller) kuma() ([]check, error) {
	headers := map[string]string{}
	key, err := c.secretValue("KUMA_API_KEY")
	if err != nil {
		return nil, err
	} else if key != "" {
		headers["Authorization"] = host.Basic("", key)
	}
	b, err := c.ask("/metrics", headers)
	if err != nil {
		return nil, err
	}
	var out []check
	for _, m := range kumaStatus.FindAllStringSubmatch(string(b), -1) {
		n := kumaName.FindStringSubmatch(m[1])
		if n == nil {
			continue
		}
		name, err := strconv.Unquote(`"` + n[1] + `"`)
		if err != nil {
			name = n[1]
		}
		k := check{name: name, state: map[string]string{"0": "FAIL", "1": "ok", "2": "wait", "3": "off"}[m[2]]}
		if k.state == "FAIL" {
			k.detail = "down"
		}
		out = append(out, k)
	}
	if out == nil {
		return nil, errors.New("no monitor_status in the answer")
	}
	return out, nil
}

// alertmanager leaves out silenced and inhibited alerts. Healthy rules aren't listed.
func (c *Controller) alertmanager() ([]check, error) {
	b, err := c.ask("/api/v2/alerts?active=true&silenced=false&inhibited=false", nil)
	if err != nil {
		return nil, err
	}
	var alerts []struct{ Labels, Annotations map[string]string }
	if err := json.Unmarshal(b, &alerts); err != nil {
		return nil, err
	}
	var out []check
	for _, a := range alerts {
		k := check{name: pick(a.Labels["alertname"], "alert"), state: "FAIL",
			detail: pick(a.Annotations["summary"], a.Annotations["description"], a.Labels["severity"], "firing")}
		if where := pick(a.Labels["instance"], a.Labels["job"]); where != "" {
			k.name += " / " + where
		}
		k.detail = strings.TrimSpace(spaces.ReplaceAllString(k.detail, " "))
		if !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out, nil
}

func pick(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// ---- notifications ----

func (c *Controller) notify(title, message string) error {
	const wait = 15 * time.Second
	var code int
	var err error
	switch c.Notifier {
	case "stdout":
		fmt.Printf("%s\n%s\n", title, message)
		return nil
	case "pushover":
		form := url.Values{"title": {title}, "message": {message}}
		for field, key := range map[string]string{"token": "PUSHOVER_APP_TOKEN", "user": "PUSHOVER_USER_KEY"} {
			v, err := c.secretValue(key)
			if err != nil {
				return err
			}
			form.Set(field, v)
		}
		code, _, err = sys.Request("POST", "https://api.pushover.net/1/messages.json", map[string]string{"Content-Type": "application/x-www-form-urlencoded"}, form.Encode(), wait)
	case "ntfy":
		headers := map[string]string{"Title": title}
		to, err1 := c.secretValue("NTFY_URL")
		token, err2 := c.secretValue("NTFY_TOKEN")
		if err := errors.Join(err1, err2); err != nil {
			return err
		}
		if token != "" {
			headers["Authorization"] = "Bearer " + token
		}
		code, _, err = sys.Request("POST", pick(c.NotifierURL, to), headers, message, wait)
	default:
		n := exec.Command(conf.Path(c.dir, c.Notifier), title, message)
		var b bytes.Buffer
		n.Env, n.Stdout, n.Stderr = c.scriptEnv(), &b, &b
		if err := n.Run(); err != nil {
			return fmt.Errorf("%w %s", err, b.String())
		}
		return nil
	}
	if err == nil && code >= 400 {
		err = fmt.Errorf("HTTP %d", code)
	}
	return err
}
