package decision

import (
	"agentevalops/go-backend/internal/asset"
	ev "agentevalops/go-backend/internal/evaluation"
	"encoding/json"
)

// 发布额外要求完整覆盖团队指定集合。原比较只处理双方共同可比较部分。
type ReleaseRequest struct {
	Candidate string    `json:"candidate"`
	Baseline  string    `json:"baseline"`
	Policy    asset.Ref `json:"policy"`
}
type ReleaseCase struct {
	ID       string   `json:"case_id"`
	Attempt  string   `json:"attempt"`
	Decision Decision `json:"decision"`
	Reason   string   `json:"reason"`
}
type ReleaseReceipt struct {
	ID         string         `json:"gate_id"`
	Mode       string         `json:"mode"`
	Project    string         `json:"project"`
	Request    ReleaseRequest `json:"request"`
	Identity   asset.JSON     `json:"identity"`
	Baseline   asset.JSON     `json:"baseline"`
	Decision   Decision       `json:"decision"`
	Reasons    []string       `json:"reasons"`
	Cases      []ReleaseCase  `json:"cases"`
	Comparison string         `json:"comparison,omitempty"`
}

func (r *ReleaseReceipt) Reject(d Decision, reason string) {
	if d == Blocked || r.Decision == Pass {
		r.Decision = d
	}
	r.Reasons = append(r.Reasons, reason)
}

func ReleaseIdentity(state ev.RunState) (asset.JSON, asset.Ref, error) {
	var cfg map[string]asset.JSON
	var id map[string]asset.JSON
	var dataset, policy asset.Ref
	snap := state.Run.Snapshot
	if snap.Target.Kind != "WORKSPACE_AGENTCORE" || snap.Target.Config.Decode(&cfg) != nil || cfg["asset"].Decode(&id) != nil ||
		id["dataset"].Decode(&dataset) != nil || id["policy"].Decode(&policy) != nil ||
		snap.Input.Dataset == nil || dataset != snap.Input.Dataset.Ref || snap.Input.Dataset.ProjectID != str(id["project"]) ||
		str(id["source"]) == "" || str(id["logical"]) == "" || str(id["content"]) == "" || str(id["model"]) == "" ||
		str(id["harness"]) != "durable-agent-loop.v2" {
		return asset.JSON{}, policy, asset.ErrInvalid
	}
	return cfg["asset"], policy, nil
}
func str(j asset.JSON) string { var s string; _ = j.Decode(&s); return s }

func releaseTrace(a ev.Attempt, id asset.JSON) (Decision, string) {
	var identity map[string]asset.JSON
	_ = id.Decode(&identity)
	for _, b := range a.Metadata.Observation.Evidence {
		if b.Schema != "workspace-execution-evidence.v1" {
			continue
		}
		var trace struct {
			Asset  asset.JSON
			Frame  string
			Run    string `json:"agentcore_run_id"`
			Models []struct {
				Model string `json:"model_id"`
			}
			Loads []struct{ Tool, ID, Digest, Frame, Resource string }
		}
		if json.Unmarshal(b.Body.Bytes(), &trace) != nil || trace.Asset.Digest() != id.Digest() || trace.Frame == "" || trace.Run != a.ID || len(trace.Models) == 0 {
			break
		}
		for _, m := range trace.Models {
			if m.Model != str(identity["model"]) {
				return Blocked, "MODEL_MISMATCH"
			}
		}
		if str(identity["kind"]) == "SKILL" {
			if trace.Loads == nil {
				return Blocked, "MISSING_TRAJECTORY"
			}
			for _, l := range trace.Loads {
				if l.Tool == "load_skill" && l.ID == str(identity["source"]) && l.Digest == str(identity["content"]) && l.Frame == trace.Frame && l.Resource != "" {
					return Pass, ""
				}
			}
			return Fail, "SKILL_NOT_LOADED"
		}
		return Pass, ""
	}
	return Blocked, "EXECUTION_PROOF_MISSING"
}

func (r *ReleaseReceipt) CheckSide(state ev.RunState, required []asset.Ref, baseline bool) error {
	id, policy, err := ReleaseIdentity(state)
	if err != nil || policy != r.Request.Policy {
		return asset.ErrInvalid
	}
	if baseline {
		var left, right map[string]asset.JSON
		_ = r.Identity.Decode(&left)
		_ = id.Decode(&right)
		for _, k := range []string{"tenant", "team", "project", "logical", "kind", "requirements", "dataset", "policy"} {
			if left[k].Digest() != right[k].Digest() {
				r.Reject(Blocked, "RELEASE_SCOPE_MISMATCH")
			}
		}
		if str(left["source"]) == str(right["source"]) || str(left["kind"]) == "SKILL" && str(left["host"]) != str(right["host"]) {
			r.Reject(Blocked, "INVALID_BASELINE")
		}
		r.Baseline = id
	} else {
		r.Identity = id
	}
	src, err := Offline(SourceRef{Kind: "RUN_SET", Runs: []string{state.Run.ID}}, []ev.RunState{state})
	if err != nil {
		return err
	}
	if len(src.Reasons) > 0 || len(required) == 0 || len(src.Units) != len(required) || state.Run.CancellationRequested() || state.Run.Status != ev.RunCompleted {
		r.Reject(Blocked, "INCOMPLETE_RELEASE_SOURCE")
		r.Reasons = append(r.Reasons, src.Reasons...)
	}
	latest, err := ev.Latest(state.Attempts)
	if err != nil {
		return err
	}
	for i, u := range src.Units {
		d, why := releaseTrace(latest[u.CaseID], id)
		if i >= len(required) || required[i].EntityID != u.CaseID || required[i].Version != u.CaseVersion || u.Outcome != ev.Success {
			d, why = Blocked, "MANDATORY_CASE_INCOMPLETE"
		}
		business := false
		for _, m := range u.Metrics {
			if !m.Evaluator.Required {
				continue
			}
			if metricKey(m.Evaluator) == "task_success.v1" {
				business = true
			}
			if m.ResultID == "" || (m.Verdict != "PASS" && m.Verdict != "FAIL") {
				d, why = Blocked, "REQUIRED_RESULT_UNAVAILABLE"
			}
			if m.Verdict == "FAIL" && d == Pass {
				d, why = Fail, "REQUIRED_RESULT_FAILED"
			}
		}
		if !business || !one(u.Task, "SUCCESS", "FAILURE") {
			d, why = Blocked, "TASK_UNDECIDABLE"
		} else if u.Task == "FAILURE" && d == Pass {
			d, why = Fail, "TASK_FAILED"
		}
		if d == Blocked || !baseline && d == Fail {
			r.Reject(d, why)
		}
		if !baseline {
			r.Cases = append(r.Cases, ReleaseCase{u.CaseID, u.AttemptID, d, why})
		}
	}
	return nil
}
