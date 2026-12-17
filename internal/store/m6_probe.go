package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// RecordProbeBatchAudit writes one admin_audit_logs row for a provider batch probe.
// Only provider IDs and outcome counts are stored, never API keys or raw errors.
func (s *Store) RecordProbeBatchAudit(ctx context.Context, actor domain.Actor, providerIDs []string, okCount, failedCount int) error {
	if strings.TrimSpace(actor.UserID) == "" {
		return fmt.Errorf("%w: audit actor required", domain.ErrInvalidConfig)
	}
	ids := append([]string{}, providerIDs...)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.audit(ctx, tx, actor, "provider.probe_batch", "providers", map[string]any{
		"provider_ids": ids,
		"ok_count":     okCount,
		"failed_count": failedCount,
	}); err != nil {
		return err
	}
	return tx.Commit()
}
