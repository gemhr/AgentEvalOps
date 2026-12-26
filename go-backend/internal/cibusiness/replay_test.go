package cibusiness

import (
	"agentevalops/go-backend/internal/asset"
	"os"
	"path/filepath"
	"testing"
)

func TestOfflineAuthorityAndTampering(t *testing.T) {

	project := asset.NewID()
	body, _ := asset.Freeze(Facts{BudgetExhausted: true})
	manifest := Manifest{Project: project, Schema: ReplaySchema, Producer: "lab", Scope: "local", Event: "group", Deployment: "one", External: "event", Key: "key", Use: "REGRESSION", Approval: "CONTROLLED_LOCAL", Redaction: "signal-safe.v1", Missing: map[string]string{}, Body: body, Digest: body.Digest(), Storage: "catalog:one"}
	m, _ := asset.Freeze(manifest)
	makeInput := func(m asset.JSON) asset.JSON {
		q, _ := asset.Freeze(Envelope{m, "budget", "PARTIAL_FACTS_MISSING_EVIDENCE", "DERIVED_CANDIDATE"})
		return q
	}
	pins, _ := asset.Freeze(map[string]map[string]string{project: {"key": m.Digest()}})
	file := filepath.Join(t.TempDir(), "approved.json")
	t.Setenv("CI_EVIDENCE_APPROVAL_FILE", file)
	if _, _, _, _, err := Verify(project, makeInput(m)); err == nil {
		t.Fatal("missing approval")
	}
	if err := os.WriteFile(file, pins.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	q, _, f, c, err := Verify(project, makeInput(m))
	if err != nil || !SupportedClaim(q, f, c) {
		t.Fatal(err)
	}
	if _, _, _, _, err = Verify(asset.NewID(), makeInput(m)); err == nil {
		t.Fatal("project")
	}
	manifest.Deployment = "two"
	changed, _ := asset.Freeze(manifest)
	if _, _, _, _, err = Verify(project, makeInput(changed)); err == nil {
		t.Fatal("deployment")
	}
	manifest.Body, _ = asset.Freeze(Facts{BudgetExhausted: false})
	manifest.Digest = manifest.Body.Digest()
	changed, _ = asset.Freeze(manifest)
	if _, _, _, _, err = Verify(project, makeInput(changed)); err == nil {
		t.Fatal("self-digested data accepted")
	}
}
