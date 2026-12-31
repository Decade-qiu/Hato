package agent

import (
	"strings"
	"testing"

	"hato/internal/config"
)

func TestAgentArguments(t *testing.T) {
	for agentName, flags := range map[string][]string{
		"codex":  {"exec", "--dangerously-bypass-approvals-and-sandbox", "--json"},
		"agy":    {"--input-format stream-json", "--output-format stream-json", "--dangerously-skip-permissions", `"enableTerminalSandbox":false`},
		"claude": {"-p", "--dangerously-skip-permissions", "--output-format json", `"enabled":false`},
	} {
		cmd := Command(t.Context(), agentName, "not-in-argv", "", config.Selection{})
		args := strings.Join(cmd.Args, " ")
		for _, flag := range flags {
			if !strings.Contains(args, flag) {
				t.Errorf("%s missing %s", args, flag)
			}
		}
		for _, unwanted := range []string{"not-in-argv", "--sandbox", "--ephemeral", "--no-session-persistence", "--disallowedTools", "proceed-in-sandbox"} {
			if strings.Contains(args, unwanted) {
				t.Fatalf("unexpected %q in %s", unwanted, args)
			}
		}
	}
}

func TestDenialAcrossWrites(t *testing.T) {
	var d diagnostics
	d.Write([]byte(strings.Repeat("x", 9000) + "sandbox_apply: Operation"))
	d.Write([]byte(" not permitted" + strings.Repeat("y", 9000)))
	if !d.denied || d.buf.String() != strings.Repeat("y", 8192) {
		t.Fatalf("denied=%t, tail size=%d", d.denied, d.buf.Len())
	}
}

func TestVerificationPreservesReviewerText(t *testing.T) {
	const reply = "Evidence is missing.\nThe retry still fails."
	r := Result{SessionID: "existing", OK: true, Review: reply}
	r.CheckVerification("existing")
	if !r.OK || r.Review != reply || r.Warning != "" {
		t.Fatal(r)
	}
}
