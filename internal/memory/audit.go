package memory

import (
	"context"
	"math"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/vitacore/vitacore/internal/core"
	"github.com/vitacore/vitacore/internal/store/sqlcgen"
)

var _ core.RetrievalAuditCacheRecorder = (*Service)(nil)

// Fast upstream replies can arrive before the asynchronous audit insert commits.
func (s *Service) waitForRetrievalAudit(ctx context.Context, tenant, request string) error {
	if s.pool == nil {
		return errMemoryDB
	}
	if pending, ok := s.pendingAudits.Load(retrievalAuditKey{tenant, request}); ok {
		select {
		case <-pending.(chan struct{}):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return ctx.Err()
}

func (s *Service) RecordRetrievalCacheUsage(ctx context.Context, tenantID, requestID string, cacheReadTokens, cacheWriteTokens int) error {
	if requestID == "" || (cacheReadTokens <= 0 && cacheWriteTokens <= 0) {
		return nil
	}
	tenantID = s.tenant(tenantID)
	if err := s.waitForRetrievalAudit(ctx, tenantID, requestID); err != nil {
		return err
	}
	return sqlcgen.New(s.pool).UpdateRetrievalAuditCacheTokens(ctx, sqlcgen.UpdateRetrievalAuditCacheTokensParams{
		TenantID: tenantID, RequestID: requestID,
		CacheReadTokens:  pgtype.Int4{Int32: int32(min(cacheReadTokens, math.MaxInt32)), Valid: cacheReadTokens > 0},
		CacheWriteTokens: pgtype.Int4{Int32: int32(min(cacheWriteTokens, math.MaxInt32)), Valid: cacheWriteTokens > 0},
	})
}

// RecordRetrievalPrompt updates the audit if pinned briefings or a concurrently
// refreshed persona changed the prefix after recall began.
func (s *Service) RecordRetrievalPrompt(ctx context.Context, tenantID, requestID, commit, prefix string) error {
	tenantID = s.tenant(tenantID)
	if err := s.waitForRetrievalAudit(ctx, tenantID, requestID); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `UPDATE retrieval_audit_logs
		SET persona_commit_sha = $3, prefix_cache_key = $4 WHERE tenant_id = $1 AND request_id = $2`,
		tenantID, requestID, optionalText(commit), optionalText(prefix))
	return err
}
