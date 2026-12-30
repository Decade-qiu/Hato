package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"syscall"
	"time"

	"hato/internal/agent"
	"hato/internal/config"
	"hato/internal/workspace"
)

const Retention = 7 * 24 * time.Hour

var (
	ValidID       = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	reviewDirName = regexp.MustCompile(`^review-[0-9]+$`)
)

type RunRecord struct {
	Timestamp string         `json:"timestamp"`
	Command   string         `json:"command"`
	Prompt    string         `json:"prompt"`
	Results   []agent.Result `json:"results"`
}

// One private directory per review. The native clients own their transcripts;
// review.json records the assembled prompts and results for local inspection.
// The directory name is random and stable, never derived from a session ID.
type Review struct {
	Repo      string                      `json:"repo"`
	Command   string                      `json:"command"`
	Sessions  map[string]string           `json:"sessions"` // native ID -> CLI
	Providers map[string]config.Selection `json:"providers,omitempty"`
	Base      Baseline                    `json:"baseline"`
	Runs      []RunRecord                 `json:"runs,omitempty"`

	dir  string
	lock *os.File
}

func NewTemporary(repo, command, dir string) *Review {
	return &Review{Repo: repo, Command: command, dir: dir}
}

func (s *Review) Dir() string  { return s.dir }
func (s *Review) Locked() bool { return s.lock != nil }

func (s *Review) Close() error {
	if s.lock == nil {
		return nil
	}
	return s.lock.Close()
}

func StateDirectory(repo string) (string, error) {
	parent := os.Getenv("HATO_STATE_DIR")
	if parent == "" {
		parent = os.Getenv("XDG_STATE_HOME")
		if parent == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			parent = filepath.Join(home, ".local", "state")
		}
		parent = filepath.Join(parent, "hato")
	}
	if !filepath.IsAbs(parent) {
		return "", errors.New("use an absolute path for Hato state")
	}
	// The store itself must be a real directory, even when the user has
	// configured a symlink to the parent volume.
	dir := filepath.Join(workspace.CachePath(parent), "reviews-v1")
	if repo != "" && workspace.Inside(repo, dir) {
		return "", errors.New("set HATO_STATE_DIR outside the repository")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("expected a private state directory (0700): %s", dir)
	}
	return dir, nil
}

// An advisory lock covers all agents in a review, including preparation,
// cleanup and forget. The kernel releases it even after an unclean exit.
func Lock(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errors.New("review is busy, retry when the other command finishes")
		}
		return nil, err
	}
	return f, nil
}

// Touching the disposable work directory refreshes its parent's mtime.
// Pruning only considers Hato's own run directories, never the CLI history.
func ScanReviews(parent, id string) (string, error) {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return "", err
	}
	var found string
	for _, entry := range entries {
		if !entry.IsDir() || !reviewDirName.MatchString(entry.Name()) {
			continue
		}
		dir := filepath.Join(parent, entry.Name())
		if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > Retention {
			if lock, err := Lock(dir); err == nil {
				if current, err := lock.Stat(); err == nil && time.Since(current.ModTime()) > Retention {
					_ = workspace.Cleanup(dir)
				}
				lock.Close()
			}
			continue
		}
		if id == "" {
			continue
		}
		var meta struct {
			Sessions map[string]string `json:"sessions"`
		}
		if data, err := os.ReadFile(filepath.Join(dir, "review.json")); err == nil &&
			json.Unmarshal(data, &meta) == nil && meta.Sessions[id] != "" {
			if found != "" {
				return "", fmt.Errorf("ambiguous review session %q", id)
			}
			found = dir
		}
	}
	if id != "" && found == "" {
		return "", fmt.Errorf("unknown or expired Hato review session %q, start a new review", id)
	}
	return found, nil
}

func New(repo, command string) (*Review, error) {
	parent, err := StateDirectory(repo)
	if err != nil {
		return nil, err
	}
	if _, err := ScanReviews(parent, ""); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(parent, "review-")
	if err != nil {
		return nil, err
	}
	lock, err := Lock(dir)
	if err != nil {
		_ = os.Remove(dir)
		return nil, err
	}
	return &Review{Repo: repo, Command: command, dir: dir, lock: lock}, nil
}

