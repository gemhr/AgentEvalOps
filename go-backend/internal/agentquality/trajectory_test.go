package agentquality

import (
	"agentevalops/go-backend/internal/asset"
	"testing"
)

func TestPartialOrderAndProgress(t *testing.T) {
	rules, _ := asset.ParseJSON([]byte(`{"schema_version":"trajectory_constraints.v1","required":["read"],"alternatives":[["inspect"],["check"]],"before":[["read","exit"]],"forbidden":["write"],"max_identical_results":1,"read_only":true}`))
	for _, tc := range []struct {
		names []string
		want  string
	}{
		{[]string{"check", "read", "optional", "exit"}, "PASS"}, {[]string{"read", "inspect", "exit"}, "PASS"}, {[]string{"exit", "read", "check"}, "FAIL"}, {[]string{"read", "write", "check", "exit"}, "FAIL"}, {[]string{"read", "read", "check", "exit"}, "FAIL"}, {[]string{"read", "exit"}, "FAIL"}} {
		o := QualityObservations{Coverage: "COMPLETE"}
		for _, name := range tc.names {
			o.Tools = append(o.Tools, QualityTool{Frame: "f", State: "COMMITTED", Alias: &name, ReadOnly: true, Arguments: &name, Result: &name})
		}
		if got, _ := trajectory(rules, o); got != tc.want {
			t.Fatal(tc.names, got)
		}
	}
}
func TestPrecisionFixedWindow(t *testing.T) {
	i := RankedItem{Document: "d", Chunk: "a", RetrievalRank: 1}
	j := i
	j.RetrievalRank = 2
	r, err := Ranking("precision@k.v1", 4, &GroundTruth{Relevant: []Chunk{{"d", "a"}}}, RAGArtifact{Retrieved: []RankedItem{i, j}})
	if err != nil || r.Score == nil || *r.Score != .25 {
		t.Fatal(r, err)
	}
}
