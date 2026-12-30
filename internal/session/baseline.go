package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"hato/internal/workspace"
)

// Keep the index view separate: a fix can be staged while the file on disk
// still has the original bug, or vice versa.
type Baseline struct {
	Files string `json:"files"`
	Index string `json:"index"`
	Pack  bool   `json:"pack,omitempty"`
}

// Only called on an isolated copy, before any reviewer can change it. Using
// a second index preserves partial staging, intent-to-add and the real status.
func captureTrees(ctx context.Context, dir string) (Baseline, error) {
	var b Baseline
	index := filepath.Join(dir, ".git", "index")
	tmp := filepath.Join(filepath.Dir(dir), "snapshot.index")
	if info, err := os.Lstat(index); err == nil {
		if !info.Mode().IsRegular() {
			return b, errors.New("cannot snapshot redirected Git index")
		}
		if err := workspace.CopyEntry(ctx, index, tmp); err != nil {
			return b, err
		}
	} else if !os.IsNotExist(err) {
		return b, err
	}
	defer os.Remove(tmp)
	run := func(args ...string) (string, error) {
		cmd := workspace.GitCommand(ctx, dir, args...)
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+tmp)
		return workspace.GitOutput(ctx, cmd, args[0])
	}
	var err error
	b.Index, err = run("write-tree")
	if err != nil {
		return b, err
	}
	if _, err := run("add", "-A"); err != nil {
		return b, err
	}
	b.Files, err = run("write-tree")
	return b, err
}

// The next copy supplies committed objects. Save just the additional trees
// and blobs from the two views. Exclude the HEAD *tree*, not the commit:
// pack-objects is walking trees, without a commit graph. Unborn HEADs have
// no objects to exclude.
func SaveBaseline(ctx context.Context, dir, state string, committed bool) (Baseline, error) {
	if committed {
		// A revision review excludes all local changes, even if checkout
		// filters or ignored artifacts make the copy appear dirty.
		head, err := workspace.Git(ctx, dir, "rev-parse", "--verify", "HEAD^{tree}")
		return Baseline{Files: head, Index: head}, err
	}
	b, err := captureTrees(ctx, dir)
	if err != nil {
		return b, err
	}
	revs := b.Files + "\n" + b.Index + "\n"
	head, err := workspace.Git(ctx, dir, "rev-parse", "--revs-only", "HEAD^{tree}")
	if err != nil {
		return b, err
	}
	if head != "" {
		if b.Files == head && b.Index == head {
			return b, nil
		}
		revs += "^" + head + "\n"
	}
	pack, err := os.OpenFile(filepath.Join(state, "baseline.pack"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return b, err
	}
	cmd := workspace.GitCommand(ctx, dir, "pack-objects", "--revs", "--stdout")
	cmd.Stdin, cmd.Stdout = strings.NewReader(revs), pack
	_, err = workspace.GitOutput(ctx, cmd, "pack-objects")
	b.Pack = true
	return b, errors.Join(err, pack.Close())
}

var objectID = regexp.MustCompile(`^([a-f0-9]{40}|[a-f0-9]{64})$`)

// Expose an exact, locally runnable diff without injecting a patch into the
// prompt or applying anything to the source or to the new working tree.
func (b Baseline) VerificationScope(ctx context.Context, dir, state string) (string, error) {
	if !objectID.MatchString(b.Files) || !objectID.MatchString(b.Index) {
		return "", errors.New("invalid review baseline")
	}
	if b.Pack {
		f, err := os.Open(filepath.Join(state, "baseline.pack"))
		if err != nil {
			return "", err
		}
		defer f.Close()
		cmd := workspace.GitCommand(ctx, dir, "unpack-objects", "-q")
		cmd.Stdin = f
		if _, err = workspace.GitOutput(ctx, cmd, "unpack-objects"); err != nil {
			return "", err
		}
	}
	now, err := captureTrees(ctx, dir)
	if err != nil {
		return "", err
	}
	scope := "Verify the fixes in this refreshed working copy. Re-read the current files. The following Git trees compare the original review with the current snapshot, including subsequent commits."
	diff := func(label, before, after string) error {
		args := []string{"diff", "--no-ext-diff", "--no-textconv", "--shortstat", before, after, "--"}
		stat, err := workspace.Git(ctx, dir, args...)
		if err != nil {
			return fmt.Errorf("cannot compare with the original review: %w", err)
		}
		if before == after {
			stat = "no change"
		}
		scope += fmt.Sprintf("\n%s (%s): run `git diff --no-ext-diff --no-textconv %s %s --`.", label, strings.TrimSpace(stat), before, after)
		return nil
	}
	if err := diff("Files on disk including non-ignored new files", b.Files, now.Files); err != nil {
		return "", err
	}
	if b.Index != b.Files || now.Index != now.Files {
		if err := diff("Index (staged contents)", b.Index, now.Index); err != nil {
			return "", err
		}
	}
	return scope + "\nInspect both staged and working files where they differ. Check dirty submodules in their own directories. Do not assume unrelated changes are fixes.", nil
}
