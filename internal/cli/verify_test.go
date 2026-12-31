package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"hato/internal/session"
)

func TestVerifyParallelNativeSessions(t *testing.T) {
	root, trace := testRepo(t), t.TempDir()
	dirty(t, root)
	t.Setenv("TRACE", trace)
	const script = `
name=$(basename "$0")
cat >"$TRACE/$name.input"
if [ ! -f "$TRACE/$name.dir" ]; then
  echo "$PWD" >"$TRACE/$name.dir"
  echo contaminated >src/file
  touch scratch
  git add .
  reply='found bug'
else
  case "$name $*" in
    codex*" resume cx-1 -"|claude*" --resume cc-1"|agy*" --conversation ag-1") ;;
    *) echo "unexpected resume arguments $*" >&2; exit 1;;
  esac
  test "$PWD" = "$(cat "$TRACE/$name.dir")"
  test ! -e scratch
  test "$(cat src/file)" = fixed
  test "$(git show :src/file)" = staged-fix
  test "$(cat .env)" = updated
  test ! -e 'new file'
  test "$(cat 'another file')" = new
  test "$(cat deleted)" = restored
  test "$HATO_REVIEW" = 1
  touch "$TRACE/$name.ready"
  for peer in codex claude agy; do
    while [ ! -f "$TRACE/$peer.ready" ]; do sleep 0.02; done
  done
  echo contaminated >src/file
  reply='verified src/file:1'
fi
case "$name" in
 codex) echo '{"type":"thread.started","thread_id":"cx-1"}'
        printf '{"type":"item.completed","item":{"type":"agent_message","text":"%s"}}\n' "$reply"
        echo '{"type":"turn.completed"}' ;;
 claude) printf '{"session_id":"cc-1","result":"%s"}\n' "$reply" ;;
 agy) printf '{"event":"result","result":{"conversation_id":"ag-1","status":"SUCCESS","response":"%s"}}\n' "$reply" ;;
esac`
	stubs(t, map[string]string{"codex": script, "agy": script, "claude": script})
	r := jsonRun(t, 0, "", "review-code", "codex,claude,agy", "--repo", root)
	for _, res := range r.Results {
		if !res.CanVerify {
			t.Fatal(res)
		}
		if _, err := os.Stat(strings.TrimSpace(read(t, trace+"/"+res.Agent+".dir"))); !os.IsNotExist(err) {
			t.Fatal("review retained a workspace")
		}
	}
	write(t, root+"/src/file", "staged-fix\n")
	gitTest(t, root, "add", "src/file")
	write(t, root+"/src/file", "fixed\n")
	write(t, root+"/.env", "updated")
	write(t, root+"/deleted", "restored")
	write(t, root+"/another file", "new")
	if err := os.Remove(root + "/new file"); err != nil {
		t.Fatal(err)
	}
	before := gitTest(t, root, "status", "--porcelain", "-uall")
	index := read(t, root+"/.git/index")
	// A different caller cwd and TMPDIR must not strand the session.
	t.Chdir(t.TempDir())
	t.Setenv("TMPDIR", t.TempDir())
	r = jsonRun(t, 0, "检查取消路径", "verify", "ag-1", "--session-id", "cx-1", "cc-1", "--prompt", "-", "--timeout", "5s")
	if r.Command != "verify" || len(r.Results) != 3 {
		t.Fatal(r)
	}
	for i, name := range []string{"agy", "codex", "claude"} {
		res := r.Results[i]
		if res.Agent != name || !res.OK || !res.CanVerify || res.Review != "verified src/file:1" {
			t.Fatal(res)
		}
		if _, err := os.Stat(strings.TrimSpace(read(t, trace+"/"+name+".dir"))); !os.IsNotExist(err) {
			t.Fatal("verify retained a workspace")
		}
	}
	prompt := read(t, trace+"/codex.input")
	var event struct{ Message struct{ Content string } }
	if err := json.Unmarshal([]byte(read(t, trace+"/agy.input")), &event); err != nil {
		t.Fatal(err)
	}
	if event.Message.Content != prompt || read(t, trace+"/claude.input") != prompt ||
		!strings.Contains(prompt, "检查取消路径") || !strings.Contains(prompt, "original review") {
		t.Fatal(prompt)
	}
	if read(t, root+"/src/file") != "fixed\n" || read(t, root+"/.git/index") != index || gitTest(t, root, "status", "--porcelain", "-uall") != before {
		t.Fatal("verify changed the source")
	}
}

