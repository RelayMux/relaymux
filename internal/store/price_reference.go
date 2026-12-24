package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const referenceSourceColumns = `id, enabled, last_check, last_success, last_error,
	COALESCE(latest_id, ''), COALESCE(previous_id, ''), etag, last_modified, parser_version`

func scanReferenceSource(row rowScanner) (domain.ReferenceSourceState, error) {
	var s domain.ReferenceSourceState
	err := row.Scan(&s.ID, &s.Enabled, &s.LastCheck, &s.LastSuccess, &s.LastError, &s.LatestID, &s.PreviousID, &s.ETag, &s.LastModified, &s.ParserVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return s, domain.ErrNotFound
	}
	return s, err
}

func (s *Store) ReferenceSource(ctx context.Context, id string) (domain.ReferenceSourceState, error) {
	q := s.rebind(`SELECT ` + referenceSourceColumns + ` FROM price_reference_sources WHERE id = ?`)
	return scanReferenceSource(s.db.QueryRowContext(ctx, q, id))
}

func (s *Store) SetReferenceSourceEnabled(ctx context.Context, actor domain.Actor, id string, enabled bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.rebind(`UPDATE price_reference_sources SET enabled = ?, next_check = 0 WHERE id = ?`)
	res, err := tx.ExecContext(ctx, q, enabled, id)
	if err := referenceAffected(res, err, domain.ErrNotFound); err != nil {
		return err
	}
	if err := s.audit(ctx, tx, actor, "price_reference.configure", id, map[string]bool{"enabled": enabled}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ClaimReferenceSource(ctx context.Context, id string, now time.Time, duration time.Duration, manual bool) (domain.ReferenceSourceState, string, error) {
	token := newID("pr_lease")
	q := s.rebind(`UPDATE price_reference_sources SET lease_token = ?, lease_until = ?
		WHERE id = ? AND lease_until <= ? AND (? OR (enabled AND next_check <= ?))
		RETURNING ` + referenceSourceColumns)
	state, err := scanReferenceSource(s.db.QueryRowContext(ctx, q, token, now.Add(duration).Unix(), id, now.Unix(), manual, now.Unix()))
	return state, token, err
}

type ReferenceCheck struct {
	Version      domain.ReferenceVersion
	Prices       []domain.ReferencePrice
	ETag         string
	LastModified string
	Failure      string
}

// CompleteReferenceSource fences the writer before recording a candidate.
// A failed check keeps the last structurally valid snapshot and its validators.
func (s *Store) CompleteReferenceSource(ctx context.Context, id, token string, now, next time.Time, check ReferenceCheck) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := s.rebind(`UPDATE price_reference_sources SET lease_until = 0, lease_token = '', last_check = ?,
		next_check = ?, last_error = ? WHERE id = ? AND lease_token = ? AND lease_until > ?
		RETURNING COALESCE(latest_id, '')`)
	var prior string
	if err := tx.QueryRowContext(ctx, q, now.Unix(), next.Unix(), check.Failure, id, token, now.Unix()).Scan(&prior); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrConflict
		}
		return err
	}
	if check.Failure != "" {
		return tx.Commit()
	}
	latest := prior
	if len(check.Prices) > 0 {
		latest, err = s.insertReferenceVersion(ctx, tx, id, prior, now.Unix(), check)
		if err != nil {
			return err
		}
	}
	if latest == "" {
		return fmt.Errorf("%w: check has no price reference version", domain.ErrInvalidConfig)
	}
	q = s.rebind(`UPDATE price_reference_sources SET last_success = ?, etag = ?, last_modified = ?, parser_version = ?,
		previous_id = CASE WHEN COALESCE(latest_id, '') <> ? THEN latest_id ELSE previous_id END, latest_id = ? WHERE id = ?`)
	if _, err := tx.ExecContext(ctx, q, now.Unix(), check.ETag, check.LastModified, check.Version.ParserVersion, latest, latest, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) insertReferenceVersion(ctx context.Context, tx *sql.Tx, source, previous string, observed int64, check ReferenceCheck) (string, error) {
	rows, err := json.Marshal(check.Prices)
	if err != nil {
		return "", err
	}
	v := check.Version
	q := s.rebind(`INSERT INTO price_reference_versions
		(id, source_id, digest, source_digest, parser_version, observed_at, entry_count, rows_json, previous_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, NULLIF(?, '')) ON CONFLICT (source_id, parser_version, digest) DO NOTHING`)
	if _, err := tx.ExecContext(ctx, q, newID("prv"), source, v.Digest, v.SourceDigest, v.ParserVersion, observed, len(check.Prices), string(rows), previous); err != nil {
		return "", err
	}
	var id string
	q = s.rebind(`SELECT id FROM price_reference_versions WHERE source_id = ? AND parser_version = ? AND digest = ?`)
	err = tx.QueryRowContext(ctx, q, source, v.ParserVersion, v.Digest).Scan(&id)
	return id, err
}

