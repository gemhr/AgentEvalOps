package main

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"

	aq "agentevalops/go-backend/internal/agentquality"
)

type inputPayload struct {
	Report  aq.BasebandReport `json:"report"`
	Truth   aq.BasebandTruth  `json:"truth"`
	TraceID string            `json:"trace_id"`
}

const (
	errInput    = "invalid input"
	errEmptyRep = "empty report"
	errSchema   = "invalid schema"
	errFindings = "invalid findings"
	errEvidence = "missing evidence"
	errEmptyTr  = "empty truth"
	errDigest   = "digest mismatch"
	errTraceID  = "invalid trace_id"
)

var traceIDRe = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

func die(msg string) {
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(2)
}

func reportEmpty(r aq.BasebandReport) bool {
	return r.Schema == "" && r.IncidentID == "" && r.ExecutionID == "" &&
		r.InputDigest == "" && r.Summary == "" && r.Decidability == "" &&
		len(r.Findings) == 0 && len(r.Uncertainties) == 0
}

func truthEmpty(t aq.BasebandTruth) bool {
	return t.Version == "" && t.Visibility == "" && t.InputDigest == "" &&
		t.Decidability == "" && t.Category == "" && t.Mechanism == "" &&
		t.Owner == "" && t.Action == ""
}

func main() {
	var in inputPayload
	if err := json.NewDecoder(os.Stdin).Decode(&in); err != nil {
		die(errInput)
	}

	if reportEmpty(in.Report) {
		die(errEmptyRep)
	}
	if in.Report.Schema != "baseband-diagnosis.v1" {
		die(errSchema)
	}
	if len(in.Report.Findings) != 1 {
		die(errFindings)
	}
	if len(in.Report.Findings[0].Support) == 0 {
		die(errEvidence)
	}
	if truthEmpty(in.Truth) {
		die(errEmptyTr)
	}
	if !regexp.MustCompile("^[0-9a-f]{64}$").MatchString(in.Report.InputDigest) || in.Report.InputDigest != in.Truth.InputDigest || in.Report.Findings[0].Support[0].Digest != in.Report.InputDigest || in.Report.IncidentID != in.TraceID || in.Report.Findings[0].Support[0].ID != in.TraceID || in.Report.ExecutionID == "" || in.Truth.Category == "" || in.Truth.Action == "" || in.Truth.Owner == "" || in.Truth.Mechanism == "" || in.Truth.Decidability == "" {
		die(errDigest)
	}
	if !traceIDRe.MatchString(in.TraceID) {
		die(errTraceID)
	}

	scores := aq.BasebandScore(in.Report, in.Truth)
	verdict := "PASS"
	for _, ok := range scores {
		if !ok {
			verdict = "REVIEW"
			break
		}
	}

	out := struct {
		TraceID    string          `json:"trace_id"`
		IncidentID string          `json:"incident_id"`
		Scores     map[string]bool `json:"scores"`
		Verdict    string          `json:"verdict"`
	}{
		TraceID:    in.TraceID,
		IncidentID: in.Report.IncidentID,
		Scores:     scores,
		Verdict:    verdict,
	}

	if err := json.NewEncoder(os.Stdout).Encode(out); err != nil {
		die(errInput)
	}
}