// Exercise both git diff commands exactly as presented to a reviewer. Tree
// IDs must resolve inside the copy even when old content was never committed.
const diffCheck = `
cat >"$TRACE/input"
sed -nE 's/.*git diff --no-ext-diff --no-textconv ([0-9a-f]+) ([0-9a-f]+) --.*/\1 \2/p' "$TRACE/input" >"$TRACE/trees"
read old new <"$TRACE/trees"
git diff --no-ext-diff --no-textconv "$old" "$new" -- >"$TRACE/changes"
test "$(git show "$old:src/file")" = "$OLD"
test "$(git show "$new:src/file")" = "$NEW"
test "$(cat src/file)" = "$NEW"
`

func TestVerifyOriginalDiffAcrossRounds(t *testing.T) {
	main, trace := testRepo(t), t.TempDir()
	root := filepath.Join(t.TempDir(), "linked")
	gitTest(t, main, "worktree", "add", "--detach", root, "HEAD")
	dirty(t, root)
	gitTest(t, root, "update-index", "--split-index")
	t.Setenv("TRACE", trace)
	t.Setenv("OLD", "working")
	stubs(t, map[string]string{"claude": `
if [ -z "${NEW:-}" ]; then
  echo bogus >src/file
  echo '{"session_id":"original","result":"finding"}'
  exit
fi
` + diffCheck + `
test "$(git show "$old:new file")" = new
test "$(git show "$new:odd
name")" = fix
test "$(git show "$new:deleted")" = restored
if git show "$old:.env" || git show "$new:.env"; then exit 1; fi
tail -1 "$TRACE/trees" | while read from to; do
  test "$(git show "$from:src/file")" = staged
  test "$(git show "$to:src/file")" = staged-fix
done
printf '{"session_id":"original","result":"checked %s"}\n' "$NEW"
`})
	jsonRun(t, 0, "", "review-code", "claude", "--repo", root)
	write(t, root+"/src/file", "staged-fix\n")
	gitTest(t, root, "add", "src/file")
	if err := os.Remove(root + "/new file"); err != nil {
		t.Fatal(err)
	}
	write(t, root+"/odd\nname", "fix")
	write(t, root+"/deleted", "restored")
	write(t, root+"/.env", "changed ignored")
	for _, fix := range []string{"partial", "complete"} {
		write(t, root+"/src/file", fix+"\n")
		t.Setenv("NEW", fix)
		r := jsonRun(t, 0, "", "verify", "claude", "--session-id", "original", "--repo", root+"/src")
		if res := r.Results[0]; res.Review != "checked "+fix || res.SessionID != "original" || !res.OK {
			t.Fatal(r)
		}
		diff := read(t, trace+"/changes")
		for _, expected := range []string{"-working", "+" + fix, "deleted file mode", "+restored"} {
			if !strings.Contains(diff, expected) || strings.Contains(diff, ".env") {
				t.Fatalf("wrong diff: %s", diff)
			}
		}
	}
}

func TestVerifyCommittedScopes(t *testing.T) {
	for _, tc := range []struct{ flag, ref, original string }{
		{"--base", "origin/main", "feature"}, {"--commit", "HEAD~1", "base"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			root := testRepo(t)
			dirty(t, root)
			t.Setenv("TRACE", t.TempDir())
			t.Setenv("OLD", tc.original)
			stubs(t, map[string]string{"claude": `
if [ -z "${NEW:-}" ]; then
  test "$(cat src/file)" = "$OLD"
  echo '{"session_id":"historical","result":"check old code"}'
  exit
fi
` + diffCheck + `
test "$(git show HEAD:src/file)" = committed
test "$(cat 'new file')" = new
printf '%s\n' '{"session_id":"historical","result":"needs testing"}'
`})
			jsonRun(t, 0, "", "review-code", "claude", "--repo", root, tc.flag, tc.ref)
			write(t, root+"/src/file", "committed\n")
			gitTest(t, root, "commit", "-qam", "fix")
			write(t, root+"/src/file", "last-edit\n")
			t.Setenv("NEW", "last-edit")
			jsonRun(t, 0, "", "verify", "historical")
		})
	}
}

