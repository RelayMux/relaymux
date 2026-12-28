package store

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const (
	defaultKeyLastUsedDebounce = 60 * time.Second
	keyLastUsedMaxEntries      = 4096
)

type keyLastUsedBuffer struct {
	mu           sync.Mutex
	debounce     time.Duration
	pending      map[string]time.Time
	lastRecorded map[string]time.Time
	closed       bool
}

func newKeyLastUsedBuffer() *keyLastUsedBuffer {
	return &keyLastUsedBuffer{
		debounce:     defaultKeyLastUsedDebounce,
		pending:      make(map[string]time.Time),
		lastRecorded: make(map[string]time.Time),
	}
}

func (b *keyLastUsedBuffer) record(id string, now time.Time) {
	if b == nil || id == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	if prev, ok := b.lastRecorded[id]; ok && now.Sub(prev) < b.debounce {
		return
	}
	if len(b.lastRecorded) >= keyLastUsedMaxEntries {
		cutoff := now.Add(-b.debounce)
		for k, ts := range b.lastRecorded {
			if ts.Before(cutoff) {
				delete(b.lastRecorded, k)
			}
		}
		if len(b.lastRecorded) >= keyLastUsedMaxEntries {
			clear(b.lastRecorded)
		}
	}
	if _, exists := b.pending[id]; !exists && len(b.pending) >= keyLastUsedMaxEntries {
		return
	}
	b.lastRecorded[id] = now
	b.pending[id] = now
}

func (b *keyLastUsedBuffer) hasPending() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.pending) > 0
}

func (b *keyLastUsedBuffer) snapshot() map[string]time.Time {
	if b == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.pending) == 0 {
		return nil
	}
	out := b.pending
	b.pending = make(map[string]time.Time)
	return out
}

func (b *keyLastUsedBuffer) clear() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	clear(b.pending)
	clear(b.lastRecorded)
}

func (b *keyLastUsedBuffer) close() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.closed = true
	clear(b.pending)
	clear(b.lastRecorded)
}

// TouchAPIKeyLastUsed debounces API key last_used_at updates in memory (60s per key)
// so high-concurrency inference does not contend on api_keys row locks.
func (s *Store) TouchAPIKeyLastUsed(_ context.Context, id string) {
	if s == nil || s.keyLastUsed == nil {
		return
	}
	s.keyLastUsed.record(strings.TrimSpace(id), time.Now().UTC())
}

// FlushKeyLastUsed persists debounced last_used_at timestamps in a single normal-mode transaction.
// Outside normal maintenance mode, buffered touches are discarded to respect frozen/verifying guards.
func (s *Store) FlushKeyLastUsed(ctx context.Context) error {
	if s == nil || s.keyLastUsed == nil || !s.keyLastUsed.hasPending() {
		return nil
	}
	state, err := s.LedgerMaintenance(ctx)
	if err != nil {
		return err
	}
	if state.Mode != "normal" {
		s.keyLastUsed.clear()
		return nil
	}
	batch := s.keyLastUsed.snapshot()
	if len(batch) == 0 {
		return nil
	}

	tx, err := s.beginLedgerWrite(ctx)
	if errors.Is(err, domain.ErrLedgerMaintenance) {
		s.keyLastUsed.clear()
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	ids := make([]string, 0, len(batch))
	for id := range batch {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	q := s.rebind(`UPDATE api_keys SET last_used_at = ? WHERE id = ? AND (last_used_at IS NULL OR last_used_at < ?)`)
	for _, id := range ids {
		ts := s.nowParam(batch[id])
		if _, err := tx.ExecContext(ctx, q, ts, id, ts); err != nil {
			if errors.Is(classifyDBErr(err), domain.ErrLedgerMaintenance) {
				s.keyLastUsed.clear()
				return nil
			}
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) clearKeyLastUsed() {
	if s != nil && s.keyLastUsed != nil {
		s.keyLastUsed.clear()
	}
}
