package postgres

import (
	"agentevalops/go-backend/internal/asset"
	"agentevalops/go-backend/internal/catalog"
	"context"
	"encoding/json"
	"github.com/jackc/pgx/v5"
)

// 仅比较已封存版本。项目事务锁使并发发布在 READ COMMITTED 下看到前一笔提交。
func checkSampling(ctx context.Context, tx pgx.Tx, scope asset.Scope, ref asset.Ref, c catalog.CaseContent) error {
	s, err := c.Sampling()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 36))", scope.ProjectID); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, "SELECT entity_id::text,canonical_bytes FROM evaluation_case_versions WHERE project_id=$1 AND sealed", scope.ProjectID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var raw []byte
		var prior asset.Content[catalog.CaseContent]
		if err = rows.Scan(&id, &raw); err != nil {
			return err
		}
		if err = json.Unmarshal(raw, &prior); err != nil {
			return err
		}
		t, err := prior.Body.Sampling()
		if err != nil {
			return err
		}
		if (s.Purpose == catalog.Holdout) != (t.Purpose == catalog.Holdout) && (id == ref.EntityID || s.Overlaps(t) || c.Input.Digest() == prior.Body.Input.Digest()) {
			return asset.ErrConflict
		}
	}
	return rows.Err()
}
