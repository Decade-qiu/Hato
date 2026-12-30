package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hato/internal/workspace"
)

func TestPlanInputs(t *testing.T) {
	root := testRepo(t)
	dirty(t, root)
	stubs(t, map[string]string{"codex": `
test -f src/file
test "$(cat .env)" = excluded
cat`})
	plan := "分两步迁移\n1. 双写\n2. 切换读取\n"
	focus := "给出回滚条件。"
	doc := filepath.Join(t.TempDir(), "my design.md")
	write(t, doc, plan)
	for _, tc := range []struct{ file, focus, stdin string }{
		{doc, focus, ""}, {"-", focus, plan}, {doc, "-", focus},
	} {
		r := jsonRun(t, 0, tc.stdin, "review-plan", "codex", "--repo", root, "--prompt", tc.focus, "--plan", tc.file)
		got := r.Results[0].Review
		if !strings.Contains(got, focus) || !strings.Contains(got, strings.TrimSpace(plan)) || strings.Contains(got, doc) {
			t.Fatalf("bad plan: %s", got)
		}
	}
}

func TestPlanOutsideGit(t *testing.T) {
	dir := t.TempDir()
	write(t, dir+"/unrelated", "private")
	t.Chdir(dir)
	stubs(t, map[string]string{"claude": `
test ! -e unrelated
test "$(git rev-parse --is-inside-work-tree)" = true
cat`})
	r := jsonRun(t, 0, "", "review-plan", "claude", "--prompt", "设计：将日志切换到异步写入")
	if !strings.Contains(r.Results[0].Review, "异步写入") {
		t.Fatal(r)
	}
	if _, err := os.Stat(dir + "/.git"); !os.IsNotExist(err) {
		t.Fatal("created a repository in cwd")
	}
	if r := jsonRun(t, 1, "", "review-code", "claude"); r.Error == "" {
		t.Fatal(r)
	}
}

func TestInvalidInput(t *testing.T) {
	stubs(t, nil)
	for _, args := range [][]string{
		{"review-code"}, {"review-code", "codex", "codex-cli"}, {"review-code", "unknown"},
		{"review-code", "codex", "--plan", "a"}, {"review-code", "codex", "--base", "main", "--commit", "HEAD"},
		{"review-code", "codex", "--timeout", "0s"}, {"review-code", "agy", "--timeout", "oops"},
		{"review-plan", "agy"}, {"review-plan", "codex", "--plan", "-", "--prompt", "-"},
		{"review-plan", "claude", "--plan", "-"}, {"review-plan", "claude", "--plan", "does-not-exist.md"},
		{"review-plan", "codex", "--base", "main", "--prompt", "text"},
	} {
		r := jsonRun(t, 2, "", args...)
		if r.Error == "" || len(r.Results) > 0 {
			t.Errorf("%v: %+v", args, r)
		}
	}
}

func TestEmptyScopeArguments(t *testing.T) {
	stubs(t, nil)
	t.Setenv("HATO_REVIEW", "1") // Any argument that gets past parsing would start a review.
	for _, args := range [][]string{
		{"review-code", "codex", "--base", ""},
		{"review-code", "codex", "--commit="},
		{"review-code", "codex", "--repo", ""},
		{"review-plan", "codex", "--plan", "", "--prompt", "Check rollback"},
		{"verify", "id", "--base="},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			jsonRun(t, 2, "", args...)
		})
	}
}

