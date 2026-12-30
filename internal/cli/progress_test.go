package cli

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

type progressWriter func([]byte) (int, error)

func (w progressWriter) Write(p []byte) (int, error) { return w(p) }

// The first reviewer in request order cannot return before the other one's
// completion is visible on stderr. No sleeps or guessed process timings.
func TestProgressWithholdsResults(t *testing.T) {
	root := testRepo(t)
	stubs(t, map[string]string{
		"codex": `
while [ ! -f "$GATE" ]; do sleep 0.02; done
echo '{"type":"thread.started","thread_id":"slow-session"}'
printf '{"type":"item.completed","item":{"type":"agent_message","text":"%s/slow.go:2%s"}}\n' "$PWD" "$VERDICT"
echo '{"type":"turn.completed"}'`,
		"claude": `
printf '{"session_id":"fast-session","result":"[fast](file://%s/fast.go#L42)%s"}\n' "$PWD" "$VERDICT"`,
	})
	for _, args := range [][]string{
		{"review-code", "codex", "claude", "--repo", root, "--json"},
		{"verify", "slow-session", "fast-session", "--json=false"},
	} {
		gate := filepath.Join(t.TempDir(), "release")
		t.Setenv("GATE", gate)
		t.Setenv("VERDICT", "")
		if args[0] == "verify" {
			t.Setenv("VERDICT", `\nHATO_VERIFY verified`)
		}
		var out, diag bytes.Buffer
		released := false
		progress := progressWriter(func(p []byte) (int, error) {
			n, err := diag.Write(p)
			if !released && strings.Contains(diag.String(), "1/2 done | finished claude | running codex") {
				if out.Len() > 0 || strings.Contains(diag.String(), "fast") || strings.Contains(diag.String(), "verified") {
					t.Errorf("partial result leaked: %s %s", out.String(), diag.String())
				}
				write(t, gate, "")
				released = true
			}
			return n, err
		})
		code := Run(t.Context(), append(args, "--timeout", "5s"), nil, &out, progress)
		if code != 0 || !released || !strings.Contains(diag.String(), "2/2 done | finished codex") {
			t.Fatalf("%s exit %d: %s %s", args[0], code, out.String(), diag.String())
		}
		text := out.String()
		if args[0] == "review-code" {
			var r Report
			if err := json.Unmarshal(out.Bytes(), &r); err != nil || len(r.Results) != 2 {
				t.Fatal(text, err)
			}
			text = r.Results[0].Review + "\n" + r.Results[1].Review
		} else if strings.Count(text, "(verified)") != 2 {
			t.Fatal(text)
		}
		if !strings.Contains(text, "slow.go:2") || strings.Index(text, "slow.go:2") >= strings.Index(text, "[fast](fast.go#L42)") ||
			strings.Contains(text, "/work/") || strings.Contains(text, "hato [") {
			t.Fatalf("unexpected final report: %s", text)
		}
	}
}
