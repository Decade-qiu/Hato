package agent

import (
	"fmt"
	"strings"
)

const VerificationInstructions = `Revisit the findings from your original review and any follow-ups in this conversation. Check each one against the revised material, including regressions directly caused by the fixes. Give a status (fixed, still open, or unverified) and concrete evidence per finding. Report checks actually run and remaining uncertainty. If you cannot recover the earlier findings or inspect the relevant changes, say so and mark the outcome inconclusive.
End with exactly one of these lines, without Markdown:
HATO_VERIFY verified
HATO_VERIFY unresolved
HATO_VERIFY inconclusive
Use verified only if every prior issue is addressed and there are no new blockers. Use unresolved for any remaining issue or regression. Otherwise use inconclusive.`

func (r *Result) Warn(message string) {
	r.Warning = strings.TrimSpace(r.Warning + "\n" + message)
}

func (r *Result) CheckVerification(id string) {
	// Never accept a fresh thread as a verification of a saved one.
	if r.OK && r.SessionID != id {
		r.Error = fmt.Sprintf("expected resumed session %q, CLI reported %q", id, r.SessionID)
		r.OK, r.Review = false, ""
	}
	r.SessionID, r.CanVerify = id, true
	if r.OK {
		r.ReadVerdict()
		if r.denied && r.Verdict == "verified" {
			r.Verdict = "inconclusive"
			r.Warn("verification incomplete because a tool action was denied")
		}
	}
}

func (r *Result) ReadVerdict() {
	i := strings.LastIndexByte(r.Review, '\n')
	line := r.Review[i+1:]
	body := strings.TrimSpace(r.Review[:i+1])
	switch line {
	case "HATO_VERIFY verified", "HATO_VERIFY unresolved", "HATO_VERIFY inconclusive":
		if body != "" && !strings.Contains(body, "HATO_VERIFY ") {
			r.Verdict = strings.TrimPrefix(line, "HATO_VERIFY ")
			r.Review = body
			return
		}
	}
	r.Verdict = "inconclusive"
	r.Warn("missing verification evidence or invalid HATO_VERIFY verdict")
}