func (s *Review) read(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, "review.json"))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, s)
}

func (s *Review) write() error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		return err
	}
	f, err := os.CreateTemp(s.dir, "metadata-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(buf.Bytes())
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(s.dir, "review.json"))
}

func Load(sessions, requestedAgents []string) (*Review, []string, error) {
	parent, err := StateDirectory("")
	if err != nil {
		return nil, nil, err
	}
	dir, err := ScanReviews(parent, sessions[0])
	if err != nil {
		return nil, nil, err
	}
	lock, err := Lock(dir)
	if err != nil {
		return nil, nil, err
	}
	s := &Review{dir: dir, lock: lock}
	// Re-read under the lock in case a concurrent forget removed a session.
	if err := s.read(dir); err != nil {
		lock.Close()
		return nil, nil, err
	}
	var agents []string
	for _, id := range sessions {
		name := s.Sessions[id]
		if name == "" || config.AgentName(name) != name {
			lock.Close()
			return nil, nil, fmt.Errorf("session %q does not belong to this review", id)
		}
		if len(requestedAgents) != 0 && name != requestedAgents[0] {
			lock.Close()
			return nil, nil, fmt.Errorf("session %q belongs to %s, not %s", id, name, requestedAgents[0])
		}
		agents = append(agents, name)
	}
	return s, agents, nil
}

func (s *Review) Forget(ids []string) error {
	for _, id := range ids {
		delete(s.Providers, s.Sessions[id])
		delete(s.Sessions, id)
	}
	if len(s.Sessions) == 0 {
		return workspace.Cleanup(s.dir)
	}
	return s.write()
}

func (s *Review) CheckSource(ctx context.Context, command, repo, plan string, reuse []string) error {
	switch s.Command {
	case "review-plan":
		if plan == "" {
			return errors.New("verify a revised plan with --plan FILE or --plan -")
		}
		if s.Repo == "" {
			if repo != "" || len(reuse) != 0 {
				return errors.New("this plan was reviewed without a repository")
			}
			return nil
		}
	case "review-code":
		if s.Repo == "" || plan != "" {
			return errors.New("code verification requires a repository and does not accept --plan")
		}
	default:
		return errors.New("invalid saved review type")
	}
	if repo == "" {
		repo = s.Repo
	}
	root, err := workspace.Repository(ctx, repo, command, reuse)
	if err != nil {
		return err
	}
	if root != s.Repo || workspace.Inside(root, s.dir) {
		return fmt.Errorf("verification requires the original repository %q", s.Repo)
	}
	return nil
}

func (s *Review) Remember(prompt string, results []agent.Result) error {
	s.Sessions = make(map[string]string)
	s.Providers = make(map[string]config.Selection)
	for _, r := range results {
		if !r.OK || !ValidID.MatchString(r.SessionID) {
			continue
		}
		if _, duplicate := s.Sessions[r.SessionID]; duplicate {
			return fmt.Errorf("duplicate native session ID %q", r.SessionID)
		}
		s.Sessions[r.SessionID] = r.Agent
		if r.Selection != (config.Selection{}) {
			s.Providers[r.Agent] = r.Selection
		}
	}
	saved := slices.Clone(results)
	for i := range saved {
		r := &saved[i]
		if r.OK {
			r.CanVerify = s.Sessions[r.SessionID] == r.Agent
			if !r.CanVerify {
				r.Warn("verify unavailable: CLI did not report a usable native session ID")
			}
		}
	}
	if len(s.Sessions) != 0 {
		s.Runs = []RunRecord{{
			Timestamp: time.Now().Format(time.RFC3339),
			Command:   s.Command,
			Prompt:    prompt,
			Results:   saved,
		}}
		if err := s.write(); err != nil {
			return err
		}
	}
	copy(results, saved)
	return nil
}

func (s *Review) RecordRun(command, prompt string, results []agent.Result) error {
	s.Runs = append(s.Runs, RunRecord{
		Timestamp: time.Now().Format(time.RFC3339),
		Command:   command,
		Prompt:    prompt,
		Results:   slices.Clone(results),
	})
	return s.write()
}
