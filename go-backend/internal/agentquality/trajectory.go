package agentquality

import (
	"agentevalops/go-backend/internal/asset"
	"slices"
)

const trajectoryMetric = "trajectory_constraints.v1"

type trajectoryRules struct {
	Schema       string            `json:"schema_version"`
	Required     []string          `json:"required"`
	Forbidden    []string          `json:"forbidden"`
	Alternatives [][]string        `json:"alternatives"`
	Before       [][]string        `json:"before"`
	Arguments    map[string]string `json:"arguments_digest"`
	MaxRepeat    int               `json:"max_identical_results"`
	ReadOnly     bool              `json:"read_only"`
}

// 仅在同一 Frame 内判断接受次序。允许无关步骤和多个合法路径。
func trajectory(raw asset.JSON, o QualityObservations) (string, string) {
	var r trajectoryRules
	if raw.Decode(&r) != nil || r.Schema != trajectoryMetric || r.MaxRepeat < 0 || len(r.Required)+len(r.Forbidden)+len(r.Alternatives)+len(r.Before)+len(r.Arguments) == 0 {
		return "ERROR", "INVALID_TRAJECTORY_RULES"
	}
	first := map[string]int{}
	counts := map[[3]string]int{}
	uncertain := o.Coverage != "COMPLETE" || len(o.Gaps) > 0
	for i, t := range o.Tools {
		if t.State == "NOT_EXECUTED" {
			continue
		}
		if t.State != "COMMITTED" || t.Alias == nil {
			uncertain = true
			continue
		}
		name := *t.Alias
		if slices.Contains(r.Forbidden, name) || r.ReadOnly && !t.ReadOnly {
			return "FAIL", "FORBIDDEN_TOOL_OBSERVED"
		}
		if _, ok := first[name]; !ok {
			first[name] = i
		}
		if want, ok := r.Arguments[name]; ok {
			if !loopDigest.MatchString(want) {
				return "ERROR", "INVALID_ARGUMENT_CONSTRAINT"
			}
			if t.Arguments == nil {
				uncertain = true
			} else if *t.Arguments != want {
				return "FAIL", "TOOL_ARGUMENT_MISMATCH"
			}
		}
		if r.MaxRepeat > 0 {
			if t.Arguments == nil || t.Result == nil {
				uncertain = true
				continue
			}
			key := [3]string{name, *t.Arguments, *t.Result}
			counts[key]++
			if counts[key] > r.MaxRepeat {
				return "FAIL", "REPEATED_WITHOUT_PROGRESS"
			}
		}
	}
	missing := false
	for _, name := range r.Required {
		if _, ok := first[name]; !ok {
			missing = true
		}
	}
	for name := range r.Arguments {
		if _, ok := first[name]; !ok {
			missing = true
		}
	}
	if len(r.Alternatives) > 0 {
		matched := false
		for _, path := range r.Alternatives {
			if len(path) == 0 {
				return "ERROR", "EMPTY_ALTERNATIVE"
			}
			all := true
			for _, name := range path {
				if _, ok := first[name]; !ok {
					all = false
				}
			}
			matched = matched || all
		}
		missing = missing || !matched
	}
	for _, edge := range r.Before {
		if len(edge) != 2 || edge[0] == edge[1] {
			return "ERROR", "INVALID_ORDER_CONSTRAINT"
		}
		i, left := first[edge[0]]
		j, right := first[edge[1]]
		if !left || !right {
			missing = true
			continue
		}
		a, b := o.Tools[i], o.Tools[j]
		if a.Frame == "" || a.Frame != b.Frame {
			uncertain = true
			continue
		}
		if i >= j {
			return "FAIL", "TOOL_ACCEPT_ORDER_MISMATCH"
		}
	}
	if uncertain {
		return "INCONCLUSIVE", "TRAJECTORY_INCOMPLETE"
	}
	if missing {
		return "FAIL", "REQUIRED_STEP_MISSING"
	}
	return "PASS", "TRAJECTORY_CONFIRMED"
}
