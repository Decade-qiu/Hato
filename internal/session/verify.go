package session

import (
	"fmt"
	"slices"
	"time"

	"hato/internal/agent"
)

// Count under the review lock. Each run can cover a different subset of IDs.
func (s *Review) VerificationUsage() map[string]int {
	used := make(map[string]int)
	for _, run := range s.Runs {
		if run.Command == "verify" {
			for _, r := range run.Results {
				used[r.SessionID]++
			}
		}
	}
	return used
}

func (s *Review) NextVerification(ids []string) ([]agent.Result, error) {
	if err := s.VerifyLimits.Validate(); err != nil {
		return nil, err
	}
	used := s.VerificationUsage()
	pending := make([]agent.Result, len(ids))
	for i, id := range ids {
		if used[id] >= s.VerifyLimits.Hard {
			return nil, fmt.Errorf("session %q reached the hard verify limit (%d rounds)", id, s.VerifyLimits.Hard)
		}
		pending[i] = agent.Result{
			Agent: s.Sessions[id], SessionID: id,
			Error: "verification interrupted or result not saved",
		}
		s.setRound(&pending[i], used[id]+1)
	}
	return pending, nil
}

func (s *Review) setRound(r *agent.Result, round int) {
	r.VerifyRound = round
	r.CanVerify = round < s.VerifyLimits.Hard
	switch {
	case !r.CanVerify:
		r.VerifyLimit = "hard"
		r.Warn(fmt.Sprintf("Hard verify limit reached (%d/%d). No more rounds for this session.", round, s.VerifyLimits.Hard))
	case round >= s.VerifyLimits.Soft:
		r.VerifyLimit = "soft"
		r.Warn(fmt.Sprintf("Soft verify limit reached (%d/%d). Consider focusing any further verification on critical fixes or remaining blockers.", round, s.VerifyLimits.Hard))
	}
}

// Reserve the round only after snapshot preparation. If Hato is killed or
// cannot persist the final report, resuming still observes the hard limit.
func (s *Review) StartVerification(prompt string, pending []agent.Result) error {
	s.Runs = append(s.Runs, RunRecord{
		Timestamp: time.Now().Format(time.RFC3339),
		Command:   "verify",
		Prompt:    prompt,
		Results:   pending,
	})
	return s.write()
}

func (s *Review) FinishVerification(results []agent.Result) error {
	run := &s.Runs[len(s.Runs)-1]
	for i := range results {
		s.setRound(&results[i], run.Results[i].VerifyRound)
	}
	run.Results = slices.Clone(results)
	return s.write()
}
