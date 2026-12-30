package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"hato/internal/workspace"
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
	cmd.Env = workspace.Environment(dir)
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

// Use real Git and real child processes, without contacting model providers.
func stubs(t *testing.T, scripts map[string]string) {
	t.Helper()
	// Allow running Hato's tests inside a review of Hato itself. All three
	// executables in this fixture are local stand-ins.
	t.Setenv("HATO_REVIEW", "")
	t.Setenv("HATO_CONFIG", "")
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HATO_STATE_DIR", t.TempDir())
	dir := t.TempDir()
	for _, name := range []string{"codex", "agy", "claude"} {
		body, ok := scripts[name]
		if !ok {
			body = "echo unexpected " + name + " >&2; exit 99"
		}
		file := filepath.Join(dir, name)
		write(t, file, "#!/bin/sh\nset -eu\n"+body+"\n")
		if err := os.Chmod(file, 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func jsonRun(t *testing.T, want int, stdin string, args ...string) Report {
	t.Helper()
	var out, diag bytes.Buffer
	code := Run(t.Context(), append([]string{"--json"}, args...), strings.NewReader(stdin), &out, &diag)
	if code != want {
		t.Fatalf("exit %d, want %d: %s %s", code, want, out.String(), diag.String())
	}
	var r Report
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatalf("bad report %q: %v", out.String(), err)
	}
	for line := range strings.Lines(diag.String()) {
		if !strings.HasPrefix(line, "hato ["+r.Command+"] ") {
			t.Fatalf("unexpected stderr in JSON mode: %q", line)
		}
	}
	return r
}

func TestParallelIsolatedReview(t *testing.T) {
	root := testRepo(t)
	dirty(t, root)
	before := gitTest(t, root, "status", "--porcelain", "-uall")
	index := read(t, root+"/.git/index")
	worktrees := gitTest(t, root, "worktree", "list", "--porcelain")
	log := t.TempDir()
	t.Setenv("TRACE", log)
	t.Setenv("GIT_DIR", root+"/.git")
	t.Setenv("GIT_WORK_TREE", root)
	t.Setenv("GIT_INDEX_FILE", root+"/.git/index")
	t.Setenv("CARGO_TARGET_DIR", root+"/target")
	t.Setenv("CARGO_HOME", log+"/cargo")
	t.Setenv("npm_config_cache", log+"/npm")
	// Each process must reach the barrier before any can exit. All write
	// identical paths, including a Git branch and a normally ignored cache.
	const script = `
name=$(basename "$0")
echo "$PWD" > "$TRACE/$name.dir"
echo "$TMPDIR" > "$TRACE/$name.tmp"
echo "$*" > "$TRACE/$name.args"
cat > "$TRACE/$name.input"
test "$CARGO_HOME" = "$TRACE/cargo"
test "$HATO_REVIEW" = 1
test "$npm_config_cache" = "$TRACE/npm"
test "$CARGO_TARGET_DIR" = "$PWD/target"
test -z "${GIT_WORK_TREE:-}"
test "$(cat .env)" = excluded
test ! -e deleted
test "$(cat 'new file')" = new
test "$(git show HEAD:src/file)" = feature
test "$(git show origin/main:src/file)" = base
test "$(git show :src/file)" = staged
test "$(cat alias)" = working
test "$(cat node_modules/pkg/cache)" = warm
test "$(cat target/object)" = warm
test -z "$(git remote)"
git status --porcelain -uall > "$TRACE/$name.status"
git branch scratch
echo "$name" > alias
echo "$name" > node_modules/pkg/cache
echo "$name" > target/object
echo "$name" > "$TMPDIR/temp"
git add src/file
touch "$TRACE/$name.ready"
for peer in codex agy claude; do
  while [ ! -f "$TRACE/$peer.ready" ]; do sleep 0.02; done
done
test "$(git show :src/file)" = "$name"
test "$(cat src/file)" = "$name"
test "$(cat node_modules/pkg/cache)" = "$name"
test "$(cat target/object)" = "$name"
test "$(cat "$TMPDIR/temp")" = "$name"
if [ "$name" = agy ]; then
  echo '{"event":"step_update"}'
  echo '{"event":"result","result":{"status":"SUCCESS","response":"agy"}}'
else
  echo "$name"
fi`
	stubs(t, map[string]string{"codex": script, "agy": script, "claude": script})
	focus := "检查并发\n$(exit 42) 'test' --help"
	r := jsonRun(t, 0, "", "claude-code,agy-cli", "codex-cli", "review-code", "--prompt", focus,
		"--repo", root+"/src", "--timeout", "6s")
	if len(r.Results) != 3 {
		t.Fatalf("%+v", r)
	}
	for i, agentName := range []string{"claude", "agy", "codex"} {
		item := r.Results[i]
		if !item.OK || item.Agent != agentName || item.Review != agentName {
			t.Fatalf("%+v", r)
		}
		if status := strings.TrimSuffix(read(t, log+"/"+agentName+".status"), "\n"); status != before {
			t.Errorf("status differs in %s: %q vs %q", agentName, status, before)
		}
		for _, suffix := range []string{".dir", ".tmp"} {
			dir := strings.TrimSpace(read(t, log+"/"+agentName+suffix))
			if workspace.Inside(root, dir) || dir == "" {
				t.Errorf("invalid checkout: %s", dir)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("not cleaned: %s", dir)
			}
		}
	}
	raw := read(t, log+"/codex.input")
	var event struct {
		Event   string
		Message struct{ Content string }
	}
	if err := json.Unmarshal([]byte(read(t, log+"/agy.input")), &event); err != nil {
		t.Fatal(err)
	}
	if event.Event != "user" || event.Message.Content != raw || read(t, log+"/claude.input") != raw || !strings.Contains(raw, focus) {
		t.Error("prompt did not survive forwarding")
	}
	if read(t, root+"/src/file") != "working\n" || read(t, root+"/target/object") != "warm" || read(t, root+"/node_modules/pkg/cache") != "warm" || read(t, root+"/.git/index") != index {
		t.Fatal("source was changed")
	}
	if gitTest(t, root, "branch", "--list", "scratch") != "" || gitTest(t, root, "worktree", "list", "--porcelain") != worktrees {
		t.Fatal("source Git state changed")
	}
}

func TestRevisionScope(t *testing.T) {
	root := testRepo(t)
	dirty(t, root)
	stubs(t, map[string]string{"codex": `
test -z "$(git status --porcelain)"
test ! -e 'new file'
test "$(cat node_modules/pkg/cache)" = warm
test "$(cat .env)" = excluded
cat src/file
git rev-parse HEAD
cat`})
	base := gitTest(t, root, "rev-parse", "main")
	head := gitTest(t, root, "rev-parse", "HEAD")
	for _, tc := range []struct{ flag, ref, firstLine, rangeText string }{
		{"--base", "origin/main", "feature\n" + head, base + ".." + head},
		{"--commit", "HEAD~1", "base\n" + base, base},
	} {
		r := jsonRun(t, 0, "", "review-code", "--repo", root, "codex", tc.flag, tc.ref)
		got := r.Results[0].Review
		if !strings.HasPrefix(got, tc.firstLine) || !strings.Contains(got, tc.rangeText) {
			t.Errorf("wrong revision: %s", got)
		}
	}
	if r := jsonRun(t, 1, "", "review-code", "codex", "--repo", root, "--commit", "missing"); !strings.Contains(r.Error, "missing") {
		t.Fatalf("%+v", r)
	}
}
