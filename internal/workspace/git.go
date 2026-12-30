package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type SnapshotOptions struct {
	Command string
	Base    string
	Commit  string
	Reuse   []string
}

// All setup commands use explicit working directories. Source-side queries
// must not refresh the index, trigger hooks, or fetch missing objects.
func Git(ctx context.Context, dir string, args ...string) (string, error) {
	return GitOutput(ctx, GitCommand(ctx, dir, args...), args[0])
}

func GitCommand(ctx context.Context, dir string, args ...string) *exec.Cmd {
	opts := []string{"--no-optional-locks", "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "submodule.recurse=false"}
	cmd := exec.CommandContext(ctx, "git", append(opts, args...)...)
	cmd.Dir = dir
	cmd.Env = append(Environment(dir), "LC_ALL=C", "GIT_NO_LAZY_FETCH=1", "GIT_LFS_SKIP_SMUDGE=1")
	return cmd
}

func GitOutput(ctx context.Context, cmd *exec.Cmd, name string) (string, error) {
	var diag bytes.Buffer
	cmd.Stderr = &diag
	var out bytes.Buffer
	if cmd.Stdout == nil {
		cmd.Stdout = &out
	}
	err := cmd.Run()
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("git %s: %w %s", name, err, strings.TrimSpace(diag.String()))
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}

func Repository(ctx context.Context, repo, command string, reuse []string) (string, error) {
	dir, err := filepath.Abs(repo)
	if err != nil {
		return "", err
	}
	root, err := Git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		if command == "review-plan" && repo == "" && len(reuse) == 0 && strings.Contains(err.Error(), "not a git repository") {
			// A standalone plan should never pull in unrelated files from cwd.
			return "", nil
		}
		return "", err
	}
	return filepath.EvalSymlinks(root)
}

func Snapshot(ctx context.Context, src, dst string, opts SnapshotOptions) (string, error) {
	const plan = "Review the following plan."
	if src == "" {
		if err := os.Mkdir(dst, 0700); err != nil {
			return "", err
		}
		_, err := Git(ctx, dst, "init", "-q", "--template=")
		return plan, err
	}
	for _, dir := range opts.Reuse {
		if err := checkReuse(ctx, src, dir); err != nil {
			return "", fmt.Errorf("--reuse %q: %w", dir, err)
		}
	}
	if opts.Base == "" && opts.Commit == "" {
		// Copy the actual filesystem, including local config, ignored files,
		// empty directories, submodules, caches, hooks and Git metadata.
		if err := CloneTree(ctx, src, dst); err != nil {
			return "", err
		}
		if err := prepareTree(ctx, src, dst, true); err != nil {
			return "", err
		}
		if opts.Command == "review-plan" {
			return plan, nil
		}
		return "Review the staged, unstaged and untracked changes in this Git working tree.", nil
	}

	ref := opts.Commit
	if opts.Base != "" {
		ref = "HEAD"
	}
	sha, err := resolve(ctx, src, ref)
	if err != nil {
		return "", err
	}
	if err := checkoutRevision(ctx, src, dst, sha); err != nil {
		return "", err
	}
	if err := prepareTree(ctx, src, dst, false); err != nil {
		return "", err
	}
	if opts.Base == "" {
		return "Review the changes introduced by commit " + sha + ".", nil
	}
	base, err := resolve(ctx, src, opts.Base)
	if err != nil {
		return "", err
	}
	start, err := Git(ctx, dst, "merge-base", base, sha)
	if err != nil {
		return "", fmt.Errorf("no merge base for %q: %w", opts.Base, err)
	}
	return "Review the committed changes in git diff " + start + ".." + sha + ".", nil
}

func resolve(ctx context.Context, src, ref string) (string, error) {
	sha, err := Git(ctx, src, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("cannot resolve %q: %w", ref, err)
	}
	return sha, nil
}

func checkoutRevision(ctx context.Context, src, dst, sha string) error {
	if err := os.MkdirAll(dst, 0700); err != nil {
		return err
	}
	if err := prepareGit(ctx, src, dst); err != nil {
		return err
	}
	// Check out pointers without starting a download or requiring an LFS
	// binary. Hydrate only locally available objects below.
	if _, err := Git(ctx, dst, "-c", "filter.lfs.process=", "-c", "filter.lfs.smudge=", "-c", "filter.lfs.required=false",
		"checkout", "--quiet", "--detach", "--force", "--no-recurse-submodules", sha); err != nil {
		return err
	}
	if err := copyIgnored(ctx, src, dst); err != nil {
		return err
	}
	// git lfs checkout reads only objects already present in the local store.
	if _, err := os.Stat(filepath.Join(dst, ".git", "lfs", "objects")); err == nil {
		if _, err := exec.LookPath("git-lfs"); err == nil {
			if _, err := Git(ctx, dst, "lfs", "checkout"); err != nil {
				return err
			}
		}
	}
	if _, err := os.Stat(filepath.Join(dst, ".gitmodules")); os.IsNotExist(err) {
		return nil
	}
	// Restore the pinned revision of each locally initialized submodule,
	// never its dirty worktree. An unavailable revision stays uninitialized.
	list, err := Git(ctx, dst, "ls-files", "--stage", "-z")
	if err != nil {
		return err
	}
	for line := range strings.SplitSeq(list, "\x00") {
		meta, name, ok := strings.Cut(line, "\t")
		if !ok || !strings.HasPrefix(meta, "160000 ") || !validPath(name) {
			continue
		}
		sub := filepath.Join(src, name)
		if _, err := os.Lstat(filepath.Join(sub, ".git")); err != nil {
			continue
		}
		rev := strings.Fields(meta)[1]
		if _, err := resolve(ctx, sub, rev); err != nil {
			continue
		}
		if err := checkoutRevision(ctx, sub, filepath.Join(dst, name), rev); err != nil {
			return fmt.Errorf("submodule %s: %w", name, err)
		}
	}
	return nil
}

