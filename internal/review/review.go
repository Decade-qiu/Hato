package review

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"hato/internal/agent"
	"hato/internal/config"
	"hato/internal/session"
	"hato/internal/workspace"
)

type Request struct {
	Command      string
	Repo         string
	Base         string
	Commit       string
	Plan         string
	Prompt       string
	Agents       []string
	Reuse        []string
	Sessions     []string
	Timeout      time.Duration
	NoSave       bool
	Guidelines   config.Instructions
	VerifyLimits config.VerifyLimits
	Models       config.Overrides
	Efforts      config.Overrides
	Providers    map[string]config.Selection
}

func (r Request) Instructions(scope string) string {
	var sections []string
	if strings.TrimSpace(r.Prompt) != "" {
		sections = append(sections, "## Review Focus\n"+strings.TrimRight(r.Prompt, "\r\n"))
	}
	if r.Plan != "" {
		scope += "\n\n" + strings.TrimRight(r.Plan, "\r\n")
	}
	sections = append(sections, "## Target Scope\n"+scope)
	guidelines := r.Guidelines.Review
	if r.Command == "verify" {
		guidelines = r.Guidelines.Verify
	}
	if strings.TrimSpace(guidelines) != "" {
		sections = append(sections, "## General Guidelines\n"+strings.TrimRight(guidelines, "\r\n"))
	}
	return strings.Join(sections, "\n\n")
}

func temporaryReview(root string) (string, error) {
	parent, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", err
	}
	parent, err = filepath.EvalSymlinks(parent)
	if err != nil {
		return "", err
	}
	if root != "" && workspace.Inside(root, parent) {
		// A full clone must never include its own temporary destination.
		parent, err = filepath.EvalSymlinks("/tmp")
		if err != nil || workspace.Inside(root, parent) {
			return "", errors.New("set TMPDIR to a directory outside the repository")
		}
	}
	return os.MkdirTemp(parent, "hato-")
}

func Run(ctx context.Context, req Request, progress io.Writer) (results []agent.Result, err error) {
	if os.Getenv("HATO_REVIEW") == "1" {
		return nil, errors.New("nested Hato reviews are disabled")
	}
	var s *session.Review
	var pending []agent.Result
	var saveErr error
	if len(req.Sessions) > 0 {
		var agents []string
		s, agents, err = session.Load(req.Sessions, req.Agents)
		if err != nil {
			return nil, err
		}
		req.Agents = agents
		defer s.Close()
		if req.Command == "forget" {
			return nil, s.Forget(req.Sessions)
		}
		pending, err = s.NextVerification(req.Sessions)
		if err != nil {
			return nil, err
		}
		req.Providers, err = config.SelectModels(req.Agents, s.Providers, req.Models, req.Efforts)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", config.ErrSelection, err)
		}
		if err := s.CheckSource(ctx, req.Command, req.Repo, req.Plan, req.Reuse); err != nil {
			return nil, err
		}
	} else {
		var root string
		root, err = workspace.Repository(ctx, req.Repo, req.Command, req.Reuse)
		if err != nil {
			return nil, err
		}
		if !req.NoSave {
			s, saveErr = session.New(root, req.Command)
		}
		if s == nil {
			// A read-only state directory must not break one-shot reviews.
			dir, err := temporaryReview(root)
			if err != nil {
				return nil, err
			}
			s = session.NewTemporary(root, req.Command, dir)
		} else {
			defer s.Close()
		}
		defer func() {
			if len(s.Sessions) == 0 || saveErr != nil {
				err = errors.Join(err, workspace.Cleanup(s.Dir()))
			}
		}()
	}

	fmt.Fprintf(progress, "hato [%s] preparing workspaces for %s\n", req.Command, strings.Join(req.Agents, ", "))
	runDir := filepath.Join(s.Dir(), "work")
	if req.Command == "verify" {
		// The previous process may have been killed before cleanup.
		if err := workspace.Cleanup(runDir); err != nil {
			return nil, err
		}
	}
	if err := os.Mkdir(runDir, 0700); err != nil {
		return nil, err
	}
	defer func() {
		if cleanup := workspace.Cleanup(runDir); cleanup != nil {
			err = errors.Join(err, fmt.Errorf("cleanup: %w", cleanup))
		}
	}()

	// Freeze one image before any CLI starts. Each agent, including the first,
	// gets its own independent copy of the same files and Git state.
	first := filepath.Join(runDir, req.Agents[0])
	scope, err := workspace.Snapshot(ctx, s.Repo, first, workspace.SnapshotOptions{
		Command: req.Command,
		Base:    req.Base,
		Commit:  req.Commit,
		Reuse:   req.Reuse,
	})
	if err != nil {
		return nil, err
	}
	switch {
	case req.Command == "verify" && s.Command == "review-plan":
		scope = "Verify the earlier findings against this revised plan."
	case req.Command == "verify":
		scope, err = s.Base.VerificationScope(ctx, first, s.Dir())
		if err != nil {
			return nil, fmt.Errorf("verify: %w", err)
		}
	case req.Command == "review-code" && s.Locked():
		s.Base, saveErr = session.SaveBaseline(ctx, first, s.Dir(), req.Base != "" || req.Commit != "")
	}
	for _, name := range req.Agents[1:] {
		if err := workspace.CloneTree(ctx, first, filepath.Join(runDir, name)); err != nil {
			return nil, err
		}
	}
	prompt := req.Instructions(scope)
	if req.Command == "verify" {
		if err := s.StartVerification(prompt, pending); err != nil {
			return nil, fmt.Errorf("cannot reserve verify round: %w", err)
		}
	}
	results = runAgents(ctx, req, s.Repo, runDir, prompt, progress)
	if req.Command != "verify" && s.Locked() && saveErr == nil {
		s.VerifyLimits = req.VerifyLimits
		saveErr = s.Remember(prompt, results)
	} else if req.Command == "verify" && s.Locked() {
		if recordErr := s.FinishVerification(results); recordErr != nil {
			for i := range results {
				results[i].Warn("failed to update review record: " + recordErr.Error())
			}
		}
	}
	if saveErr != nil {
		for i := range results {
			results[i].Warn("verify unavailable: " + saveErr.Error())
		}
	}
	return results, nil
}

func runAgents(ctx context.Context, req Request, repo, runDir, prompt string, progress io.Writer) []agent.Result {
	results := make([]agent.Result, len(req.Agents))
	finished := make(chan string, len(req.Agents))
	for i, name := range req.Agents {
		go func() {
			var id string
			if req.Command == "verify" {
				id = req.Sessions[i]
			}
			dir := filepath.Join(runDir, name)
			results[i] = agent.Invoke(ctx, name, repo, dir, prompt, id, req.Providers[name], req.Timeout)
			if id != "" {
				results[i].CheckVerification(id)
			}
			results[i].RelativePaths(dir)
			finished <- name
		}()
	}
	waitForAgents(progress, req.Command, req.Agents, finished)
	return results
}
