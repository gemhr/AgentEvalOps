package decision

import (
	"agentevalops/go-backend/internal/asset"
	"testing"
)

func TestCriticalLossDespiteOverallImprovement(t *testing.T) {
	s := testSnapshot()
	template := s.Baseline.Units[0]
	s.Baseline.Units = nil
	s.Candidate.Units = nil
	for i := 0; i < 10; i++ {
		b, c := template, template
		b.Key = asset.NewID()
		b.CaseID = b.Key
		c.Key, c.CaseID = b.Key, b.Key
		if i < 2 {
			b.Task = "FAILURE"
		}
		if i == 2 {
			c.Task = "FAILURE"
		}
		s.Baseline.Units = append(s.Baseline.Units, b)
		s.Candidate.Units = append(s.Candidate.Units, c)
	}
	s.Baseline.CompletedSlots, s.Baseline.ExpectedSlots = 10, 10
	s.Candidate.CompletedSlots, s.Candidate.ExpectedSlots = 10, 10
	r, err := Compare(s)
	if err != nil || r.Decision != Fail || len(r.CriticalRegressions) != 1 {
		t.Fatal(err, r.Decision, r.Reasons)
	}
}

func TestReleaseDigestAndPrecedence(t *testing.T) {
	v, err := asset.Freeze(map[string]any{"x": "团队", "a": 1})
	if err != nil || v.Digest() != "66638bd364902d8d773a3c4efe53c2f68e06662dd6103815aad8523b54f5262a" {
		t.Fatal(v, err)
	}
	r := ReleaseReceipt{Decision: Pass}
	r.Reject(Blocked, "MISSING")
	r.Reject(Fail, "FAILED")
	if r.Decision != Blocked {
		t.Fatal(r)
	}
}
