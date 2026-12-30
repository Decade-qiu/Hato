package review

import (
	"strings"
	"testing"

	"hato/internal/agent"
)

func TestInstructionsLayout(t *testing.T) {
	got := Request{
		Command:            "review-code",
		Prompt:             "Check retry logic in internal/agent.\n",
		InstructionsPrefix: "Cite file and line numbers.\n",
	}.Instructions("Changes introduced by commit abc123.")

	wantOrder := []string{
		"## Review Focus\nCheck retry logic in internal/agent.",
		"## Target Scope\nChanges introduced by commit abc123. Prioritize Review Focus if it narrows the scope or specifies checks.",
		"## General Guidelines\n" + reviewOnlyGuidelines + "\n\nCite file and line numbers.",
	}
	last := -1
	for _, part := range wantOrder {
		i := strings.Index(got, part)
		if i <= last {
			t.Fatalf("section out of order or missing %q in:\n%s", part, got)
		}
		last = i
	}
	if !strings.HasPrefix(got, "## Review Focus\n") {
		t.Fatalf("Review Focus should lead prompt:\n%s", got)
	}
}

func TestInstructionsWithoutPrompt(t *testing.T) {
	got := Request{Command: "review-code"}.Instructions("Staged, unstaged, and untracked changes in this Git working tree.")
	if strings.Contains(got, "## Review Focus") || strings.Contains(got, "Prioritize Review Focus") {
		t.Fatalf("unexpected focus section:\n%s", got)
	}
	if !strings.HasPrefix(got, "## Target Scope\n") || !strings.Contains(got, "## General Guidelines\n"+reviewOnlyGuidelines) {
		t.Fatalf("unexpected layout:\n%s", got)
	}
}

func TestInstructionsPlanAndVerify(t *testing.T) {
	got := Request{
		Command:            "verify",
		Prompt:             "Recheck rollback step.",
		Plan:               "Step 1: dual write\nStep 2: switch reads\n",
		InstructionsPrefix: "Be concise.",
	}.Instructions("Revised plan provided below, compared against the earlier review in this conversation.")

	if strings.Contains(got, "Prioritize Review Focus") {
		t.Fatalf("verify must not narrow scope away from prior findings:\n%s", got)
	}
	wantOrder := []string{
		"## Review Focus\nRecheck rollback step.",
		"## Target Scope\nRevised plan provided below",
		"## General Guidelines\n" + reviewOnlyGuidelines + "\n\nBe concise.",
		"## Plan\nStep 1: dual write\nStep 2: switch reads",
		"## Verification Requirements\n" + agent.VerificationInstructions,
	}
	last := -1
	for _, part := range wantOrder {
		i := strings.Index(got, part)
		if i <= last {
			t.Fatalf("section out of order or missing %q in:\n%s", part, got)
		}
		last = i
	}
}
