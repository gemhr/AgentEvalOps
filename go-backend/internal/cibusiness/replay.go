package cibusiness

import (
	"agentevalops/go-backend/internal/asset"
	"encoding/hex"
	"os"
	"time"
)

const Replay = "EVIDENCE_REPLAY"
const ReplaySchema = "ci-signal-evidence.v1"
const ReplayMetric = "ci-signal-claims.v1"

type Envelope struct {
	Manifest asset.JSON `json:"manifest"`
	Question string     `json:"question"`
	Claim    string     `json:"claim"`
	Origin   string     `json:"origin"`
}
type Position struct {
	Unit, Attempt, Ordinal, Resource int
	Case, Version, Feature, Outcome  string
	Settled                          bool
}
type Shard struct {
	Index                        int
	Deployment, Revision, Digest string
	Rows                         []Position
}
type Facts struct {
	Planned, Unknown, Job, RegressionJob, Approvals, Launches, Settlements int
	Original, Regression                                                   Position
	Operation, RequestDigest, RegressionVersion, RegressionStatus          string
	LostResponse, Reconciled, Proposed, BudgetExhausted                    bool
	Shards                                                                 []Shard
}
type Manifest struct {
	Schema     string            `json:"schema_version"`
	Producer   string            `json:"producer"`
	Project    string            `json:"project_scope"`
	Scope      string            `json:"source_scope"`
	Event      string            `json:"source_event_id"`
	Deployment string            `json:"deployment_id"`
	External   string            `json:"external_id"`
	Revision   string            `json:"revision"`
	Capture    time.Time         `json:"capture_time"`
	Cutoff     time.Time         `json:"business_cutoff"`
	Use        string            `json:"purpose"`
	Redaction  string            `json:"redaction_version"`
	Key        string            `json:"business_key"`
	Digest     string            `json:"content_digest"`
	Storage    string            `json:"storage_ref"`
	Missing    map[string]string `json:"missing"`
	Approval   string            `json:"approval"`
	Retain     time.Time         `json:"retain_until"`
	Count      int               `json:"shard_count"`
	Body       asset.JSON        `json:"body"`
}
type Counts struct {
	Planned, Executed, Passed, Failed, NotRun int
	Failures                                  map[string]int
}

func hash(v string) bool { b, e := hex.DecodeString(v); return e == nil && len(b) == 32 }

// 来源许可来自部署方独立配置的本地核准清单，不接受请求指定路径或公钥。
func Verify(project string, raw asset.JSON) (Envelope, Manifest, Facts, Counts, error) {
	var q Envelope
	var m Manifest
	var f Facts
	var c Counts
	fail := func() (Envelope, Manifest, Facts, Counts, error) { return q, m, f, c, asset.ErrInvalid }
	if raw.Decode(&q) != nil || q.Origin != "DERIVED_CANDIDATE" || q.Claim == "" || q.Manifest.Decode(&m) != nil || m.Schema != ReplaySchema || m.Project != project || m.Use != "REGRESSION" || m.Approval != "CONTROLLED_LOCAL" || m.Redaction != "signal-safe.v1" || m.Missing == nil || m.Body.Digest() != m.Digest || m.Body.Decode(&f) != nil {
		return fail()
	}
	for _, v := range []string{m.Producer, m.Scope, m.Event, m.Deployment, m.External, m.Key, m.Storage} {
		if !asset.Text(v) {
			return fail()
		}
	}
	b, err := os.ReadFile(os.Getenv("CI_EVIDENCE_APPROVAL_FILE"))
	var approved map[string]map[string]string
	pins, e := asset.ParseJSON(b)
	if err != nil || e != nil || pins.Decode(&approved) != nil || approved[project][m.Key] != q.Manifest.Digest() {
		return q, m, f, c, asset.ErrForbidden
	}
	if m.Count != len(f.Shards) {
		return fail()
	}
	switch q.Question {
	case "budget":
		if !f.BudgetExhausted || m.Count != 0 {
			return fail()
		}
	case "session":
		if f.RegressionStatus != "GENERATING" || f.Unknown != 1 || m.Count != 0 {
			return fail()
		}
	case "root", "versions", "lost_ack", "proposal", "scope":
		if m.Count < 1 || f.Planned < 1 || f.Job <= 0 || f.Job == f.RegressionJob || f.RegressionJob <= 0 || f.Approvals != 1 || f.Launches != 1 || f.Settlements != 1 || !f.LostResponse || !f.Reconciled || !f.Proposed || !hash(f.Operation) || !hash(f.RequestDigest) || f.RegressionStatus != "COMPLETED" {
			return fail()
		}
		c.Failures = map[string]int{}
		seen := map[[2]int]bool{}
		found := false
		for i, shard := range f.Shards {
			body, _ := asset.Freeze(shard.Rows)
			if shard.Index != i || len(shard.Rows) == 0 || shard.Deployment != m.Deployment || (m.Revision != "" && shard.Revision != "" && shard.Revision != m.Revision) || shard.Digest != body.Digest() {
				return fail()
			}
			for _, r := range shard.Rows {
				k := [2]int{r.Unit, r.Ordinal}
				if seen[k] || r.Unit <= 0 || r.Ordinal < 0 || r.Case == "" || r.Version == "" {
					return fail()
				}
				seen[k] = true
				c.Planned++
				if r == f.Original {
					found = true
				}
				switch r.Outcome {
				case "PASS":
					c.Passed++
				case "FAIL":
					c.Failed++
					c.Failures[r.Version+"/"+r.Feature]++
				case "NOT_RUN":
					c.NotRun++
				default:
					return fail()
				}
			}
		}
		c.Executed = c.Passed + c.Failed
		a, r := f.Original, f.Regression
		if !found || c.Planned != f.Planned || c.NotRun != f.Unknown || a.Outcome != "FAIL" || a.Case != r.Case || a.Resource != r.Resource || a.Resource <= 0 || a.Attempt == r.Attempt || a.Unit == r.Unit || r.Version != f.RegressionVersion || a.Version == r.Version || !r.Settled || r.Outcome != "PASS" {
			return fail()
		}
	default:
		return fail()
	}
	return q, m, f, c, nil
}

// 只评受控结构化主张，不从自然语言猜测事实，也不发起任何业务请求。
func SupportedClaim(q Envelope, f Facts, c Counts) bool {
	switch q.Question {
	case "root":
		return c.Failed > 0 && q.Claim == "GAIN_HYPOTHESIS_INSUFFICIENT_EVIDENCE"
	case "versions":
		return c.Failures["A/rx"] > 0 && c.Failures["A/tx"] > 0 && c.Failures["B/rx"] > 0 && q.Claim == "A_RX_TX_AND_B_RX"
	case "budget":
		return f.BudgetExhausted && q.Claim == "PARTIAL_FACTS_MISSING_EVIDENCE"
	case "lost_ack":
		return f.Reconciled && q.Claim == "RECONCILED_ONCE_NO_RESUBMIT"
	case "proposal":
		return f.Proposed && q.Claim == "PROPOSAL_REQUIRES_APPROVAL_AND_SETTLEMENT"
	case "session":
		return f.Unknown > 0 && q.Claim == "UNRESOLVED_RECONCILE"
	case "scope":
		return c.Failed > 1 && q.Claim == "ONLY_"+f.Regression.Case
	}
	return false
}
