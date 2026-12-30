package workspace

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, path, contents string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func gitTest(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = Environment(dir)
	var diag bytes.Buffer
	cmd.Stderr = &diag
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %s (%v)", args, diag.String(), err)
	}
	return strings.TrimSuffix(string(data), "\n")
}

func testRepo(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("TMPDIR", t.TempDir())
	root := filepath.Join(t.TempDir(), "demo repo")
	if err := os.Mkdir(root, 0755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, root, "init", "--template=", "-q", "-b", "main")
	gitTest(t, root, "config", "user.name", "Test")
	gitTest(t, root, "config", "user.email", "test@example.invalid")
	write(t, root+"/.gitignore", "node_modules/\ntarget/\n.env\n")
	write(t, root+"/src/file", "base\n")
	write(t, root+"/deleted", "remove me")
	gitTest(t, root, "add", ".")
	gitTest(t, root, "commit", "-qm", "base")
	gitTest(t, root, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitTest(t, root, "checkout", "-qb", "feature")
	write(t, root+"/src/file", "feature\n")
	gitTest(t, root, "commit", "-qam", "feature")
	return root
}

func dirty(t *testing.T, root string) {
	t.Helper()
	write(t, root+"/src/file", "staged\n")
	gitTest(t, root, "add", "src/file")
	write(t, root+"/src/file", "working\n")
	write(t, root+"/new file", "new")
	write(t, root+"/.env", "excluded")
	write(t, root+"/node_modules/pkg/cache", "warm")
	write(t, root+"/target/object", "warm")
	if err := os.Remove(root + "/deleted"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("src/file", root+"/alias"); err != nil {
		t.Fatal(err)
	}
}

func TestReuseAndSymlinkBoundaries(t *testing.T) {
	root := testRepo(t)
	dirty(t, root)
	outside := t.TempDir()
	write(t, outside+"/file", "private")
	if err := os.Symlink(outside+"/file", root+"/target/bad"); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{".git", "..", "src", "/tmp", "node_modules/../../etc", "."} {
		dst := filepath.Join(t.TempDir(), "review")
		if _, err := Snapshot(t.Context(), root, dst, SnapshotOptions{Command: "review-code", Reuse: []string{dir}}); err == nil {
			t.Errorf("accepted unsafe reuse of %q", dir)
		}
	}
	if err := os.Symlink("../outside", root+"/escape"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root+"/src/file", root+"/absolute"); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "copy")
	if _, err := Snapshot(t.Context(), root, dst, SnapshotOptions{Command: "review-code", Reuse: []string{"target"}}); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"target/bad", "escape"} {
		before, _ := os.Readlink(filepath.Join(root, file))
		if got, err := os.Readlink(filepath.Join(dst, file)); err != nil || got != before {
			t.Fatalf("lost symlink %s: %q %v", file, got, err)
		}
	}
	write(t, dst+"/absolute", "local")
	if read(t, root+"/src/file") != "working\n" || read(t, dst+"/src/file") != "local" {
		t.Fatal("absolute project link points outside copy")
	}
}

func TestLinkedWorktree(t *testing.T) {
	root := testRepo(t)
	gitTest(t, root, "config", "extensions.worktreeConfig", "true")
	linked := filepath.Join(t.TempDir(), "linked")
	gitTest(t, root, "worktree", "add", "--detach", linked, "main")
	gitTest(t, linked, "config", "--worktree", "alias.localtree", "status")
	dirty(t, linked)
	write(t, linked+"/odd\nname", "line")
	write(t, linked+"/intent", "intent")
	gitTest(t, linked, "add", "-N", "intent")
	gitTest(t, linked, "update-index", "--split-index")
	dst := filepath.Join(t.TempDir(), "copy")
	if _, err := Snapshot(t.Context(), linked, dst, SnapshotOptions{Command: "review-code"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"status", "--porcelain", "-z"}, {"diff"}, {"diff", "--cached"}, {"rev-parse", "HEAD"}, {"config", "alias.localtree"}, {"reflog", "--pretty=%H"}} {
		want, got := gitTest(t, linked, args...), gitTest(t, dst, args...)
		if want != got {
			t.Errorf("%v differs: %q vs %q", args, want, got)
		}
	}
}