func TestVerifyUnbornHEAD(t *testing.T) {
	root := t.TempDir()
	gitTest(t, root, "init", "-q", "--template=")
	write(t, root+"/src/file", "bug")
	t.Setenv("TRACE", t.TempDir())
	t.Setenv("OLD", "bug")
	stubs(t, map[string]string{"claude": `
if [ -z "${NEW:-}" ]; then
  echo '{"session_id":"unborn","result":"finding"}'
  exit
fi
` + diffCheck + `
printf '%s\n' '{"session_id":"unborn","result":"checked change"}'
`})
	jsonRun(t, 0, "", "review-code", "claude", "--repo", root)
	write(t, root+"/src/file", "fix")
	t.Setenv("NEW", "fix")
	jsonRun(t, 0, "", "verify", "unborn")
	prompt := read(t, filepath.Join(os.Getenv("TRACE"), "input"))
	if len(prompt) > 500 || strings.Count(prompt, "## ") != 1 || strings.Count(prompt, "git diff ") != 1 || !strings.Contains(prompt, "Staged unchanged") {
		t.Fatalf("expected one compact working-tree diff, got %d bytes:\n%s", len(prompt), prompt)
	}
	if _, err := os.Stat(root + "/.git/index"); !os.IsNotExist(err) {
		t.Fatal("created an index in source")
	}
}

func TestVerifyPlan(t *testing.T) {
	for _, standalone := range []bool{true, false} {
		t.Setenv("REVISED", "")
		root := testRepo(t)
		if standalone {
			t.Chdir(t.TempDir())
			write(t, "unrelated", "private")
		} else {
			t.Chdir(root)
		}
		stubs(t, map[string]string{"claude": `
if [ -z "${REVISED:-}" ]; then
  grep -q "old plan"
  echo '{"session_id":"plan-1","result":"missing rollback"}'
  exit
fi
test ! -e unrelated
if [ "$REVISED" = standalone ]; then
  test ! -e src/file
else
  test "$(cat src/file)" = fix
fi
input=$(cat)
echo "$input" | grep -q "new plan"
echo "$input" | grep -q "check rollback"
printf '%s\n' '{"session_id":"plan-1","result":"rollback present"}'
`})
		jsonRun(t, 0, "old plan", "review-plan", "claude", "--plan", "-")
		jsonRun(t, 1, "", "verify", "plan-1")
		if standalone {
			t.Setenv("REVISED", "standalone")
			t.Chdir(root)
			jsonRun(t, 1, "new plan", "verify", "plan-1", "--plan", "-", "--repo", root)
		} else {
			write(t, root+"/src/file", "fix")
			t.Setenv("REVISED", "repo")
		}
		jsonRun(t, 0, "new plan", "verify", "plan-1", "--plan", "-", "--prompt", "check rollback")
	}
}

func TestVerifyRejectsBadInputs(t *testing.T) {
	root := testRepo(t)
	stubs(t, map[string]string{"claude": `echo '{"session_id":"saved","result":"finding"}'`})
	for _, args := range [][]string{
		{"verify"}, {"verify", "codex"}, {"verify", "--session-id", "../escape"},
		{"verify", "--session-id=--resume"}, {"verify", "id", "id"}, {"verify", "id", "--base", "main"},
		{"verify", "id", "--commit", "HEAD"}, {"verify", "id", "--no-save"},
		{"verify", "id", "--plan", "-", "--prompt", "-"}, {"review-code", "codex", "--session-id", "id"},
		{"forget"}, {"forget", "id", "--prompt", "run"}, {"verify", "id", "review-code"},
	} {
		jsonRun(t, 2, "", args...)
	}
	jsonRun(t, 0, "", "review-code", "claude", "--repo", root)
	other := t.TempDir()
	gitTest(t, other, "init", "-q", "--template=")
	for _, args := range [][]string{
		{"verify", "unknown"}, {"verify", "codex", "--session-id", "saved"},
		{"verify", "saved", "--repo", other}, {"verify", "saved", "unknown"},
		{"verify", "saved", "--plan", "-"},
	} {
		if r := jsonRun(t, 1, "new plan", args...); r.Error == "" || len(r.Results) != 0 {
			t.Fatal(args, r)
		}
	}
	t.Setenv("HATO_REVIEW", "1")
	jsonRun(t, 1, "", "verify", "saved")
	jsonRun(t, 1, "", "forget", "saved")
}

