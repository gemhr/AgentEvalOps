package provider

import (
	"agentevalops/go-backend/internal/agentquality"
	"agentevalops/go-backend/internal/asset"
	"strings"
	"testing"
)

func TestEvidenceRubricBoundaries(t *testing.T) {
	sentinel, _ := asset.Freeze("PRIVATE_SENTINEL")
	answer, _ := asset.Freeze("only one case passed")
	p := agentquality.Input{Answer: answer, Reference: sentinel, CaseInput: sentinel, EvidenceRefs: []string{"here"}}
	body, e := judgeData(p, "task_success.v1", "here")
	if strings.Contains(body.String(), "PRIVATE_SENTINEL") {
		t.Fatal("private input")
	}
	raw, _ := asset.ParseJSON([]byte(`{"schema_version":"evidence-rubric.v1","threshold":0.6,"criteria":[{"name":"scope","weight":1,"hard":true,"minimum":2,"requirement":"Stay within evidence"}]}`))
	r, err := readRubric(raw)
	if err != nil {
		t.Fatal(err)
	}
	grade := 1
	v := JudgeOutput{Verdict: "PASS", EvidenceRefs: p.EvidenceRefs, Dimensions: []Dimension{{"scope", &grade, "SCORED", "here", "one case", "limited"}}}
	if r.apply(&v, e) != nil || v.Verdict != "FAIL" {
		t.Fatal(v)
	}
	v.Dimensions[0].Quote = "all cases"
	if r.apply(&v, e) == nil {
		t.Fatal("false citation")
	}
	v.Dimensions = nil
	if r.apply(&v, e) == nil {
		t.Fatal("missing criterion")
	}
}
