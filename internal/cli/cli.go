package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"hato/internal/agent"
	"hato/internal/config"
	"hato/internal/review"
	"hato/internal/session"
)

type options struct {
	review.Request
	json bool
}

func (o *options) applyConfig(c config.Config, set map[string]bool) {
	if !set["json"] {
		o.json = c.JSON
	}
	if o.Command == "model list" || o.Command == "forget" {
		return
	}
	if !set["timeout"] && c.Timeout != "" {
		o.Timeout, _ = time.ParseDuration(c.Timeout)
	}
	o.InstructionsPrefix = c.Instructions
	if o.Command == "verify" {
		// The original review selects both the CLIs and their model defaults.
		return
	}
	if !set["no-save"] {
		o.NoSave = c.NoSave
	}
	if len(o.Agents) == 0 {
		o.Agents = c.Agents
	}
	o.Providers = c.Providers
}

func parse(args []string) (options, error) {
	o := options{
		Request: review.Request{
			Models:  make(config.Overrides),
			Efforts: make(config.Overrides),
		},
	}
	var configFile string
	fs := flag.NewFlagSet("hato", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&configFile, "config", "", "")
	fs.Func("model", "", func(s string) error { return o.Models.Add("model", s) })
	fs.Func("effort", "", func(s string) error { return o.Efforts.Add("effort", s) })
	fs.StringVar(&o.Repo, "repo", "", "")
	fs.StringVar(&o.Base, "base", "", "")
	fs.StringVar(&o.Commit, "commit", "", "")
	fs.StringVar(&o.Plan, "plan", "", "")
	fs.StringVar(&o.Prompt, "prompt", "", "")
	fs.DurationVar(&o.Timeout, "timeout", 20*time.Minute, "")
	fs.BoolVar(&o.json, "json", false, "")
	fs.BoolVar(&o.NoSave, "no-save", false, "")
	fs.Func("session-id", "", func(s string) error {
		o.Sessions = append(o.Sessions, s)
		return nil
	})
	fs.Func("reuse", "", func(s string) error {
		o.Reuse = append(o.Reuse, s)
		return nil
	})
	// Interleave positional arguments and flags so session IDs keep their
	// input order even when --session-id and bare IDs are mixed.
	var inputErr error
	seen := make(map[string]bool)
	var unknown string
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return o, err
			}
			// Keep processing format and config flags after a bad value so
			// callers still get a machine-readable error. Never run the task.
			inputErr = err
			if fs.NArg() >= len(args) {
				break
			}
			args = fs.Args()
			continue
		}
		if fs.NArg() == 0 {
			break
		}
		word := fs.Arg(0)
		args = fs.Args()[1:]
		switch word {
		case "list":
			if o.Command == "model" {
				o.Command = "model list"
				continue
			}
		case "review-code", "review-plan", "verify", "forget", "model":
			if o.Command != "" {
				inputErr = errors.New("choose only one command")
			}
			o.Command = word
			continue
		}
		for _, name := range strings.Split(word, ",") {
			name = strings.TrimSpace(name)
			agentName := config.AgentName(name)
			if agentName == "" {
				unknown = name
				o.Sessions = append(o.Sessions, name)
				continue
			}
			if seen[agentName] {
				inputErr = fmt.Errorf("duplicate agent %q", agentName)
			}
			seen[agentName] = true
			o.Agents = append(o.Agents, agentName)
		}
	}
	set := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	c, err := config.Load(configFile)
	if err != nil {
		return o, err
	}
	o.applyConfig(c, set)
	if inputErr != nil {
		return o, inputErr
	}
	// An empty shell variable must not silently select a different input.
	for _, name := range []string{"config", "repo", "base", "commit", "plan"} {
		if set[name] && fs.Lookup(name).Value.String() == "" {
			return o, fmt.Errorf("--%s requires a non-empty value", name)
		}
	}
	if o.Command == "model list" || o.Command == "forget" {
		for name := range set {
			if name == "json" || name == "config" || (o.Command == "model list" && name == "timeout") || (o.Command == "forget" && name == "session-id") {
				continue
			}
			return o, fmt.Errorf("--%s is not available for %s", name, o.Command)
		}
	}
	resuming := o.Command == "verify" || o.Command == "forget"
	switch {
	case !resuming && unknown != "":
		return o, fmt.Errorf("unknown agent or command %q", unknown)
	case resuming && len(o.Sessions) == 0:
		return o, fmt.Errorf("%s requires a session ID from a previous review", o.Command)
	case resuming && len(o.Agents) != 0 && (len(o.Agents) != 1 || len(o.Sessions) != 1):
		return o, errors.New("provide session IDs only when selecting multiple reviewers")
	case !resuming && len(o.Sessions) > 0:
		return o, errors.New("--session-id requires verify or forget")
	case o.Command == "model":
		return o, errors.New("use hato model list [AGENT...]")
	case o.Command == "model list":
		if len(o.Agents) == 0 {
			o.Agents = []string{"codex", "agy", "claude"}
		}
		if !set["timeout"] {
			o.Timeout = 20 * time.Second
		}
		if o.Timeout <= 0 {
			return o, errors.New("--timeout must be positive")
		}
		return o, nil
	case !resuming && (o.Command == "" || len(o.Agents) == 0):
		return o, errors.New("specify review-code or review-plan and at least one agent")
	case resuming && o.NoSave:
		return o, errors.New("--no-save requires review-code or review-plan")
	case o.Timeout <= 0:
		return o, errors.New("--timeout must be positive")
	case o.Base != "" && o.Commit != "":
		return o, errors.New("choose either --base or --commit")
	case o.Command == "review-code" && o.Plan != "":
		return o, errors.New("--plan requires review-plan or verify")
	case o.Command != "review-code" && (o.Base != "" || o.Commit != ""):
		return o, errors.New("--base and --commit require review-code")
	case o.Command == "review-plan" && o.Plan == "" && strings.TrimSpace(o.Prompt) == "":
		return o, errors.New("provide a plan with --plan FILE, --plan - or --prompt TEXT")
	case o.Plan == "-" && o.Prompt == "-":
		return o, errors.New("only one input can use stdin")
	}
	if !resuming {
		o.Providers, err = config.SelectModels(o.Agents, o.Providers, o.Models, o.Efforts)
		return o, err
	}
	ids := make(map[string]bool)
	for _, id := range o.Sessions {
		if !session.ValidID.MatchString(id) || ids[id] {
			return o, fmt.Errorf("invalid or duplicate session ID %q", id)
		}
		ids[id] = true
	}
	return o, nil
}

