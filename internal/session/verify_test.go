package session

import (
	"testing"

	"hato/internal/agent"
	"hato/internal/config"
)

func TestInterruptedVerifyConsumesRound(t *testing.T) {
	t.Setenv("HATO_STATE_DIR", t.TempDir())
	s, err := New("", "review-plan")
	if err != nil {
		t.Fatal(err)
	}
	s.VerifyLimits = config.VerifyLimits{Soft: 1, Hard: 1}
	if err := s.Remember("plan", []agent.Result{{Agent: "claude", OK: true, SessionID: "saved"}}); err != nil {
		t.Fatal(err)
	}
	ids := []string{"saved"}
	pending, err := s.NextVerification(ids)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartVerification("revision", pending); err != nil {
		t.Fatal(err)
	}
	// Simulate an exit after launch, before FinishVerification.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	resumed, _, err := Load(ids, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	if _, err := resumed.NextVerification(ids); err == nil {
		t.Fatal("interrupted verification did not count")
	}
	r := resumed.Runs[1].Results[0]
	if r.OK || r.Error == "" || r.CanVerify || r.VerifyRound != 1 || r.VerifyLimit != "hard" {
		t.Fatal(r)
	}
}
