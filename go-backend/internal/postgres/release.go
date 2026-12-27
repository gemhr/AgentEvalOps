package postgres

import (
	"agentevalops/go-backend/internal/asset"
	"agentevalops/go-backend/internal/catalog"
	"agentevalops/go-backend/internal/decision"
	ev "agentevalops/go-backend/internal/evaluation"
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
)

func (k Decisions) Release(ctx context.Context, s asset.Scope, id string) (decision.ReleaseReceipt, error) {
	var receipt decision.ReleaseReceipt
	if !asset.ValidID(id) || s.Validate(false) != nil {
		return receipt, asset.ErrInvalid
	}
	var raw []byte
	err := k.Pool.QueryRow(ctx, "SELECT receipt FROM evaluation_release_receipts WHERE project_id=$1 AND id=$2", s.ProjectID, id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return receipt, asset.ErrNotFound
	}
	if err != nil {
		return receipt, err
	}
	err = json.Unmarshal(raw, &receipt)
	return receipt, err
}

func (k Decisions) CreateRelease(ctx context.Context, s ev.Scope, id string, c decision.ReleaseRequest) (decision.ReleaseReceipt, error) {
	r := decision.ReleaseReceipt{ID: id, Mode: "INITIAL", Project: s.ProjectID, Request: c, Decision: decision.Pass, Reasons: []string{}, Cases: []decision.ReleaseCase{}}
	if !s.Create || s.Validate(false) != nil || !asset.ValidID(id) || !asset.ValidID(c.Candidate) || c.Candidate == c.Baseline || c.Baseline != "" && !asset.ValidID(c.Baseline) || c.Policy.Validate() != nil {
		return r, asset.ErrInvalid
	}
	prior, err := k.Release(ctx, s.Scope, id)
	if err == nil {
		if prior.Request != c {
			return r, asset.ErrConflict
		}
		return prior, nil
	}
	if !errors.Is(err, asset.ErrNotFound) {
		return r, err
	}
	tx, err := k.Pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return r, err
	}
	defer tx.Rollback(ctx)
	policy, err := loadVersion[decision.Policy](ctx, tx, policyTables, s.Scope, c.Policy)
	if err != nil {
		return r, err
	}
	if !policy.Content().Body.Offline {
		return r, asset.ErrInvalid
	}
	for i, run := range []string{c.Candidate, c.Baseline} {
		if run == "" {
			continue
		}
		state, err := decisionRun(ctx, tx, s.Scope, run)
		if err != nil {
			return r, err
		}
		if !state.Run.Status.Terminal() {
			return r, asset.ErrConflict
		}
		if state.Run.Snapshot.Input.Dataset == nil {
			return r, asset.ErrInvalid
		}
		dataset, err := loadVersion[catalog.DatasetContent](ctx, tx, datasetTables, s.Scope, state.Run.Snapshot.Input.Dataset.Ref)
		if err != nil {
			return r, err
		}
		if err = r.CheckSide(state, dataset.Content().Body.Cases, i == 1); err != nil {
			return r, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return r, err
	}
	if c.Baseline != "" {
		r.Mode = "REGRESSION"
		ref := func(run string) decision.SourceRef { return decision.SourceRef{Kind: "RUN_SET", Runs: []string{run}} }
		gate, err := k.CreateGate(ctx, s, decision.Command{ID: id, Baseline: ref(c.Baseline), Candidate: ref(c.Candidate), Policy: c.Policy})
		if err != nil {
			return r, err
		}
		r.Comparison = gate.GateID
		if gate.Decision != decision.Pass || gate.Summary.Incomparable > 0 || gate.Summary.Insufficient > 0 || len(gate.CriticalRegressions) > 0 || len(gate.Exceptions) > 0 {
			d := gate.Decision
			if d != decision.Fail {
				d = decision.Blocked
			}
			r.Reject(d, "REGRESSION_NOT_PASSED")
			r.Reasons = append(r.Reasons, gate.Reasons...)
		}
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return r, err
	}
	_, err = k.Pool.Exec(ctx, "INSERT INTO evaluation_release_receipts(project_id,id,receipt) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", s.ProjectID, id, raw)
	if err != nil {
		return r, err
	}
	prior, err = k.Release(ctx, s.Scope, id)
	if err == nil && prior.Request != c {
		return r, asset.ErrConflict
	}
	return prior, err
}
