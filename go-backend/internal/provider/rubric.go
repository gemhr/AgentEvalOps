package provider

import (
	"agentevalops/go-backend/internal/agentquality"
	"agentevalops/go-backend/internal/asset"
	"slices"
	"strings"
)

type Criterion struct {
	Name        string `json:"name"`
	Weight      int    `json:"weight"`
	Minimum     int    `json:"minimum"`
	Hard        bool   `json:"hard"`
	AllowNA     bool   `json:"allow_na"`
	Requirement string `json:"requirement"`
}
type EvidenceRubric struct {
	Version   string      `json:"schema_version"`
	Threshold float64     `json:"threshold"`
	Criteria  []Criterion `json:"criteria"`
}
type Dimension struct {
	Name      string `json:"name"`
	Grade     *int   `json:"grade"`
	Status    string `json:"status"`
	Reference string `json:"reference"`
	Quote     string `json:"quote"`
	Reason    string `json:"reason"`
}

func readRubric(raw asset.JSON) (*EvidenceRubric, error) {
	var fields map[string]asset.JSON
	if raw.Decode(&fields) != nil {
		return nil, nil
	}
	var version string
	if fields["schema_version"].Decode(&version) != nil || !strings.HasPrefix(version, "evidence-rubric.") {
		return nil, nil
	}
	var r EvidenceRubric
	if raw.Decode(&r) != nil || r.Version != "evidence-rubric.v1" || r.Threshold <= 0 || r.Threshold > 1 || len(r.Criteria) == 0 || len(r.Criteria) > 32 {
		return nil, asset.ErrInvalid
	}
	seen := map[string]bool{}
	for _, c := range r.Criteria {
		if seen[c.Name] || !asset.Text(c.Name) || !asset.ContentText(c.Requirement) || c.Weight < 1 || c.Weight > 100 || c.Minimum < 0 || c.Minimum > 3 || c.Hard && (c.Minimum == 0 || c.AllowNA) {
			return nil, asset.ErrInvalid
		}
		seen[c.Name] = true
	}
	return &r, nil
}
func dimensionSchema() map[string]any {
	s := judgeSchema()
	keys := []string{"name", "status", "grade", "reason", "reference", "quote"}
	props := map[string]any{}
	for _, key := range keys {
		props[key] = map[string]any{"type": "string"}
	}
	props["grade"] = map[string]any{"type": []string{"integer", "null"}, "minimum": 0, "maximum": 3}
	props["status"] = map[string]any{"type": "string", "enum": []string{"SCORED", "NOT_APPLICABLE", "INCONCLUSIVE"}}
	s["required"] = append(s["required"].([]string), "dimensions")
	s["properties"].(map[string]any)["dimensions"] = map[string]any{"type": "array", "items": map[string]any{"type": "object", "required": keys, "additionalProperties": false, "properties": props}}
	return s
}

// 引用必须命中当前样本实际发送的正文。逐字命中不能证明语义蕴含。
func (r *EvidenceRubric) apply(v *JudgeOutput, evidence map[string]string) error {
	if r == nil {
		if v.Dimensions != nil {
			return asset.ErrInvalid
		}
		return nil
	}
	if len(v.Dimensions) != len(r.Criteria) {
		return asset.ErrInvalid
	}
	total, weight := 0, 0
	blocked, unknown := false, false
	for i, c := range r.Criteria {
		d := v.Dimensions[i]
		if d.Name != c.Name || !asset.Text(d.Reason) {
			return asset.ErrInvalid
		}
		switch d.Status {
		case "NOT_APPLICABLE":
			if !c.AllowNA || d.Grade != nil {
				return asset.ErrInvalid
			}
		case "INCONCLUSIVE":
			if d.Grade != nil {
				return asset.ErrInvalid
			}
			unknown = true
		case "SCORED":
			if d.Grade == nil || *d.Grade < 0 || *d.Grade > 3 || !asset.Text(d.Quote) || !slices.Contains(v.EvidenceRefs, d.Reference) || !strings.Contains(evidence[d.Reference], d.Quote) {
				return asset.ErrInvalid
			}
			total += *d.Grade * c.Weight
			weight += 3 * c.Weight
			blocked = blocked || c.Hard && *d.Grade < c.Minimum
		default:
			return asset.ErrInvalid
		}
	}
	v.Score = nil
	if v.Verdict == "ERROR" || v.Verdict == "INCONCLUSIVE" {
		return nil
	}
	if blocked {
		v.Verdict = "FAIL"
		return nil
	}
	if weight == 0 || unknown {
		v.Verdict = "INCONCLUSIVE"
		return nil
	}
	n := float64(total) / float64(weight)
	v.Score = &n
	if n < r.Threshold {
		v.Verdict = "FAIL"
	}
	return nil
}
func judgeData(p agentquality.Input, metric string, artifact string) (asset.JSON, map[string]string) {
	evidence := map[string]string{}
	var answer string
	if p.Answer.Decode(&answer) == nil && artifact != "" {
		evidence[artifact] = answer
	}
	if metric == "answer_groundedness.v1" {
		for _, s := range p.Contexts {
			if s.Citation != "" {
				evidence[s.Citation] = s.Text
			}
		}
	}
	data := map[string]any{"goal": p.Goal, "acceptance_criteria": p.Criteria, "candidate_answer": p.Answer, "execution_outcome": p.Execution, "evidence_refs": p.EvidenceRefs}
	var public map[string]asset.JSON
	var query string
	if p.CaseInput.Decode(&public) == nil && public["query"].Decode(&query) == nil && query != "" {
		data["case_input"] = map[string]string{"query": query}
	}
	if metric == "answer_correctness.v1" {
		data["reference"] = p.Reference
	}
	if metric == "answer_groundedness.v1" {
		contexts := []map[string]string{}
		for _, c := range p.Contexts {
			contexts = append(contexts, map[string]string{"citation_id": c.Citation, "text": c.Text})
		}
		data["retrieved_context"] = contexts
	}
	frozen, _ := asset.Freeze(map[string]any{"untrusted_candidate_data": data})
	return frozen, evidence
}
