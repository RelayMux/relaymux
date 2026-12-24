package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/RelayMux/relaymux/internal/domain"
)

type ReferenceContractDraft struct {
	Revision    int64           `json:"revision"`
	EffectiveAt int64           `json:"effective_at"`
	Contract    json.RawMessage `json:"contract"`
}

func (s *Store) ReferenceContractDraft(ctx context.Context, provider string, asOf int64) (ReferenceContractDraft, error) {
	return s.referenceContractFrom(ctx, s.db, provider, asOf)
}

func (s *Store) referenceContractFrom(ctx context.Context, db rowReader, provider string, asOf int64) (ReferenceContractDraft, error) {
	var draft ReferenceContractDraft
	var raw string
	q := s.rebind(`SELECT revision, effective_at, contract_json FROM reference_contract_versions
		WHERE provider_id = ? AND (? = 0 OR effective_at <= ?)
		ORDER BY CASE WHEN ? = 0 THEN 0 ELSE effective_at END DESC, revision DESC LIMIT 1`)
	err := db.QueryRowContext(ctx, q, provider, asOf, asOf, asOf).Scan(&draft.Revision, &draft.EffectiveAt, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return draft, domain.ErrNotFound
	}
	draft.Contract = json.RawMessage(raw)
	return draft, err
}

func (s *Store) SaveReferenceContractDraft(ctx context.Context, actor domain.Actor, provider string, draft ReferenceContractDraft) (ReferenceContractDraft, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return draft, err
	}
	defer tx.Rollback()
	if err := s.allowLedgerAdmission(ctx, tx); err != nil {
		return draft, err
	}
	r, err := tx.ExecContext(ctx, s.rebind(`UPDATE providers SET name = name WHERE id = ?`), provider)
	if err := referenceAffected(r, err, domain.ErrNotFound); err != nil {
		return draft, err
	}
	var current int64
	q := s.rebind(`SELECT COALESCE(MAX(revision), 0) FROM reference_contract_versions WHERE provider_id = ?`)
	if err := tx.QueryRowContext(ctx, q, provider).Scan(&current); err != nil {
		return draft, err
	}
	if current != draft.Revision {
		return draft, domain.ErrConflict
	}
	draft.Revision++
	q = s.rebind(`INSERT INTO reference_contract_versions (provider_id, revision, effective_at, contract_json) VALUES (?, ?, ?, ?)`)
	if _, err := tx.ExecContext(ctx, q, provider, draft.Revision, draft.EffectiveAt, string(draft.Contract)); err != nil {
		return draft, err
	}
	if err := s.audit(ctx, tx, actor, "reference_contract.save_draft", provider, draft); err != nil {
		return draft, err
	}
	return draft, tx.Commit()
}
