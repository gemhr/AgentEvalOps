package postgres

import (
	"agentevalops/go-backend/internal/asset"
	ev "agentevalops/go-backend/internal/evaluation"
	ob "agentevalops/go-backend/internal/observation"
	"context"
	"time"
)

const RunSource = "workspace-run.v1"

type RunObservation struct {
	ID        string    `json:"id"`
	Run       string    `json:"run"`
	Space     string    `json:"space"`
	Tenant    string    `json:"tenant"`
	Asset     string    `json:"logical"`
	Version   string    `json:"version"`
	Role      string    `json:"role"`
	Skills    []string  `json:"skills"`
	Status    string    `json:"status"`
	Completed time.Time `json:"completed"`
	Reasons   []string  `json:"reasons"`
	Input     string    `json:"input"`
	Answer    string    `json:"answer"`
	Criteria  string    `json:"criteria"`
}

func (k Online) RecordRun(ctx context.Context, s ob.Scope, c RunObservation) (ev.Reply, error) {
	if !asset.ValidID(c.ID) || !asset.ValidID(c.Run) || !asset.ValidID(c.Space) || !asset.ValidID(c.Version) || !asset.ValidID(c.Asset) ||
		!asset.Text(c.Tenant) || c.Completed.IsZero() || len(c.Answer) > 4096 || len(c.Input) > 4096 || len(c.Criteria) > 4096 ||
		(c.Role != "STABLE" && c.Role != "CANARY") {
		return ev.Reply{}, asset.ErrInvalid
	}
	env, err := asset.Freeze(c)
	if err != nil {
		return ev.Reply{}, err
	}
	md := map[string]any{"subject": c.Asset, "agent_version": c.Version, "run_mode": "LIVE", "role": c.Role, "reasons": c.Reasons, "space": c.Space, "tenant": c.Tenant}
	o := ob.Observation{Ref: ob.Ref{Kind: ob.TraceKind, ID: c.ID, ProjectID: s.ProjectID, Schema: RunSource}, Source: RunSource,
		Status: "ERROR", TraceID: c.Run, RuntimeID: c.Version, Completed: c.Completed.UTC(), Started: c.Completed.UTC(), Operation: "AGENT",
		Trust: "NORMAL_OBSERVATION", Retention: "EXPLICIT_EVALUATION_RETENTION", BodyAvailability: "MISSING", Envelope: env}
	if c.Status == "SUCCEEDED" {
		o.Status = "OK"
	}
	if c.Answer != "" && c.Input != "" && c.Criteria != "" {
		md["goal"] = c.Input
		md["input"] = c.Input
		md["acceptance_criteria"] = []string{c.Criteria}
		answer, _ := asset.Freeze(c.Answer)
		o.BodyAvailability = "AVAILABLE"
		o.Evidence = []ob.Evidence{{Kind: "actual_output", Schema: "answer.v1", Availability: "AVAILABLE", Body: answer, Digest: answer.Digest(), Source: "answer:" + c.Run, Retention: o.Retention}}
	}
	o.Metadata, err = asset.Freeze(md)
	if err != nil {
		return ev.Reply{}, err
	}
	return k.StoreObservation(ctx, s, o)
}

type QualityResult struct {
	Complete    bool   `json:"body_available"`
	Required    bool   `json:"required"`
	Ordinal     int64  `json:"ordinal"`
	Result      string `json:"result"`
	Run         string `json:"run"`
	Observation string `json:"observation"`
	Outcome     string `json:"outcome"`
	Verdict     string `json:"verdict"`
	Reason      string `json:"reason"`
	Rule        string `json:"rule"`
}

// 列表与日常失败回流共用相同的有效判分口径。w 为冻结工作，r 为原结果。
const onlineVerdictSQL = `CASE WHEN convert_from(w.binding_bytes,'UTF8')::jsonb#>>'{Evaluator,definition,rubric,schema_version}'='evidence-rubric.v1'
 AND convert_from(r.result_bytes,'UTF8')::jsonb#>>'{Value,Verdict}' IN ('PASS','FAIL')
 AND convert_from(r.result_bytes,'UTF8')::jsonb#>>'{Value,Provenance,dimensions}' IS NULL THEN 'INCONCLUSIVE'
 ELSE coalesce(convert_from(r.result_bytes,'UTF8')::jsonb->'Value'->>'Verdict','') END`

func (k Online) Quality(ctx context.Context, s asset.Scope, ids []string) (any, error) {
	if len(ids) == 0 || len(ids) > 100 {
		return nil, asset.ErrInvalid
	}
	for _, id := range ids {
		if !asset.ValidID(id) {
			return nil, asset.ErrInvalid
		}
	}
	rows, err := k.Pool.Query(ctx, `SELECT coalesce(r.id::text,''),o.trace_id,o.id::text,coalesce(a.outcome,'PENDING'),
 `+onlineVerdictSQL+`,
 coalesce(convert_from(r.result_bytes,'UTF8')::jsonb->'Value'->>'Category',''),coalesce(a.rule_id::text,''),
 coalesce(convert_from(o.observation_bytes,'UTF8')::jsonb->>'BodyAvailability'='AVAILABLE',false),
 coalesce((convert_from(w.binding_bytes,'UTF8')::jsonb#>>'{Evaluator,required}')::boolean,true),
 dense_rank() OVER (PARTITION BY o.trace_id ORDER BY o.created_at,o.id)
 FROM evaluation_observations o LEFT JOIN evaluation_online_admissions a ON a.project_id=o.project_id AND a.observation_id=o.id
 LEFT JOIN evaluation_online_works w ON w.project_id=o.project_id AND w.observation_id=o.id AND w.rule_id=a.rule_id AND w.rule_version=a.rule_version
 LEFT JOIN evaluation_online_results r ON r.work_id=w.id AND r.project_id=w.project_id
 WHERE o.project_id=$1 AND o.source=$2 AND o.trace_id=ANY($3::text[]) ORDER BY o.created_at,o.id`, s.ProjectID, RunSource, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []QualityResult{}
	seen := map[string]bool{}
	for rows.Next() {
		var v QualityResult
		if err = rows.Scan(&v.Result, &v.Run, &v.Observation, &v.Outcome, &v.Verdict, &v.Reason, &v.Rule, &v.Complete, &v.Required, &v.Ordinal); err != nil {
			return nil, err
		}
		seen[v.Run] = true
		items = append(items, v)
	}
	// 显式列出未观察的运行，避免把部分响应中漏掉的 ID 当作已确认未抽样。
	unobserved := []string{}
	for _, id := range ids {
		if !seen[id] {
			unobserved = append(unobserved, id)
		}
	}
	return map[string]any{"items": items, "unobserved": unobserved}, rows.Err()
}
