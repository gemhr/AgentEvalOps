package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"agentevalops/go-backend/internal/asset"
	ev "agentevalops/go-backend/internal/evaluation"
)

func TestWorkspaceTargetDoesNotConfirmUnavailableAgentCore(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	const key = "WORKSPACE_TEST_SIGNING_KEY"
	t.Setenv(key, strings.Repeat("x", 32))
	config := DefaultLocalAgentConfig(server.URL, key)
	config.CallMilliseconds = 200
	target, err := NewWorkspaceTarget(config)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()

	project := asset.NewID()
	frozen, err := asset.Freeze(map[string]any{
		"project": project, "version": WorkspaceTargetVersion, "runtime_revision": "test-revision",
		"target": map[string]string{"agent_id": asset.NewID()},
	})
	if err != nil {
		t.Fatal(err)
	}
	query, err := asset.Freeze(map[string]string{"query": "synthetic case"})
	if err != nil {
		t.Fatal(err)
	}
	req := ev.Request{
		ID: asset.NewID(), RunID: asset.NewID(), AttemptID: asset.NewID(),
		Target: ev.Target{
			ID: WorkspaceTargetID, Version: WorkspaceTargetVersion, Kind: WorkspaceTargetKind,
			Config: frozen, TimeoutMilliseconds: 1000,
		},
		Case: ev.CaseInput{Identity: ev.AssetIdentity{ProjectID: project}},
	}
	req.Case.Case.Input = query

	out, err := target.Execute(context.Background(), ev.Scope{Scope: asset.Scope{ProjectID: project}}, req)
	if err != nil {
		t.Fatal(err)
	}
	if out.Kind != ev.Unknown || out.TerminalCertainty != "UNCONFIRMED" || out.RemoteID != req.AttemptID ||
		out.Artifact != nil || len(out.Evidence) != 0 {
		t.Fatalf("unavailable AgentCore yielded unexpected outcome: %+v", out)
	}
}
