package workspace

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func Inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func Cleanup(dir string) error {
	if err := os.RemoveAll(dir); !errors.Is(err, fs.ErrPermission) {
		return err
	}
	// Package managers can leave read-only directory trees. Unlinking a file
	// requires write permission on its parent. Never chmod files or follow
	// links, which can point into shared package stores after a build.
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.Chmod(path, 0700)
		}
		return nil
	}); err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// Every caller supplies a new destination. cp -c on macOS and GNU cp's
// --reflink=auto fall back to a real copy on filesystems without CoW.
func CloneTree(ctx context.Context, src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected a real directory: %s", src)
	}
	if _, err := os.Lstat(dst); !os.IsNotExist(err) {
		return fmt.Errorf("copy destination already exists or is inaccessible: %s", dst)
	}
	return CopyEntry(ctx, src, dst)
}

// cp -P never follows a source symlink. Callers provide an absent destination.
func CopyEntry(ctx context.Context, src, dst string) error {
	args := []string{"-RpP"}
	switch runtime.GOOS {
	case "darwin":
		args = []string{"-cRpPN"}
	case "linux":
		args = append(args, "--reflink=auto")
	}
	cmd := exec.CommandContext(ctx, "/bin/cp", append(args, src, dst)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("copy %s: %w %s", src, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func validPath(name string) bool {
	if !filepath.IsLocal(name) || name == "." {
		return false
	}
	for _, part := range strings.Split(name, string(filepath.Separator)) {
		if part == ".." || strings.EqualFold(part, ".git") {
			return false
		}
	}
	return true
}

// --reuse remains an assertion for existing callers. Full snapshots already
// include these directories and revision snapshots copy ignored paths too.
func checkReuse(ctx context.Context, src, dir string) error {
	if !validPath(dir) || filepath.Clean(dir) == "." || strings.ContainsAny(dir, "\r\n") {
		return errors.New("expected a Git-ignored directory inside the repository")
	}
	path := src
	for _, part := range strings.Split(filepath.Clean(dir), string(filepath.Separator)) {
		path = filepath.Join(path, part)
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return fmt.Errorf("%s must be a real directory", path)
		}
	}
	_, err := Git(ctx, src, "check-ignore", "-q", "--", dir)
	if err != nil {
		return fmt.Errorf("directory must be Git-ignored: %w", err)
	}
	return nil
}

// Only ignored local artifacts accompany a historical checkout. Never install
// an artifact through a symlink or replace a file tracked at that revision.
func copyIgnored(ctx context.Context, src, dst string) error {
	names, err := Git(ctx, src, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "--no-empty-directory", "-z")
	if err != nil || names == "" {
		return err
	}
	var exclude strings.Builder
	escape := strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`)
	for name := range strings.SplitSeq(names, "\x00") {
		name = strings.TrimSuffix(name, "/")
		if name == "" {
			continue
		}
		if !validPath(name) {
			return fmt.Errorf("invalid ignored path %q", name)
		}
		if err := copyMissingPath(ctx, src, dst, name); err != nil {
			return err
		}
		// Keep artifacts ignored even when the revision predates .gitignore.
		if !strings.ContainsAny(name, "\r\n") {
			fmt.Fprintf(&exclude, "\n/%s", escape.Replace(name))
		}
	}
	info := filepath.Join(dst, ".git", "info")
	if err := os.MkdirAll(info, 0755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(info, "exclude"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, exclude.String())
	return errors.Join(err, f.Close())
}

func copyMissingPath(ctx context.Context, src, dst, name string) error {
	for _, part := range strings.Split(filepath.Dir(name), string(filepath.Separator)) {
		if part == "." {
			continue
		}
		dst = filepath.Join(dst, part)
		src = filepath.Join(src, part)
		info, err := os.Lstat(dst)
		if os.IsNotExist(err) {
			if err := os.Mkdir(dst, 0755); err != nil {
				return err
			}
		} else if err != nil {
			return err
		} else if !info.IsDir() {
			return nil
		}
		if _, err := os.Lstat(filepath.Join(dst, ".git")); err == nil {
			return nil
		}
	}
	return mergeMissing(ctx, filepath.Join(src, filepath.Base(name)), filepath.Join(dst, filepath.Base(name)))
}

// Use a single clone for whole directories where possible. Recurse only if
// the reviewed commit also contains some of the files in this directory.
func mergeMissing(ctx context.Context, src, dst string) error {
	to, err := os.Lstat(dst)
	if os.IsNotExist(err) {
		return CopyEntry(ctx, src, dst)
	}
	if err != nil || !to.IsDir() {
		return err
	}
	from, err := os.Lstat(src)
	if err != nil || !from.IsDir() {
		return err
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		name := entry.Name()
		if err := mergeMissing(ctx, filepath.Join(src, name), filepath.Join(dst, name)); err != nil {
			return err
		}
	}
	return nil
}

// Resolve absolute links back into the source to relative links within the
// copy, so cloning the first snapshot also works for every other reviewer.
// Other symlinks are copied as links. Do not traverse their external targets.
func prepareTree(ctx context.Context, src, dst string, working bool) error {
	return filepath.WalkDir(dst, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if strings.EqualFold(d.Name(), ".git") {
			rel, _ := filepath.Rel(dst, filepath.Dir(path))
			// Root and submodule metadata were already prepared at checkout.
			if working || (rel != "." && !d.IsDir()) {
				if err := prepareGit(ctx, filepath.Join(src, rel), filepath.Dir(path)); err != nil {
					return err
				}
			}
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink == 0 {
			return nil
		}
		target, err := os.Readlink(path)
		if err != nil || !filepath.IsAbs(target) {
			return err
		}
		mapped := MappedPath(src, dst, target)
		if mapped == target {
			return nil
		}
		link, err := filepath.Rel(filepath.Dir(path), mapped)
		if err != nil {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
		return os.Symlink(link, path)
	})
}
