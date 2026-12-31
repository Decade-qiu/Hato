package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"hato/internal/config"
	"hato/internal/workspace"
)

// All three CLIs read stdin. Plan text stays out of process listings and
// isn't constrained by the OS limit on individual command-line arguments.
func Command(ctx context.Context, agent, prompt, session string, choice config.Selection) *exec.Cmd {
	var args []string
	if choice.Model != "" {
		args = append(args, "--model", choice.Model)
	}
	if choice.Effort != "" {
		args = append(args, "--effort", choice.Effort)
	}
	switch agent {
	case "codex":
		args = append([]string{"exec", "--dangerously-bypass-approvals-and-sandbox", "--json", "--color", "never"}, args...)
		if session != "" {
			// --color is an exec option, not a resume option.
			args = append(args, "resume", session)
		}
		args = append(args, "-")
	case "claude":
		args = append([]string{"-p", "--output-format", "json", "--dangerously-skip-permissions",
			"--settings", `{"sandbox":{"enabled":false}}`}, args...)
		if session != "" {
			args = append(args, "--resume", session)
		}
	case "agy":
		// Auto mode can enable the terminal sandbox independently of the toggle.
		args = append([]string{"--dangerously-skip-permissions", "--settings", `{"enableTerminalSandbox":false,"agentMode":""}`,
			"--input-format", "stream-json", "--output-format", "stream-json"}, args...)
		if session != "" {
			args = append(args, "--conversation", session)
		}
		content, _ := json.Marshal(prompt)
		prompt = `{"event":"user","message":{"content":` + string(content) + "}}\n"
	}
	cmd := exec.CommandContext(ctx, agent, args...)
	cmd.Stdin = strings.NewReader(prompt)
	return cmd
}

type Result struct {
	config.Selection
	SessionID   string `json:"session_id,omitempty"`
	CanVerify   bool   `json:"can_verify"`
	VerifyRound int    `json:"verify_round,omitempty"`
	VerifyLimit string `json:"verify_limit,omitempty"`
	Agent       string `json:"agent"`
	OK          bool   `json:"ok"`
	Review      string `json:"review,omitempty"`
	Error       string `json:"error,omitempty"`
	Warning     string `json:"warning,omitempty"`
	DurationMS  int64  `json:"duration_ms"`
}

func (r *Result) Warn(message string) {
	r.Warning = strings.TrimSpace(r.Warning + "\n" + message)
}

func (r *Result) CheckVerification(id string) {
	// Never accept a fresh thread as a verification of a saved one.
	if r.OK && r.SessionID != id {
		r.Error = fmt.Sprintf("expected resumed session %q, CLI reported %q", id, r.SessionID)
		r.OK, r.Review = false, ""
	}
	r.SessionID = id
}

// Drain verbose tool traces even after hitting the capture limit.
type capture struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *capture) Write(p []byte) (int, error) {
	n := min(len(p), c.limit-c.buf.Len())
	c.buf.Write(p[:n])
	c.truncated = c.truncated || n < len(p)
	return len(p), nil
}

// Keep the end of stderr for diagnostics, but remember denials from the
// entire stream. Scan enough overlap to catch a marker split across writes.
type diagnostics struct {
	buf    bytes.Buffer
	denied bool
}

func (d *diagnostics) Write(p []byte) (int, error) {
	const denied = "Command denied by sandbox"
	const blocked = "sandbox_apply: Operation not permitted"
	start := max(0, d.buf.Len()-max(len(denied), len(blocked))+1)
	d.buf.Write(p)
	data := d.buf.Bytes()[start:]
	d.denied = d.denied || bytes.Contains(data, []byte(denied)) || bytes.Contains(data, []byte(blocked))
	d.buf.Next(max(0, d.buf.Len()-8192))
	return len(p), nil
}

// Stop ordinary child processes as well as the CLI on timeout or cancellation.
func runCLI(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	return err
}

func Invoke(ctx context.Context, agent, src, dir, prompt, session string, choice config.Selection, timeout time.Duration) (r Result) {
	r.Agent = agent
	r.Selection = choice
	start := time.Now()
	defer func() { r.DurationMS = time.Since(start).Milliseconds() }()
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	tmp := filepath.Join(filepath.Dir(dir), agent+"-tmp")
	if err := os.Mkdir(tmp, 0700); err != nil {
		r.Error = err.Error()
		return
	}
	cmd := Command(ctx, agent, prompt, session, choice)
	cmd.Dir = dir
	env, err := workspace.AgentEnv(src, dir, tmp)
	if err != nil {
		r.Error = err.Error()
		return
	}
	cmd.Env = env
	out, diag := &capture{limit: 32 << 20}, &diagnostics{}
	cmd.Stdout, cmd.Stderr = out, diag
	err = runCLI(cmd)
	// Parse even a failed run so that a session opened before an error or
	// timeout remains discoverable after we remove its working directory.
	parseErr := r.readOutput(out.buf.Bytes())
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		r.Error = "timed out after " + timeout.String()
	case ctx.Err() != nil:
		r.Error = ctx.Err().Error()
	case out.truncated:
		r.Error = "CLI output exceeds 32 MiB"
	case err != nil:
		r.Error = err.Error()
		detail := strings.TrimSpace(strings.ReplaceAll(diag.buf.String(), prompt, "[review input]"))
		if parseErr != nil && out.buf.Len() > 0 {
			// An incomplete event stream can still have the cause on stderr.
			reason := strings.ReplaceAll(parseErr.Error(), prompt, "[review input]")
			if reason != detail {
				r.Error += ": " + reason[:min(len(reason), 8192)]
			}
		} else if detail == "" && agent == "claude" {
			detail = r.Review
		}
		if detail != "" {
			r.Error += ": " + detail[:min(len(detail), 8192)]
		}
	case parseErr != nil:
		r.Error = parseErr.Error()
	default:
		if agent == "agy" && r.Warning == "" {
			r.Warning = strings.TrimSpace(diag.buf.String())
		}
		if diag.denied {
			r.Warn("A command was denied by the execution environment. Check which commands ran.")
		}
		r.Review = strings.TrimSpace(r.Review)
		if r.Review == "" {
			r.Error = "CLI returned an empty review"
			if r.Warning != "" {
				r.Error += ": " + r.Warning
				r.Warning = ""
			}
		} else {
			r.OK = true
		}
	}
	if !r.OK {
		r.Review = ""
	}
	return
}