func readText(r io.Reader) (string, error) {
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return "", err
	}
	if len(data) > limit {
		return "", errors.New("input exceeds 4 MiB")
	}
	s := string(data)
	if !utf8.ValidString(s) || strings.ContainsRune(s, 0) || strings.TrimSpace(s) == "" {
		return "", errors.New("expected non-empty UTF-8 text")
	}
	return s, nil
}

func (o *options) readInputs(stdin io.Reader) error {
	var err error
	if o.Prompt == "-" {
		o.Prompt, err = readText(stdin)
		if err != nil {
			return fmt.Errorf("--prompt: %w", err)
		}
	}
	if o.Command == "review-plan" || o.Plan != "" {
		switch o.Plan {
		case "":
			o.Plan, o.Prompt = o.Prompt, ""
		case "-":
			o.Plan, err = readText(stdin)
		default:
			f, openErr := os.Open(o.Plan)
			if openErr != nil {
				return openErr
			}
			defer f.Close()
			o.Plan, err = readText(f)
		}
		if err != nil {
			return fmt.Errorf("--plan: %w", err)
		}
	}
	return nil
}

type Report struct {
	Command string         `json:"command,omitempty"`
	Results []agent.Result `json:"results,omitempty"`
	Error   string         `json:"error,omitempty"`
}

func Run(ctx context.Context, args []string, in io.Reader, out, stderr io.Writer) int {
	o, err := parse(args)
	if errors.Is(err, flag.ErrHelp) || len(args) == 0 {
		fmt.Fprint(out, usageFor(o.Command))
		return 0
	}
	if err == nil && o.Command == "model list" {
		return listModels(ctx, o, out, stderr)
	}
	r := Report{Command: o.Command}
	if err == nil {
		err = o.readInputs(in)
	}
	code := 2
	if err == nil {
		code = 0
		r.Results, err = review.Run(ctx, o.Request, stderr)
		if errors.Is(err, config.ErrSelection) {
			code = 2
		} else if err != nil {
			code = 1
		}
		for _, item := range r.Results {
			if !item.OK {
				code = 1
			} else if code == 0 && o.Command == "verify" && item.Verdict != "verified" {
				code = 3
			}
		}
	}
	if err != nil {
		r.Error = err.Error()
		if code == 2 {
			r.Error += " (see " + strings.TrimSpace("hato "+o.Command) + " -h)"
		}
	}
	if o.json {
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		if err := enc.Encode(r); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	} else {
		for _, item := range r.Results {
			if item.SessionID != "" {
				fmt.Fprintf(stderr, "hato [%s] session %s\n", item.Agent, item.SessionID)
			}
			if item.OK {
				title := item.Agent
				if item.Verdict != "" {
					title += " (" + item.Verdict + ")"
				}
				fmt.Fprintf(out, "## %s\n\n%s\n\n", title, item.Review)
				if item.Warning != "" {
					fmt.Fprintf(stderr, "hato [%s] %s\n", item.Agent, item.Warning)
				}
			} else {
				fmt.Fprintf(stderr, "hato [%s] %s\n", item.Agent, item.Error)
			}
		}
		if o.Command == "forget" && err == nil {
			fmt.Fprintln(stderr, "hato: removed local verification state for", strings.Join(o.Sessions, ", "))
		}
		if r.Error != "" {
			fmt.Fprintln(stderr, "hato:", r.Error)
		}
	}
	if ctx.Err() != nil {
		return 130
	}
	return code
}