func TestPartialFailure(t *testing.T) {
	root := testRepo(t)
	stubs(t, map[string]string{
		"codex":  "echo 'unrelated diagnostics' >&2; echo 'one finding'",
		"agy":    `echo '{"event":"result","result":{"status":"ERROR","error":"offline"}}'`,
		"claude": "echo 'login required' >&2; exit 3",
	})
	r := jsonRun(t, 1, "", "review-code", "agy", "codex", "claude", "--repo", root)
	if len(r.Results) != 3 || r.Results[0].OK || !strings.Contains(r.Results[0].Error, "offline") ||
		!r.Results[1].OK || r.Results[1].Review != "one finding" ||
		r.Results[2].OK || !strings.Contains(r.Results[2].Error, "login required") {
		t.Fatal(r)
	}
	var out, diag bytes.Buffer
	code := Run(t.Context(), []string{"review-code", "claude", "codex", "--repo", root}, nil, &out, &diag)
	if code != 1 || !strings.Contains(out.String(), "## codex") || strings.Contains(out.String(), "login") || !strings.Contains(diag.String(), "login required") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestTimeoutAndCleanup(t *testing.T) {
	root := testRepo(t)
	log := t.TempDir()
	t.Setenv("TRACE", log)
	stubs(t, map[string]string{"codex": `
(touch "$TRACE/started"; sleep 2.2; touch "$TRACE/leaked") &
echo "$PWD" > "$TRACE/dir"
echo '{"type":"thread.started","thread_id":"retained-after-timeout"}'
wait`, "claude": "echo done"})
	r := jsonRun(t, 1, "", "review-code", "codex", "claude", "--repo", root, "--timeout", "2s")
	if !strings.Contains(r.Results[0].Error, "timed out") || r.Results[0].SessionID != "retained-after-timeout" || !r.Results[1].OK {
		t.Fatal(r)
	}
	dir := strings.TrimSpace(read(t, log+"/dir"))
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("workspace leaked on timeout")
	}
	started, err := os.Stat(log + "/started")
	if err != nil {
		t.Fatal("test child did not start", err)
	}
	time.Sleep(time.Until(started.ModTime().Add(2600 * time.Millisecond)))
	if _, err := os.Stat(log + "/leaked"); !os.IsNotExist(err) {
		t.Fatal("timeout left child running")
	}
}

func TestCancelReview(t *testing.T) {
	root := testRepo(t)
	log := t.TempDir()
	t.Setenv("TRACE", log)
	stubs(t, map[string]string{"codex": `echo "$PWD" > "$TRACE/dir"; sleep 15`})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan int, 1)
	var out, diag bytes.Buffer
	go func() {
		done <- Run(ctx, []string{"review-code", "codex", "--repo", root}, nil, &out, &diag)
	}()
	for {
		if _, err := os.Stat(log + "/dir"); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("agent did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	if code := <-done; code != 130 || !strings.Contains(diag.String(), "canceled") {
		t.Fatal(code, diag.String())
	}
	if _, err := os.Stat(strings.TrimSpace(read(t, log+"/dir"))); !os.IsNotExist(err) {
		t.Fatal("workspace leaked on cancel")
	}
}

func TestAgyToolDenial(t *testing.T) {
	root := testRepo(t)
	for _, response := range []string{"partial review", ""} {
		stubs(t, map[string]string{"agy": `echo '{"event":"result","result":{"status":"SUCCESS","response":"` + response + `","denied_actions":[{"action":"command","display_name":"Bash"}]}}'`})
		want := 0
		if response == "" {
			want = 1
		}
		r := jsonRun(t, want, "", "review-code", "agy", "--repo", root)
		item := r.Results[0]
		if !strings.Contains(item.Warning+item.Error, "command") || item.Review != response {
			t.Fatal(r)
		}
	}
}

func TestProjectLocalCache(t *testing.T) {
	root := testRepo(t)
	t.Setenv("npm_config_cache", root+"/.npm")
	t.Setenv("GOCACHE", root+"/cache/go")
	stubs(t, map[string]string{"claude": `
echo "cache=$npm_config_cache go=$GOCACHE dir=$PWD" >&2
test "$npm_config_cache" = "$PWD/.npm"
test "$GOCACHE" = "$PWD/cache/go"
mkdir -p "$npm_config_cache" "$GOCACHE"
echo OK`})
	jsonRun(t, 0, "", "review-code", "claude", "--repo", root)
	for _, dir := range []string{"/.npm", "/cache"} {
		if _, err := os.Stat(root + dir); !os.IsNotExist(err) {
			t.Fatalf("created source cache %s", dir)
		}
	}
	t.Setenv("HATO_REVIEW", "1")
	if r := jsonRun(t, 1, "", "review-code", "claude", "--repo", root); !strings.Contains(r.Error, "nested") {
		t.Fatal(r)
	}
}