func TestVerifyFailureAndRetry(t *testing.T) {
	root := testRepo(t)
	stubs(t, map[string]string{"claude": `
case "${REPLY:-}" in
  mismatch) printf '%s\n' '{"session_id":"unrelated","result":"checked"}' ;;
  missing) echo 'looks good' ;;
  failed) echo 'session expired' >&2; exit 1 ;;
  timeout) sleep 10 ;;
  unsure) echo '{"session_id":"retry","result":"unclear"}' ;;
  denied) printf '%s\n' '{"session_id":"retry","result":"verified locally","permission_denials":[{"tool_name":"Bash"}]}' ;;
  good) printf '%s\n' '{"session_id":"retry","result":"checked"}' ;;
  *) echo '{"session_id":"retry","result":"old finding"}' ;;
esac`, "codex": `echo '{"type":"thread.started","thread_id":"failure"}'
echo '{"type":"turn.failed","error":{"message":"failed"}}'`})
	// Exercise all failure modes against one conversation.
	write(t, filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hato", "config.json"), `{"verify_limits":{"hard":7}}`)
	r := jsonRun(t, 1, "", "review-code", "codex", "claude", "--repo", root)
	if r.Results[0].CanVerify || !r.Results[1].CanVerify {
		t.Fatal(r)
	}
	jsonRun(t, 1, "", "verify", "failure")
	t.Setenv("REPLY", "timeout")
	r = jsonRun(t, 1, "", "verify", "retry", "--timeout", "200ms")
	if item := r.Results[0]; item.SessionID != "retry" || !strings.Contains(item.Error, "timed out") {
		t.Fatal(r)
	}
	for _, reply := range []string{"failed", "mismatch", "missing"} {
		t.Setenv("REPLY", reply)
		r := jsonRun(t, 1, "", "verify", "retry")
		if item := r.Results[0]; item.OK || item.SessionID != "retry" || item.Error == "" {
			t.Fatal(r)
		}
	}
	t.Setenv("REPLY", "unsure")
	r = jsonRun(t, 0, "", "verify", "retry")
	if item := r.Results[0]; !item.OK || item.Review != "unclear" || item.VerifyLimit != "soft" {
		t.Fatal(r)
	}
	t.Setenv("REPLY", "denied")
	r = jsonRun(t, 0, "", "verify", "retry")
	if item := r.Results[0]; !strings.Contains(item.Warning, "Bash") {
		t.Fatal(r)
	}
	t.Setenv("REPLY", "good")
	var out, diag bytes.Buffer
	code := Run(t.Context(), []string{"verify", "retry"}, nil, &out, &diag)
	if code != 0 || !strings.Contains(out.String(), "## claude\n\nchecked\n") || !strings.Contains(diag.String(), "session retry") ||
		!strings.Contains(diag.String(), "Hard verify limit reached (7/7)") {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestVerifyLimitsPerSession(t *testing.T) {
	root := testRepo(t)
	trace := filepath.Join(t.TempDir(), "calls")
	t.Setenv("TRACE", trace)
	stubs(t, map[string]string{
		"claude": `echo claude >>"$TRACE"
printf '%s\n' '{"session_id":"one","result":"still open"}'`,
		"agy": `echo agy >>"$TRACE"
printf '%s\n' '{"event":"result","result":{"conversation_id":"two","status":"SUCCESS","response":"checked"}}'`,
	})
	jsonRun(t, 0, "", "review-code", "claude", "agy", "--repo", root)
	// A different config must not reset or lift an existing limit.
	write(t, filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hato", "config.json"), `{"verify_limits":{"hard":9}}`)
	jsonRun(t, 1, "wrong input", "verify", "one", "--plan", "-")
	first := jsonRun(t, 0, "", "verify", "one").Results[0]
	if first.VerifyRound != 1 || first.VerifyLimit != "" || !first.CanVerify || first.Warning != "" {
		t.Fatal(first)
	}
	both := jsonRun(t, 0, "", "verify", "two", "one").Results
	if both[0].VerifyRound != 1 || both[0].VerifyLimit != "" || !both[0].CanVerify ||
		both[1].VerifyRound != 2 || both[1].VerifyLimit != "soft" || !both[1].CanVerify ||
		!strings.Contains(both[1].Warning, "critical fixes") || strings.Contains(both[1].Warning, "Stop") {
		t.Fatal(both)
	}
	current := jsonRun(t, 0, "", "verify-limits")
	one := jsonRun(t, 0, "", "verify-limits", "one")
	two := jsonRun(t, 0, "", "verify-limits", "--session-id", "two")
	if current.Hard != 9 || current.SessionUsage != nil || one.Hard != 3 || one.Used != 2 || one.Remaining != 1 ||
		two.Hard != 3 || two.Used != 1 || two.Remaining != 2 {
		t.Fatal(current, one, two)
	}
	last := jsonRun(t, 0, "", "verify", "one").Results[0]
	if last.VerifyRound != 3 || last.VerifyLimit != "hard" || last.CanVerify ||
		!last.OK || last.Review != "still open" {
		t.Fatal(last)
	}
	calls := read(t, trace)
	exhausted := jsonRun(t, 0, "", "verify-limits", "one")
	if exhausted.Used != 3 || exhausted.Remaining != 0 {
		t.Fatal(exhausted)
	}
	r := jsonRun(t, 1, "", "verify", "two", "one")
	if !strings.Contains(r.Error, "hard verify limit") || len(r.Results) != 0 || read(t, trace) != calls {
		t.Fatal(r)
	}
	jsonRun(t, 0, "", "forget", "one")
	next := jsonRun(t, 0, "", "verify", "two").Results[0]
	if next.VerifyRound != 2 || next.VerifyLimit != "soft" || next.Warning == "" || !next.CanVerify {
		t.Fatal(next)
	}
}

func TestVerifyLimitsQuery(t *testing.T) {
	t.Chdir(t.TempDir())
	stubs(t, nil)
	defaults := jsonRun(t, 0, "", "verify-limits")
	if defaults.Command != "verify-limits" || defaults.VerifyLimits == nil || defaults.Soft != 2 || defaults.Hard != 3 ||
		defaults.SessionUsage != nil || defaults.Instructions != nil {
		t.Fatal(defaults)
	}
	if entries, err := os.ReadDir(os.Getenv("HATO_STATE_DIR")); err != nil || len(entries) > 0 {
		t.Fatal(entries, err)
	}
	for _, args := range [][]string{{"x", "y"}, {"codex"}, {"--session-id", "../bad"}, {"--repo", "."}, {"--timeout", "1s"}, {"--prompt", "-"}} {
		if r := jsonRun(t, 2, "", append([]string{"verify-limits"}, args...)...); r.Error == "" {
			t.Fatal(args, r)
		}
	}
	if r := jsonRun(t, 1, "", "verify-limits", "unknown"); r.Error == "" || r.VerifyLimits != nil {
		t.Fatal(r)
	}
}

func TestSoftReminderSpansRounds(t *testing.T) {
	t.Chdir(t.TempDir())
	stubs(t, map[string]string{"claude": `echo '{"session_id":"saved","result":"review text"}'`})
	path := filepath.Join(t.TempDir(), "settings.json")
	write(t, path, `{"verify_limits":{"soft":1,"hard":4},"agents":["claude"]}`)
	jsonRun(t, 0, "plan", "review-plan", "--plan", "-", "--config", path)
	for n := 0; n < 3; n++ {
		usage := jsonRun(t, 0, "", "verify-limits", "saved")
		if usage.SessionID != "saved" || usage.Soft != 1 || usage.Hard != 4 || usage.Used != n || usage.Remaining != 4-n {
			t.Fatal(usage)
		}
		res := jsonRun(t, 0, "revision", "verify", "saved", "--plan", "-").Results[0]
		if res.VerifyRound != n+1 || res.VerifyLimit != "soft" || !res.CanVerify {
			t.Fatal(res)
		}
	}
	var out, diag bytes.Buffer
	code := Run(t.Context(), []string{"verify-limits", "saved", "--json=false"}, nil, &out, &diag)
	if code != 0 || diag.Len() > 0 || out.String() != "Soft limit: 1\nHard limit: 4\nSession: saved\nUsed: 3\nRemaining: 1\n" {
		t.Fatal(code, out.String(), diag.String())
	}
}

func TestVerifyPlanFailureAtLimit(t *testing.T) {
	t.Chdir(t.TempDir())
	stubs(t, map[string]string{"claude": `
case "$*" in
  *"--resume plan"*) echo 'offline' >&2; exit 1 ;;
  *) echo '{"session_id":"plan","result":"missing fallback"}' ;;
esac`})
	write(t, filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "hato", "config.json"), `{"verify_limits":{"soft":1,"hard":1}}`)
	jsonRun(t, 0, "plan", "review-plan", "claude", "--plan", "-")
	var out, diag bytes.Buffer
	code := Run(t.Context(), []string{"verify", "plan", "--plan", "-"}, strings.NewReader("revision"), &out, &diag)
	if code != 1 || !strings.Contains(diag.String(), "offline") || !strings.Contains(diag.String(), "Hard verify limit reached (1/1)") {
		t.Fatal(code, diag.String())
	}
	r := jsonRun(t, 1, "new revision", "verify", "plan", "--plan", "-")
	if !strings.Contains(r.Error, "hard verify limit") || len(r.Results) != 0 {
		t.Fatal(r)
	}
}

func TestVerificationStateLifecycle(t *testing.T) {
	root := testRepo(t)
	dirty(t, root)
	stubs(t, map[string]string{
		"claude": `
case "$*" in
  *"--resume first"*) printf '%s\n' '{"session_id":"first","result":"verified output"}' ;;
  *) echo '{"session_id":"first","result":"private output"}' ;;
esac`,
		"agy": `echo '{"event":"result","result":{"status":"SUCCESS","response":"private output","conversation_id":"second"}}'`,
	})
	r := jsonRun(t, 0, "", "review-code", "claude,agy", "--repo", root, "--prompt", "secret instructions")
	if !r.Results[0].CanVerify || !r.Results[1].CanVerify {
		t.Fatal(r)
	}
	parent, err := session.StateDirectory("")
	if err != nil {
		t.Fatal(err)
	}
	state, err := session.ScanReviews(parent, "first")
	if err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(state)
	if err != nil || len(files) != 2 {
		t.Fatal("unexpected files retained", files, err)
	}
	for _, file := range files {
		info, err := file.Info()
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("private state required", info, err)
		}
		if file.Name() == "baseline.pack" {
			text := read(t, filepath.Join(state, file.Name()))
			if strings.Contains(text, "secret instructions") || strings.Contains(text, "private output") {
				t.Fatal("baseline pack leaked review text")
			}
		}
	}
	var saved session.Review
	if err := json.Unmarshal([]byte(read(t, filepath.Join(state, "review.json"))), &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Runs) != 1 || saved.Runs[0].Command != "review-code" || saved.Runs[0].Timestamp == "" ||
		!strings.Contains(saved.Runs[0].Prompt, "secret instructions") ||
		len(saved.Runs[0].Results) != 2 || saved.Runs[0].Results[0].Review != "private output" || !saved.Runs[0].Results[0].CanVerify {
		t.Fatalf("unexpected saved review run: %+v", saved.Runs)
	}
	jsonRun(t, 0, "", "verify", "first", "--prompt", "follow-up check")
	saved = session.Review{}
	if err := json.Unmarshal([]byte(read(t, filepath.Join(state, "review.json"))), &saved); err != nil {
		t.Fatal(err)
	}
	if len(saved.Runs) != 2 || saved.Runs[1].Command != "verify" || !strings.Contains(saved.Runs[1].Prompt, "follow-up check") ||
		len(saved.Runs[1].Results) != 1 || saved.Runs[1].Results[0].Review != "verified output" {
		t.Fatalf("verify run not recorded: %+v", saved.Runs)
	}
	lock, err := session.Lock(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"verify", "forget"} {
		if r := jsonRun(t, 1, "", command, "first"); !strings.Contains(r.Error, "busy") {
			t.Fatal(r)
		}
	}
	lock.Close()
	jsonRun(t, 0, "", "forget", "first")
	jsonRun(t, 1, "", "verify", "first")
	if _, err := session.ScanReviews(parent, "second"); err != nil {
		t.Fatal("forgot other reviewer", err)
	}
	if err := os.Remove(state + "/baseline.pack"); err != nil {
		t.Fatal(err)
	}
	if r := jsonRun(t, 1, "", "verify", "second"); len(r.Results) != 0 || !strings.Contains(r.Error, "baseline.pack") {
		t.Fatal("ran without baseline", r)
	}
	jsonRun(t, 0, "", "forget", "second")
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("last forget did not remove baseline")
	}
	r = jsonRun(t, 0, "", "review-code", "claude", "--repo", root, "--no-save", "--prompt", "do not save")
	if r.Results[0].CanVerify {
		t.Fatal(r)
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatal("--no-save left state behind", entries, err)
	}
	jsonRun(t, 1, "", "verify", "first")
	jsonRun(t, 0, "", "review-code", "claude", "--repo", root)
	state, err = session.ScanReviews(parent, "first")
	if err != nil {
		t.Fatal(err)
	}
	expired := time.Now().Add(-session.Retention - time.Hour)
	if err := os.Chtimes(state, expired, expired); err != nil {
		t.Fatal(err)
	}
	jsonRun(t, 1, "", "verify", "first")
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Fatal("expiry did not remove baseline")
	}
}