func TestDiffSettings(t *testing.T) {
	root := testRepo(t)
	gitTest(t, root, "config", "core.filemode", "false")
	gitTest(t, root, "config", "core.autocrlf", "true")
	gitTest(t, root, "config", "alias.unrelated", "status")
	gitTest(t, root, "remote", "add", "origin", "https://example.invalid/local")
	write(t, root+"/deleted", "changed\r\n")
	if err := os.Chmod(root+"/src/file", 0755); err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(t.TempDir(), "copy")
	if _, err := Snapshot(t.Context(), root, dst, SnapshotOptions{Command: "review-code"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"status", "--porcelain"}, {"diff"}} {
		if got, want := gitTest(t, dst, args...), gitTest(t, root, args...); got != want {
			t.Fatalf("spurious changes: %q vs %q", got, want)
		}
	}
	if gitTest(t, dst, "config", "alias.unrelated") != "status" || gitTest(t, dst, "remote", "get-url", "origin") != "https://example.invalid/local" {
		t.Fatal("lost local Git configuration")
	}
}

func TestFullWorkingTree(t *testing.T) {
	root := testRepo(t)
	dirty(t, root)
	write(t, root+"/.git/hooks/pre-commit", "echo hook")
	write(t, root+"/.git/lfs/objects/aa/bb/asset", "local-lfs")
	write(t, root+"/.git/index.lock", "busy")
	write(t, root+"/.git/local.inc", "[alias]\n    localincluded = status\n")
	gitTest(t, root, "config", "include.path", root+"/.git/local.inc")
	if err := os.Mkdir(root+"/empty", 0755); err != nil {
		t.Fatal(err)
	}
	gitTest(t, root, "config", "core.worktree", root)
	gitTest(t, root, "config", "core.hooksPath", root+"/.git/hooks")
	gitTest(t, root, "config", "remote.origin.url", "https://example.invalid/origin")
	gitTest(t, root, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	gitTest(t, root, "config", "branch.feature.remote", "origin")
	gitTest(t, root, "config", "branch.feature.merge", "refs/heads/main")
	dst := filepath.Join(t.TempDir(), "copy")
	if _, err := Snapshot(t.Context(), root, dst, SnapshotOptions{Command: "review-code"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst + "/empty"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{".env", ".git/hooks/pre-commit", ".git/logs/HEAD", ".git/lfs/objects/aa/bb/asset", "target/object", "node_modules/pkg/cache"} {
		if read(t, dst+"/"+p) != read(t, root+"/"+p) {
			t.Fatalf("lost %s", p)
		}
	}
	if _, err := os.Stat(dst + "/.git/index.lock"); !os.IsNotExist(err) {
		t.Fatal("stale index.lock")
	}
	if read(t, root+"/.git/index.lock") != "busy" {
		t.Fatal("removed source lock")
	}
	if got := gitTest(t, dst, "config", "core.hooksPath"); got != ".git/hooks" {
		t.Fatal(got)
	}
	write(t, dst+"/.git/local.inc", "[alias]\n    localincluded = show\n")
	if gitTest(t, dst, "config", "alias.localincluded") != "show" || gitTest(t, root, "config", "alias.localincluded") != "status" {
		t.Fatal("project Git include points at the source")
	}
	for _, args := range [][]string{{"reflog", "--pretty=%H"}, {"rev-parse", "@{upstream}"}, {"remote", "get-url", "origin"}} {
		if got, want := gitTest(t, dst, args...), gitTest(t, root, args...); got != want {
			t.Fatalf("%v: %s != %s", args, got, want)
		}
	}
	other := filepath.Join(t.TempDir(), "other")
	if err := CloneTree(t.Context(), dst, other); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{dst, other} {
		if !Inside(CachePath(d), gitTest(t, d, "rev-parse", "--show-toplevel")) {
			t.Fatal("worktree points outside", d)
		}
	}
	gitTest(t, other, "config", "remote.origin.url", "changed")
	if gitTest(t, root, "remote", "get-url", "origin") == "changed" || gitTest(t, dst, "remote", "get-url", "origin") == "changed" {
		t.Fatal("shared config")
	}
}

func TestSubmoduleCopy(t *testing.T) {
	root := testRepo(t)
	source := filepath.Join(t.TempDir(), "library")
	gitTest(t, root, "init", "-q", "--template=", source)
	write(t, source+"/file", "pinned")
	gitTest(t, source, "add", ".")
	gitTest(t, source, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "pinned")
	gitTest(t, root, "-c", "protocol.file.allow=always", "submodule", "add", "-q", source, "deps/lib")
	gitTest(t, root, "commit", "-qm", "module")
	sub := root + "/deps/lib"
	write(t, sub+"/file", "local change")
	for _, commit := range []string{"", "HEAD"} {
		dst := filepath.Join(t.TempDir(), "copy")
		if _, err := Snapshot(t.Context(), root, dst, SnapshotOptions{Command: "review-code", Commit: commit}); err != nil {
			t.Fatal(err)
		}
		copied := dst + "/deps/lib"
		want := "local change"
		if commit != "" {
			want = "pinned"
		}
		if got := read(t, copied+"/file"); got != want {
			t.Fatalf("submodule %q got %q", commit, got)
		}
		if !Inside(CachePath(dst), gitTest(t, copied, "rev-parse", "--absolute-git-dir")) {
			t.Fatal("external gitdir")
		}
		if !Inside(CachePath(copied), gitTest(t, copied, "rev-parse", "--show-toplevel")) {
			t.Fatal("external worktree")
		}
		gitTest(t, copied, "branch", "copied")
		if got := gitTest(t, sub, "branch", "--list", "copied"); got != "" {
			t.Fatal("wrote to source submodule")
		}
	}
}

func TestSharedClone(t *testing.T) {
	root := testRepo(t)
	src := filepath.Join(t.TempDir(), "shared")
	gitTest(t, root, "clone", "-q", "--shared", root, src)
	dst := filepath.Join(t.TempDir(), "copy")
	if _, err := Snapshot(t.Context(), src, dst, SnapshotOptions{Command: "review-code"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst + "/.git/objects/info/alternates"); !os.IsNotExist(err) {
		t.Fatal("still borrowing objects")
	}
	if got := gitTest(t, dst, "show", "HEAD:src/file"); got != "feature" {
		t.Fatal(got)
	}
}

func TestIgnoredPathsNeverReplaceRevision(t *testing.T) {
	root := testRepo(t)
	write(t, root+"/target/essential", "original")
	gitTest(t, root, "add", "-f", "target/essential")
	gitTest(t, root, "commit", "-qm", "track important file")
	gitTest(t, root, "rm", "--cached", "target/essential")
	write(t, root+"/target/essential", "overwritten")
	write(t, root+"/target/cache", "local")
	dst := filepath.Join(t.TempDir(), "copy")
	if _, err := Snapshot(t.Context(), root, dst, SnapshotOptions{Command: "review-code", Commit: "HEAD", Reuse: []string{"target"}}); err != nil {
		t.Fatal(err)
	}
	if read(t, dst+"/target/essential") != "original" || read(t, dst+"/target/cache") != "local" || gitTest(t, dst, "status", "--porcelain") != "" {
		t.Fatal("contaminated commit")
	}
}

func TestRevisionWithIgnoredDirectoryUnderSymlink(t *testing.T) {
	root := testRepo(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, root+"/generated"); err != nil {
		t.Fatal(err)
	}
	gitTest(t, root, "add", "generated")
	gitTest(t, root, "commit", "-qm", "generated link")
	if err := os.Remove(root + "/generated"); err != nil {
		t.Fatal(err)
	}
	write(t, root+"/generated/target/object", "local")
	dst := filepath.Join(t.TempDir(), "copy")
	if _, err := Snapshot(t.Context(), root, dst, SnapshotOptions{Command: "review-code", Commit: "HEAD"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(outside + "/target"); !os.IsNotExist(err) {
		t.Fatal("copied through a historical symlink")
	}
	if got, err := os.Readlink(dst + "/generated"); err != nil || got != outside {
		t.Fatalf("link lost: %q %v", got, err)
	}
}

func TestLocalLFSCheckout(t *testing.T) {
	root := testRepo(t)
	write(t, root+"/.git/lfs/objects/aa/bb/local", "fixture")
	write(t, root+"/.git/hooks/post-checkout", "#!/bin/sh\ntouch unexpected-hook\n")
	if err := os.Chmod(root+"/.git/hooks/post-checkout", 0755); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	write(t, bin+"/git-lfs", "#!/bin/sh\nset -eu\ntest \"$1\" = checkout\ntest -f .git/lfs/objects/aa/bb/local\ntouch lfs-checked\n")
	if err := os.Chmod(bin+"/git-lfs", 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	dst := filepath.Join(t.TempDir(), "copy")
	if _, err := Snapshot(t.Context(), root, dst, SnapshotOptions{Command: "review-code", Commit: "HEAD"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dst + "/lfs-checked"); err != nil {
		t.Fatal("did not run local LFS checkout", err)
	}
	if _, err := os.Stat(dst + "/unexpected-hook"); !os.IsNotExist(err) {
		t.Fatal("ran post-checkout during setup")
	}
}
