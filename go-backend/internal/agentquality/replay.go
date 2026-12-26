package agentquality

import (
	"agentevalops/go-backend/internal/asset"
	"agentevalops/go-backend/internal/cibusiness"
	ev "agentevalops/go-backend/internal/evaluation"
	"agentevalops/go-backend/internal/worker"
	"context"
)

type ReplayTarget struct{}

func (ReplayTarget) Execute(ctx context.Context, s ev.Scope, r ev.Request) (ev.Outcome, error) {
	if err := ctx.Err(); err != nil {
		return ev.Outcome{}, err
	}
	if r.Target.Kind != cibusiness.Replay || r.Target.Version != cibusiness.ReplaySchema || r.Case.Case.Capability != cibusiness.Replay {
		return ev.Outcome{}, asset.ErrUnsupported
	}
	input := r.Case.Case.Input
	_, m, _, _, err := cibusiness.Verify(s.ProjectID, input)
	o := ev.Outcome{RequestID: r.ID, RemoteID: r.AttemptID, Protocol: cibusiness.ReplaySchema, Source: "CONTROLLED_LOCAL", DispatchCertainty: "REMOTE_ACCEPTED", TerminalCertainty: "REMOTE_CONFIRMED"}
	if err != nil {
		o.Kind = ev.Failure
		o.ErrorCategory = "INVALID_EVIDENCE"
		o.Reason = "受信证据不可用"
		return o, nil
	}
	o.Kind = ev.Success
	o.Artifact = &ev.Binding{ProjectID: s.ProjectID, RunID: r.RunID, AttemptID: r.AttemptID, RequestID: r.ID, Ref: "evidence:" + m.Digest, Digest: input.Digest(), Schema: cibusiness.ReplaySchema, Availability: "AVAILABLE", Body: input}
	return o, nil
}
func scoreReplay(in worker.EvaluationInput) worker.EvaluationOutput {
	a := in.Attempt.Metadata.Observation.Artifact
	if in.Attempt.Request.Target.Kind != cibusiness.Replay || a == nil || a.Schema != cibusiness.ReplaySchema || !bound(*a, in) || a.Digest != in.Attempt.Request.Case.Case.Input.Digest() {
		return NonApplicable(in, asset.MissingEvidence, cibusiness.ReplayMetric, "DETERMINISTIC")
	}
	q, m, f, c, err := cibusiness.Verify(in.Scope.ProjectID, a.Body)
	if err != nil {
		return NonApplicable(in, asset.MissingEvidence, cibusiness.ReplayMetric, "DETERMINISTIC")
	}
	verdict := "FAIL"
	n := 0.
	if cibusiness.SupportedClaim(q, f, c) {
		verdict = "PASS"
		n = 1
	}
	v := BaseValue(in, verdict, "")
	v.Score = &n
	v.Reason = "受信历史事实与候选主张核对完成"
	v.Provenance, _ = asset.Freeze(map[string]any{"metric": cibusiness.ReplayMetric, "applicability": asset.Applicable, "manifest": q.Manifest.Digest(), "source": m.Event, "question": q.Question, "counts": c, "origin": q.Origin})
	return worker.EvaluationOutput{Value: v}
}
