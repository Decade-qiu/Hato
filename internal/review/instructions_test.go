package review

import (
	"strings"
	"testing"

	"hato/internal/config"
)

func TestInstructionsLayout(t *testing.T) {
	const scope = "Review the working tree."
	for _, tc := range []struct {
		name string
		req  Request
		want string
	}{
		{
			"unconfigured",
			Request{Command: "review-code"},
			"## Target Scope\n" + scope,
		},
		{
			"focus only",
			Request{Command: "review-code", Prompt: "Review retries.\r\n"},
			"## Review Focus\nReview retries.\n\n## Target Scope\n" + scope,
		},
		{
			"all three sections",
			Request{Command: "review-code", Prompt: "Check retries.", Guidelines: config.Instructions{Review: "Cite lines.\n", Verify: "Focus on fixes."}},
			"## Review Focus\nCheck retries.\n\n## Target Scope\n" + scope + "\n\n## General Guidelines\nCite lines.",
		},
		{
			"no fallback from review to verify",
			Request{Command: "verify", Prompt: "  \n", Guidelines: config.Instructions{Review: "Cite lines.", Verify: "\t "}},
			"## Target Scope\n" + scope,
		},
		{
			"no fallback from verify to review",
			Request{Command: "review-code", Guidelines: config.Instructions{Verify: "Check the fix."}},
			"## Target Scope\n" + scope,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.req.Instructions(scope); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPlanAndVerifyPreserveInputs(t *testing.T) {
	focus := strings.Repeat("核对故障恢复。", 100) + "禁止访问生产环境。"
	plan := strings.Repeat("Revise the plan.\n", 400) + "Final step"
	guidelines := config.Instructions{Review: "Review constraints.", Verify: "Only check rollback."}
	for _, tc := range []struct{ command, scope, want string }{
		{"review-plan", "Review this plan.", guidelines.Review},
		{"verify", "Verify the revised plan.", guidelines.Verify},
	} {
		req := Request{Command: tc.command, Prompt: focus, Plan: plan + "\n", Guidelines: guidelines}
		want := "## Review Focus\n" + focus + "\n\n## Target Scope\n" + tc.scope + "\n\n" + plan + "\n\n## General Guidelines\n" + tc.want
		if got := req.Instructions(tc.scope); got != want {
			t.Fatalf("%s: unexpected assembled prompt", tc.command)
		}
	}
}
