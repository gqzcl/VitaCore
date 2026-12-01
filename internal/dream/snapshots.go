package dream

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Use PostgreSQL's row representation so staging and review compare the same
// JSON, including generated fields and range bounds.
func loadBeforeStates(ctx context.Context, tx pgx.Tx, tenant string, proposals []proposal) error {
	byTable := make(map[string][]uuid.UUID)
	for _, p := range proposals {
		if p.target.ID != uuid.Nil {
			byTable[p.target.Table] = append(byTable[p.target.Table], p.target.ID)
		}
	}
	before := make(map[rowKey]json.RawMessage)
	for table, ids := range byTable {
		var idColumn string
		switch table {
		case episodesTable:
			idColumn = "episode_id"
		case edgesTable:
			idColumn = "edge_id"
		case rulesTable:
			idColumn = "rule_id"
		case modelsTable:
			idColumn = "model_page_id"
		default:
			return fmt.Errorf("unsupported dream snapshot table %q", table)
		}
		query := fmt.Sprintf("SELECT %[1]s, to_jsonb(t) FROM %[2]s t WHERE tenant_id = $1 AND %[1]s = ANY($2::uuid[])", idColumn, table)
		rows, err := tx.Query(ctx, query, tenant, ids)
		if err != nil {
			return err
		}
		var id uuid.UUID
		var state json.RawMessage
		_, err = pgx.ForEachRow(rows, []any{&id, &state}, func() error {
			before[rowKey{Table: table, ID: id}] = state
			return nil
		})
		if err != nil {
			return err
		}
	}
	for i := range proposals {
		key := proposals[i].target
		if key.ID != uuid.Nil {
			state, ok := before[key]
			if !ok {
				return fmt.Errorf("read dream snapshot for %s %s: %w", key.Table, key.ID, pgx.ErrNoRows)
			}
			proposals[i].before = state
		}
	}
	return nil
}