// A linked checkout or submodule can have a .git file pointing at a
// different directory. Materialize that repository inside the copy. All
// resulting paths must still work when this snapshot is cloned a second time.
func prepareGit(ctx context.Context, src, dst string) error {
	source, gitDir := filepath.Join(src, ".git"), filepath.Join(dst, ".git")
	private, common := source, source
	sourceInfo, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !sourceInfo.IsDir() {
		meta, err := Git(ctx, src, "rev-parse", "--path-format=absolute", "--absolute-git-dir", "--git-common-dir")
		if err != nil {
			return err
		}
		var ok bool
		private, common, ok = strings.Cut(meta, "\n")
		if !ok {
			return errors.New("cannot locate Git metadata (Git 2.31+ required)")
		}
		// Remove just the copied pointer, never the file it names.
		if err := os.Remove(gitDir); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if _, err := os.Lstat(gitDir); os.IsNotExist(err) {
		if err := CloneTree(ctx, common, gitDir); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}

	// Never mutate a source location through a copied metadata symlink.
	// Worktree symlinks and executable hook files are preserved separately.
	for _, name := range []string{"logs", "refs", "info", "info/exclude", "objects", "objects/info", "commondir"} {
		info, err := os.Lstat(filepath.Join(gitDir, name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || name == "commondir" {
			return fmt.Errorf("cannot detach redirected Git metadata: %s", name)
		}
	}

	// Stale registration data and locks refer to the source repository.
	if err := os.RemoveAll(filepath.Join(gitDir, "worktrees")); err != nil {
		return err
	}
	if private != common {
		if err := overlayWorktree(ctx, private, gitDir); err != nil {
			return err
		}
	}
	for _, name := range []string{"index.lock", "config.lock", "HEAD.lock", "packed-refs.lock", "shallow.lock"} {
		if err := os.Remove(filepath.Join(gitDir, name)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, name := range []string{"config", "config.worktree"} {
		if err := normalizeConfig(ctx, src, dst, filepath.Join(gitDir, name)); err != nil {
			return err
		}
	}
	// An include or an unusual repository layout may still redirect Git.
	// Check before repacking or checking out any revision.
	top, err := Git(ctx, dst, "rev-parse", "--show-toplevel")
	if err != nil {
		return err
	}
	if CachePath(top) != CachePath(dst) {
		return errors.New("copied Git configuration points outside the workspace")
	}
	return detachAlternates(ctx, dst, common)
}

// Git stores most refs, objects and configuration in the common directory,
// but HEAD, index, merge state and worktree config are per-checkout.
func overlayWorktree(ctx context.Context, private, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "branches", "config", "hooks", "info", "objects", "lfs", "logs", "refs", "packed-refs", "remotes", "rr-cache", "shallow", "reftable", "svn":
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	for _, name := range []string{"logs/HEAD", "info/sparse-checkout", "refs/bisect", "refs/rewritten", "refs/worktree"} {
		if err := os.RemoveAll(filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	entries, err = os.ReadDir(private)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		switch entry.Name() {
		case "commondir", "gitdir", "locked":
			continue
		}
		if err := mergeMissing(ctx, filepath.Join(private, entry.Name()), filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// Preserve the local config, including remotes and aliases. Strip explicit
// worktree bindings and make project-local hooks portable across copies.
func normalizeConfig(ctx context.Context, src, dst, file string) error {
	info, err := os.Lstat(file)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("expected a regular Git config: %s", file)
	}
	// A relocated submodule's old core.worktree may not exist. Supply the
	// worktree explicitly before asking Git to read or edit that config.
	config := []string{"--git-dir=" + filepath.Dir(file), "--work-tree=" + dst, "config", "--file", file}
	settings, err := Git(ctx, dst, append(config, "--no-includes", "--null", "--list")...)
	if err != nil {
		return err
	}
	for entry := range strings.SplitSeq(settings, "\x00") {
		key, value, _ := strings.Cut(entry, "\n")
		var args []string
		switch key {
		case "core.worktree":
			args = []string{"--replace-all", key, ".."}
		case "core.bare":
			if value != "false" {
				args = []string{"--replace-all", key, "false"}
			}
		case "core.hookspath", "core.attributesfile", "core.excludesfile":
			if mapped := MappedPath(src, dst, value); mapped != value {
				rel, _ := filepath.Rel(dst, mapped)
				args = []string{"--replace-all", key, rel}
			}
		case "include.path", "lfs.storage":
			if mapped := MappedPath(src, dst, value); mapped != value {
				rel, _ := filepath.Rel(filepath.Dir(file), mapped)
				args = []string{"--fixed-value", "--replace-all", key, rel, value}
			}
		}
		if args != nil {
			if _, err := Git(ctx, dst, append(config, args...)...); err != nil {
				return err
			}
		}
	}
	return nil
}

// Repack a shared clone using its local alternates, then sever the borrowing
// relationship so the new repository has its own reachable Git objects.
func detachAlternates(ctx context.Context, dst, common string) error {
	file := filepath.Join(dst, ".git", "objects", "info", "alternates")
	data, err := os.ReadFile(file)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var paths strings.Builder
	for path := range strings.SplitSeq(string(data), "\n") {
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(common, "objects", path)
		}
		fmt.Fprintln(&paths, path)
	}
	if err := os.Remove(file); err != nil {
		return err
	}
	if err := os.WriteFile(file, []byte(paths.String()), 0600); err != nil {
		return err
	}
	if _, err := Git(ctx, dst, "repack", "-a", "-d"); err != nil {
		return err
	}
	return os.Remove(file)
}