const referenceVersionColumns = `v.id, v.source_id, v.digest, v.source_digest, v.parser_version, v.observed_at,
	v.entry_count, COALESCE(v.previous_id, ''), COALESCE(r.reviewed_at, 0), COALESCE(r.effective_at, 0), COALESCE(r.reason, '')`

func referenceVersionFields(v *domain.ReferenceVersion) []any {
	return []any{&v.ID, &v.SourceID, &v.Digest, &v.SourceDigest, &v.ParserVersion, &v.ObservedAt,
		&v.EntryCount, &v.PreviousID, &v.ReviewedAt, &v.EffectiveAt, &v.ReviewReason}
}

func (s *Store) ReferenceVersions(ctx context.Context, source string) ([]domain.ReferenceVersion, error) {
	q := s.rebind(`SELECT ` + referenceVersionColumns + ` FROM price_reference_versions v
		JOIN price_reference_sources s ON s.id = v.source_id
		LEFT JOIN price_reference_reviews r ON r.version_id = v.id WHERE v.source_id = ?
		ORDER BY CASE WHEN v.id = s.latest_id THEN 0 ELSE 1 END, v.observed_at DESC, v.id DESC LIMIT 30`)
	rows, err := s.db.QueryContext(ctx, q, source)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	versions := []domain.ReferenceVersion{}
	for rows.Next() {
		var v domain.ReferenceVersion
		if err := rows.Scan(referenceVersionFields(&v)...); err != nil {
			return nil, err
		}
		versions = append(versions, v)
	}
	return versions, rows.Err()
}

func (s *Store) ReferenceVersion(ctx context.Context, id string) (domain.ReferenceVersion, []domain.ReferencePrice, error) {
	return s.referenceVersionFrom(ctx, s.db, id)
}

func (s *Store) referenceVersionFrom(ctx context.Context, db rowReader, id string) (domain.ReferenceVersion, []domain.ReferencePrice, error) {
	var v domain.ReferenceVersion
	var raw string
	q := s.rebind(`SELECT ` + referenceVersionColumns + `, v.rows_json FROM price_reference_versions v
		LEFT JOIN price_reference_reviews r ON r.version_id = v.id WHERE v.id = ?`)
	err := db.QueryRowContext(ctx, q, id).Scan(append(referenceVersionFields(&v), &raw)...)
	if errors.Is(err, sql.ErrNoRows) {
		err = domain.ErrNotFound
	}
	if err != nil {
		return v, nil, err
	}
	var prices []domain.ReferencePrice
	err = json.Unmarshal([]byte(raw), &prices)
	return v, prices, err
}

func (s *Store) VerifyReferenceVersion(ctx context.Context, actor domain.Actor, id, digest, reason string, since time.Time) error {
	return s.VerifyReferenceEffective(ctx, actor, id, digest, reason, since, 0)
}

func (s *Store) VerifyReferenceEffective(ctx context.Context, actor domain.Actor, id, digest, reason string, since time.Time, effectiveAt int64) error {
	reason = strings.TrimSpace(reason)
	if reason == "" || len(reason) > 1024 || len(digest) != 64 || effectiveAt < 0 {
		return fmt.Errorf("%w: review needs the version digest and a reason", domain.ErrInvalidConfig)
	}
	now := time.Now().UTC().Unix()
	if effectiveAt == 0 {
		effectiveAt = now
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Serialize verification with refresh. Third-party discoveries cannot be verified as official prices.
	q := s.rebind(`UPDATE price_reference_sources SET enabled = enabled WHERE id = ? AND last_error = '' AND last_success >= ?
		AND latest_id = (SELECT id FROM price_reference_versions WHERE id = ? AND digest = ?)`)
	res, err := tx.ExecContext(ctx, q, domain.PriceSourceOpenAIStandard, since.Unix(), id, digest)
	if err := referenceAffected(res, err, domain.ErrConflict); err != nil {
		return err
	}
	q = s.rebind(`INSERT INTO price_reference_reviews (version_id, actor_id, reason, reviewed_at, effective_at)
		VALUES (?, ?, ?, ?, ?) ON CONFLICT (version_id) DO NOTHING`)
	res, err = tx.ExecContext(ctx, q, id, actor.UserID, reason, now, effectiveAt)
	if err := referenceAffected(res, err, domain.ErrConflict); err != nil {
		return err
	}
	if err := s.audit(ctx, tx, actor, "price_reference.verify", id, map[string]any{"digest": digest, "reason": reason, "effective_at": effectiveAt}); err != nil {
		return err
	}
	return tx.Commit()
}

func referenceAffected(res sql.Result, err, missing error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return missing
	}
	return err
}