func TestReadonlyCacheCleanup(t *testing.T) {
	root := testRepo(t)
	dirty(t, root)
	cache := root + "/node_modules/pkg"
	if err := os.Chmod(cache, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(cache, 0755) })
	t.Setenv("CACHE_SOURCE", cache)
	t.Setenv("DIR_LOG", filepath.Join(t.TempDir(), "cwd"))
	stubs(t, map[string]string{"codex": `
ln -s "$CACHE_SOURCE" external-link
test "$(cat node_modules/pkg/cache)" = warm
printf '%s' "$PWD" >"$DIR_LOG"
echo "$PWD"`})
	r := jsonRun(t, 0, "", "review-code", "codex", "--repo", root, "--reuse", "node_modules")
	if r.Results[0].Review != "." {
		t.Fatal(r)
	}
	if _, err := os.Stat(read(t, os.Getenv("DIR_LOG"))); !os.IsNotExist(err) {
		t.Fatal("leaked read-only cache")
	}
	if info, err := os.Stat(cache); err != nil || info.Mode().Perm() != 0555 {
		t.Fatal("changed original cache permissions")
	}
	if read(t, cache+"/cache") != "warm" {
		t.Fatal("changed original cache")
	}
}

func TestSandboxWarningAfterLongDiagnostics(t *testing.T) {
	root := testRepo(t)
	stubs(t, map[string]string{"codex": `
cat >&2
echo 'Command denied by sandbox' >&2
echo 'partial results'`})
	r := jsonRun(t, 0, strings.Repeat("long text ", 5000), "review-code", "codex", "--repo", root, "--prompt", "-")
	item := r.Results[0]
	if !strings.Contains(item.Warning, "denied") || item.Review != "partial results" {
		t.Fatal(item)
	}
}

func TestNativeSessionsSurviveCleanup(t *testing.T) {
	root := testRepo(t)
	store := t.TempDir()
	t.Setenv("CODEX_HOME", store)
	t.Setenv("CLAUDE_CONFIG_DIR", store)
	t.Setenv("GEMINI_CLI_HOME", store)
	stubs(t, map[string]string{
		"codex": `echo "$PWD" > "$CODEX_HOME/c1"
echo '{"type":"thread.started","thread_id":"c1"}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"progress"}}'
echo '{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"private"}}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"done"}}'
echo '{"type":"turn.completed"}'`,
		"claude": `echo "$PWD" > "$CLAUDE_CONFIG_DIR/c2"
echo '{"type":"result","subtype":"success","is_error":false,"session_id":"c2","result":"done"}'`,
		"agy": `echo "$PWD" > "$GEMINI_CLI_HOME/c3"
echo '{"event":"init","conversation_id":"c3"}'
echo '{"event":"result","result":{"conversation_id":"c3","status":"SUCCESS","response":"done"}}'`,
	})
	r := jsonRun(t, 0, "", "review-code", "codex", "claude", "agy", "--repo", root)
	for i, id := range []string{"c1", "c2", "c3"} {
		if res := r.Results[i]; res.SessionID != id || !res.OK || res.Review != "done" {
			t.Fatal(res)
		}
		dir := strings.TrimSpace(read(t, filepath.Join(store, id)))
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal("checkout retained", dir)
		}
	}
}

func TestFailedSessionID(t *testing.T) {
	root := testRepo(t)
	stubs(t, map[string]string{
		"codex": `echo '{"type":"thread.started","thread_id":"first"}'
echo '{"type":"turn.failed","error":{"message":"failed"}}'
exit 1`,
		"claude": `echo '{"is_error":true,"subtype":"error","session_id":"second","result":"failed"}'`,
		"agy": `echo '{"event":"init","conversation_id":"third"}'
echo '{"event":"result","result":{"status":"ERROR","error":"failed"}}'`,
	})
	r := jsonRun(t, 1, "", "review-code", "codex", "claude", "agy", "--repo", root)
	for i, id := range []string{"first", "second", "third"} {
		if got := r.Results[i]; got.SessionID != id || got.OK || !strings.Contains(got.Error, "failed") {
			t.Fatal(got)
		}
	}
}

