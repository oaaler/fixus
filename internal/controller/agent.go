package controller

// The agent gets a prompt, may run "fixus <host> <action>", and ends its report with a RESULT line. Claude Code is
// built in; a path in fixus.toml is any other program. fixus itself notes which actions were used.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/oaaler/fixus/internal/conf"
	"github.com/oaaler/fixus/internal/fleet"
	"github.com/oaaler/fixus/internal/sys"
)

type agent struct {
	name    string
	ext     string // of the file with its output
	command string
	args    []string
	prompt  func(*exec.Cmd, string)
	env     map[string]string
	secrets []string                                    // the only ones it gets
	domains []string                                    // the only sites it reaches from the box
	read    func(file string) (report string, r record) // also what it cost, if it says so
}

// withPlaybooks lets Claude Code open these as skills and no others, such as its own.
func withPlaybooks(a agent, playbooks []fleet.Playbook) agent {
	if a.name != "claude" || len(playbooks) == 0 {
		return a
	}
	a.args = slices.Clone(a.args)
	i := slices.Index(a.args, "--tools") + 1
	a.args[i] += ",Skill"
	for _, s := range playbooks {
		a.args = append(a.args, "Skill("+s.Name+")") // --allowedTools is last
	}
	return a
}

func (c *Controller) agent() agent {
	if c.Agent != "claude" {
		path := conf.Path(c.dir, c.Agent)
		return agent{name: filepath.Base(path), ext: ".log", command: path, secrets: c.AgentSecrets, env: c.Env, domains: c.WebDomains,
			prompt: func(cmd *exec.Cmd, text string) { cmd.Stdin = strings.NewReader(text) },
			read: func(file string) (string, record) {
				b, _ := os.ReadFile(file)
				return string(b), record{}
			}}
	}
	allowed, tools := []string{"Bash(fixus:*)"}, "Bash"
	for _, d := range c.WebDomains {
		allowed, tools = append(allowed, "WebFetch(domain:"+d+")"), "Bash,WebFetch"
	}
	secrets := []string{"CLAUDE_CODE_OAUTH_TOKEN"}
	if v, _ := c.secretValue(secrets[0]); v == "" {
		secrets[0] = "ANTHROPIC_API_KEY"
	}
	return agent{name: "claude", ext: ".jsonl", command: "claude", secrets: secrets, read: transcript, domains: append([]string{"api.anthropic.com"}, c.WebDomains...),
		args: append([]string{"--model", c.Claude.Model, "--max-turns", fmt.Sprint(c.Claude.MaxTurns), "--tools", tools, "--permission-mode", "dontAsk",
			"--setting-sources", "project", "--strict-mcp-config", "--no-session-persistence", "--output-format", "stream-json", "--verbose",
			"--allowedTools"}, allowed...),
		prompt: func(cmd *exec.Cmd, text string) {
			cmd.Args = append([]string{cmd.Args[0], "-p", text}, cmd.Args[1:]...)
		}}
}

func (c *Controller) runAgent(a agent, work, log, errFile string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	bin := filepath.Join(c.runtime, "bin")
	link := filepath.Join(bin, "fixus") // the first fixus in its PATH is this program
	if now, _ := os.Readlink(link); now != self {
		os.Remove(link)
		if err := os.Symlink(self, link); err != nil {
			return err
		}
	}
	var playbooks []fleet.Playbook
	if a.name == "claude" {
		if playbooks, err = fleet.Load(c.Fleet); err != nil { // the run goes on with the runbook alone
			complain("playbooks", err)
		}
		a = withPlaybooks(a, playbooks)
	}
	ctx, cancel := context.WithTimeout(context.Background(), c.Limits.TimeLimit.Duration)
	defer cancel()
	cmd := exec.CommandContext(ctx, a.command, a.args...)
	text := c.prompt(work)
	if len(playbooks) > 0 {
		text += "\n\nPlaybooks: they are your skills. Before acting on a check, open every skill whose description matches it, and follow it."
	}
	a.prompt(cmd, text)
	cmd.Dir = filepath.Join(c.runtime, "work") // outside $HOME, so no personal CLAUDE.md or AGENTS.md is picked up
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 20 * time.Second
	// Only these variables reach it: no notifier tokens, no SSH key.
	cmd.Env = []string{"FIXUS_INSIDE_RUN=" + work, "HOME=" + conf.Home(), "PATH=" + bin + ":" + os.Getenv("PATH"), "LANG=" + pick(os.Getenv("LANG"), "C.UTF-8")}
	for _, v := range []string{"XDG_RUNTIME_DIR", "XDG_STATE_HOME", "XDG_CONFIG_HOME", "FIXUS_CONFIG_DIR"} {
		if os.Getenv(v) != "" {
			cmd.Env = append(cmd.Env, v+"="+os.Getenv(v))
		}
	}
	for k, v := range a.env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	for _, k := range a.secrets {
		if v, _ := c.secretValue(k); v != "" {
			cmd.Env = append(cmd.Env, k+"="+v)
		}
	}
	if boxed() {
		done, err := c.box(cmd, work, a.domains, playbooks)
		if err != nil {
			return errors.Join(err, sys.Write(errFile, err.Error()+"\n", 0o600))
		}
		defer done()
	} else if len(playbooks) > 0 {
		cmd.Dir = filepath.Join(work, "project")
		if err := fleet.ForAgent(playbooks, cmd.Dir); err != nil {
			return err
		}
	}
	out, err1 := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	errOut, err2 := os.OpenFile(errFile, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	defer out.Close()
	defer errOut.Close()
	cmd.Stdout, cmd.Stderr = out, errOut
	err = cmd.Run()
	if err != nil && cmd.ProcessState == nil {
		fmt.Fprintln(errOut, err)
	}
	return err
}

// noteAction writes down what the agent of a run did: host, action, refused.
func noteAction(work, host, action string, code int) {
	complain("actions", sys.Append(filepath.Join(work, "actions"), fmt.Sprintf("%s\t%s\t%t\n", host, action, code == 2)))
}

func actionsOf(work string) (out []used) {
	for _, l := range sys.Lines(filepath.Join(work, "actions")) {
		if f := strings.Split(l, "\t"); len(f) == 3 {
			refused, _ := strconv.ParseBool(f[2])
			out = append(out, used{Host: f[0], Action: f[1], Refused: refused})
		}
	}
	return out
}

// transcript reads what Claude Code printed: the report and what it cost.
func transcript(file string) (report string, r record) {
	b, _ := os.ReadFile(file)
	for line := range bytes.Lines(b) {
		var e struct {
			Type, Result string
			DurationMS   float64 `json:"duration_ms"`
			NumTurns     int     `json:"num_turns"`
			Cost         float64 `json:"total_cost_usd"`
		}
		if json.Unmarshal(line, &e) == nil && e.Type == "result" {
			report, r.Seconds, r.Turns, r.Cost = e.Result, e.DurationMS/1000, e.NumTurns, e.Cost
		}
	}
	return report, r
}
