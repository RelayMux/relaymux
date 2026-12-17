package store

import (
	"context"
	"sort"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// ListActiveUserSessions returns safe views of unexpired sessions owned by userID, newest first.
// Secrets (token_hash, csrf_token) are never selected from storage.
func (s *Store) ListActiveUserSessions(ctx context.Context, userID string, now time.Time) ([]domain.SessionView, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return []domain.SessionView{}, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`
		SELECT id, ip_addr, user_agent, expires_at, created_at
		FROM sessions
		WHERE user_id = ?
		ORDER BY created_at DESC, id DESC
	`), userID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := []domain.SessionView{}
	for rows.Next() {
		var (
			view   domain.SessionView
			ea, ca any
		)
		if err := rows.Scan(&view.ID, &view.IPAddr, &view.UserAgent, &ea, &ca); err != nil {
			return nil, err
		}
		view.ExpiresAt = parseSQLTime(ea)
		view.CreatedAt = parseSQLTime(ca)
		if !view.ExpiresAt.After(now.UTC()) {
			continue
		}
		out = append(out, view)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out, nil
}

// DeleteUserSession deletes one session owned by userID.
// Sessions owned by another user (or missing) yield domain.ErrNotFound.
func (s *Store) DeleteUserSession(ctx context.Context, userID, sessionID string) error {
	userID = strings.TrimSpace(userID)
	sessionID = strings.TrimSpace(sessionID)
	if userID == "" || sessionID == "" {
		return domain.ErrNotFound
	}
	res, err := s.db.ExecContext(ctx, s.rebind(`DELETE FROM sessions WHERE id = ? AND user_id = ?`), sessionID, userID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return domain.ErrNotFound
	}
	return nil
}