func TestIncompleteStreamIncludesDiagnostics(t *testing.T) {
	root := testRepo(t)
	stubs(t, map[string]string{
		"codex": `echo '{"type":"thread.started","thread_id":"cx"}'
cat >&2
echo "model is unavailable" >&2
exit 1`,
		"agy": `echo '{"event":"init","conversation_id":"ag"}'
echo "quota exhausted" >&2
exit 1`,
	})
	r := jsonRun(t, 1, "", "review-code", "codex", "agy", "--repo", root, "--prompt", "private review text")
	for i, want := range []struct{ id, event, reason string }{
		{"cx", "no completed turn", "model is unavailable"},
		{"ag", "no result", "quota exhausted"},
	} {
		got := r.Results[i]
		if got.OK || got.CanVerify || got.SessionID != want.id || !strings.Contains(got.Error, want.event) ||
			!strings.Contains(got.Error, want.reason) || strings.Contains(got.Error, "private review text") {
			t.Errorf("incomplete diagnostic: %+v", got)
		}
	}
}

func TestBuildPaths(t *testing.T) {
	root := testRepo(t)
	dirty(t, root)
	shared := t.TempDir()
	t.Setenv("SHARED", shared)
	t.Setenv("GOTMPDIR", root+"/target/tmp/go")
	t.Setenv("CARGO_BUILD_TARGET_DIR", root+"/target")
	t.Setenv("GOMODCACHE", shared)
	t.Setenv("VIRTUAL_ENV", root+"/.venv")
	t.Setenv("PYTHONPATH", root+"/src:"+shared)
	t.Setenv("PATH", root+"/.venv/bin:"+os.Getenv("PATH"))
	write(t, root+"/.venv/bin/venv-test", "#!/bin/sh\nprintf '%s' \"$0\"\n")
	if err := os.Chmod(root+"/.venv/bin/venv-test", 0755); err != nil {
		t.Fatal(err)
	}
	stubs(t, map[string]string{"codex": `
test "$GOTMPDIR" = "$PWD/target/tmp/go"
test -d "$GOTMPDIR"
test "$CARGO_BUILD_TARGET_DIR" = "$PWD/target"
test "$GOMODCACHE" = "$SHARED"
test "$PYTHONPATH" = "$PWD/src:$SHARED"
test "$VIRTUAL_ENV" = "$PWD/.venv"
test "$(venv-test)" = "$PWD/.venv/bin/venv-test"
echo done`})
	jsonRun(t, 0, "", "review-code", "codex", "--repo", root)
	if _, err := os.Stat(root + "/target/tmp"); !os.IsNotExist(err) {
		t.Fatal("wrote to source")
	}
}

func TestTemporaryDirectoryInsideSource(t *testing.T) {
	root := testRepo(t)
	t.Setenv("DIR_LOG", filepath.Join(t.TempDir(), "cwd"))
	stubs(t, map[string]string{"codex": `test -f local-tmp/file
printf '%s' "$PWD" >"$DIR_LOG"
echo ok`})
	write(t, root+"/local-tmp/file", "data")
	t.Setenv("TMPDIR", root+"/local-tmp")
	jsonRun(t, 0, "", "review-code", "codex", "--repo", root)
	if workspace.Inside(workspace.CachePath(root), read(t, os.Getenv("DIR_LOG"))) {
		t.Fatal("copied directory into itself")
	}
	if files, err := os.ReadDir(root + "/local-tmp"); err != nil || len(files) != 1 {
		t.Fatal("source temp directory changed")
	}
}

func TestPlanPathsAndDiagnostics(t *testing.T) {
	t.Chdir(t.TempDir())
	stubs(t, map[string]string{
		"agy": `
echo "$PWD/doc.md:4 may be outdated" >&2
printf '{"event":"result","result":{"status":"SUCCESS","response":"[doc](file://%s/doc.md#L4)"}}\n' "$PWD"`,
		"codex": `echo "failed at $PWD/src/main.go:2" >&2; exit 1`,
	})
	r := jsonRun(t, 1, "", "review-plan", "agy", "codex", "--prompt", "check the migration", "--no-save")
	if a := r.Results[0]; a.Review != "[doc](doc.md#L4)" || a.Warning != "doc.md:4 may be outdated" {
		t.Fatal(a)
	}
	if c := r.Results[1]; c.OK || !strings.Contains(c.Error, "failed at src/main.go:2") {
		t.Fatal(c)
	}
}