func TestStateInsideSourceFallsBack(t *testing.T) {
	root := testRepo(t)
	stubs(t, map[string]string{"claude": `echo '{"session_id":"example","result":"finding"}'`})
	t.Setenv("HATO_STATE_DIR", root+"/.state")
	r := jsonRun(t, 0, "", "review-code", "claude", "--repo", root)
	if r.Results[0].CanVerify || !strings.Contains(r.Results[0].Warning, "HATO_STATE_DIR") {
		t.Fatal(r)
	}
	if _, err := os.Stat(root + "/.state"); !os.IsNotExist(err) {
		t.Fatal("wrote state into repository")
	}
}

func TestVerifyDenialBeforeLongDiagnostics(t *testing.T) {
	root := testRepo(t)
	stubs(t, map[string]string{"codex": `
echo '{"type":"thread.started","thread_id":"denied"}'
case "$*" in
  *"resume denied"*)
    echo "Command denied by sandbox" >&2
    cat >&2
    printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"Checked the fix."}}' ;;
  *) echo '{"type":"item.completed","item":{"type":"agent_message","text":"Original finding"}}' ;;
esac
echo '{"type":"turn.completed"}'`})
	jsonRun(t, 0, "", "review-code", "codex", "--repo", root)
	r := jsonRun(t, 0, strings.Repeat("more diagnostics\n", 2000), "verify", "denied", "--prompt", "-")
	if item := r.Results[0]; !item.OK || !strings.Contains(item.Warning, "denied") {
		t.Fatal(item)
	}
}

func TestBaselineFailureKeepsReview(t *testing.T) {
	root := testRepo(t)
	stubs(t, map[string]string{"claude": `echo '{"session_id":"no-baseline","result":"finding"}'`})
	// A required filter with no usable clean command prevents Git from
	// staging a new path. The original review must still be delivered.
	gitTest(t, root, "config", "filter.unavailable.required", "true")
	write(t, root+"/.gitattributes", "newfile filter=unavailable\n")
	write(t, root+"/newfile", "content")
	r := jsonRun(t, 0, "", "review-code", "claude", "--repo", root)
	if item := r.Results[0]; !item.OK || item.CanVerify || item.Review != "finding" || !strings.Contains(item.Warning, "verify unavailable") {
		t.Fatal(r)
	}
	jsonRun(t, 1, "", "verify", "no-baseline")
}
