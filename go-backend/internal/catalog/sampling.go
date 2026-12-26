package catalog

import (
	"agentevalops/go-backend/internal/asset"
	"encoding/json"
	"slices"
	"strings"
)

// Sampling 由版本内容冻结。只有显式声明、已脱敏且未暴露的样本可作为独立盲测。
type Sampling struct {
	Purpose   string   `json:"purpose"`
	Category  string   `json:"category"`
	Source    string   `json:"source"`
	Event     string   `json:"source_event_id"`
	Group     string   `json:"lineage_group"`
	Root      string   `json:"root_cause_instance"`
	Template  string   `json:"template_id"`
	Original  string   `json:"original_output_digest"`
	Evidence  string   `json:"evidence_digest"`
	Job       string   `json:"job_id"`
	Business  string   `json:"business_type"`
	Risk      string   `json:"risk_level"`
	License   string   `json:"license"`
	Answer    string   `json:"answer_version"`
	Sanitized bool     `json:"sanitized"`
	Exposure  []string `json:"exposure"`
}

const Holdout = "INDEPENDENT_HOLDOUT"

func (c CaseContent) Sampling() (Sampling, error) {
	var metadata map[string]json.RawMessage
	var s Sampling
	if json.Unmarshal(c.Metadata.Bytes(), &metadata) != nil || metadata["sampling"] == nil {
		return s, nil
	}
	v, err := asset.ParseJSON(metadata["sampling"])
	if err != nil || v.Decode(&s) != nil || !slices.Contains([]string{"DEVELOPMENT", "JUDGE_CALIBRATION", Holdout, "REGRESSION"}, s.Purpose) || !slices.Contains([]string{"REPRESENTATIVE", "CHALLENGE", "SAFETY"}, s.Category) || !s.Sanitized || s.Exposure == nil {
		return s, asset.ErrInvalid
	}
	for _, v := range []string{s.Source, s.Event, s.Group, s.Business, s.Risk, s.License, s.Answer} {
		if strings.TrimSpace(v) == "" {
			return s, asset.ErrInvalid
		}
	}
	if s.Purpose == Holdout && (len(s.Exposure) > 0 || strings.Contains(strings.ToLower(s.Source), "stage35")) {
		return s, asset.ErrConflict
	}
	return s, nil
}
func (s Sampling) Overlaps(t Sampling) bool {
	for _, pair := range [][2]string{{s.Group, t.Group}, {s.Event, t.Event}, {s.Job, t.Job}, {s.Root, t.Root}, {s.Original, t.Original}, {s.Evidence, t.Evidence}, {s.Template, t.Template}} {
		if a := strings.TrimSpace(pair[0]); a != "" && strings.EqualFold(a, strings.TrimSpace(pair[1])) {
			return true
		}
	}
	return false
}
