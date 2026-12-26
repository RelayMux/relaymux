package api

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	statusMemCacheTTL = 30 * time.Second
	statusBaselineTTL = 20 * time.Minute
)

type statusEncodedPayload struct {
	body []byte
	etag string
}

type statusMemEntry struct {
	snap      domain.StatusSnapshot
	summary   string
	checkedAt int64
	fresh     statusEncodedPayload
	stale     statusEncodedPayload
	storeGen  uint64
	cachedAt  time.Time
}

type statusBaselineEntry struct {
	samples    []store.StatusSample
	computedAt time.Time
}

type statusMemoryCache struct {
	mu        sync.RWMutex
	now       func() time.Time
	snapshots map[string]*statusMemEntry
	baselines map[string]*statusBaselineEntry
}

func newStatusMemoryCache() *statusMemoryCache {
	return &statusMemoryCache{
		snapshots: map[string]*statusMemEntry{},
		baselines: map[string]*statusBaselineEntry{},
	}
}

func (c *statusMemoryCache) currentTime() time.Time {
	if c != nil && c.now != nil {
		return c.now().UTC()
	}
	return time.Now().UTC()
}

func isStatusSnapshotStale(checkedAt int64, now time.Time) bool {
	if checkedAt <= 0 {
		return false
	}
	return now.Sub(time.Unix(checkedAt, 0)) > statusMaxAge
}

func statusETag(body []byte) string {
	sum := sha256.Sum256(body)
	return fmt.Sprintf(`"%x"`, sum[:16])
}

func matchIfNoneMatch(header, etag string) bool {
	header = strings.TrimSpace(header)
	if header == "" || etag == "" {
		return false
	}
	target := strings.TrimPrefix(etag, "W/")
	for _, token := range strings.Split(header, ",") {
		candidate := strings.TrimSpace(token)
		if candidate == "*" {
			return true
		}
		if strings.TrimPrefix(candidate, "W/") == target {
			return true
		}
	}
	return false
}

func encodeStatusSnapshot(snap domain.StatusSnapshot) (statusEncodedPayload, error) {
	body, err := json.Marshal(snap)
	if err != nil {
		return statusEncodedPayload{}, err
	}
	return statusEncodedPayload{body: body, etag: statusETag(body)}, nil
}

func (c *statusMemoryCache) entryFreshLocked(entry *statusMemEntry, now time.Time, storeGen uint64) bool {
	return entry != nil &&
		entry.storeGen == storeGen &&
		!now.Before(entry.cachedAt) &&
		now.Sub(entry.cachedAt) < statusMemCacheTTL
}

func (c *statusMemoryCache) getSummary(site string, now time.Time, storeGen uint64) (string, int64, bool) {
	if c == nil {
		return "", 0, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry := c.snapshots[site]
	if !c.entryFreshLocked(entry, now, storeGen) {
		return "", 0, false
	}
	if isStatusSnapshotStale(entry.checkedAt, now) {
		return domain.StatusUnknown, entry.checkedAt, true
	}
	return entry.summary, entry.checkedAt, true
}

func (c *statusMemoryCache) getPayload(site string, now time.Time, storeGen uint64) (statusEncodedPayload, bool) {
	if c == nil {
		return statusEncodedPayload{}, false
	}
	c.mu.RLock()
	entry := c.snapshots[site]
	if !c.entryFreshLocked(entry, now, storeGen) {
		c.mu.RUnlock()
		return statusEncodedPayload{}, false
	}
	stale := isStatusSnapshotStale(entry.checkedAt, now)
	if !stale {
		payload := entry.fresh
		c.mu.RUnlock()
		return payload, true
	}
	if len(entry.stale.body) > 0 {
		payload := entry.stale
		c.mu.RUnlock()
		return payload, true
	}
	c.mu.RUnlock()

	// Lazily encode and cache the stale representation under write lock.
	c.mu.Lock()
	defer c.mu.Unlock()
	entry = c.snapshots[site]
	if !c.entryFreshLocked(entry, now, storeGen) {
		return statusEncodedPayload{}, false
	}
	if !isStatusSnapshotStale(entry.checkedAt, now) {
		return entry.fresh, true
	}
	if len(entry.stale.body) == 0 {
		staleSnap := entry.snap
		staleSnap.Stale = true
		staleSnap.Summary = domain.StatusUnknown
		encoded, err := encodeStatusSnapshot(staleSnap)
		if err != nil {
			return statusEncodedPayload{}, false
		}
		entry.stale = encoded
	}
	return entry.stale, true
}

func (c *statusMemoryCache) set(site string, snap domain.StatusSnapshot, now time.Time, storeGen uint64) (summary string, checkedAt int64, payload statusEncodedPayload, err error) {
	freshSnap := snap
	freshSnap.Stale = false
	freshPayload, err := encodeStatusSnapshot(freshSnap)
	if err != nil {
		return "", 0, statusEncodedPayload{}, err
	}
	entry := &statusMemEntry{
		snap:      freshSnap,
		summary:   freshSnap.Summary,
		checkedAt: freshSnap.CheckedAt,
		fresh:     freshPayload,
		storeGen:  storeGen,
		cachedAt:  now,
	}
	var outPayload statusEncodedPayload
	outSummary := entry.summary
	if isStatusSnapshotStale(entry.checkedAt, now) {
		staleSnap := freshSnap
		staleSnap.Stale = true
		staleSnap.Summary = domain.StatusUnknown
		stalePayload, err := encodeStatusSnapshot(staleSnap)
		if err != nil {
			return "", 0, statusEncodedPayload{}, err
		}
		entry.stale = stalePayload
		outPayload = stalePayload
		outSummary = domain.StatusUnknown
	} else {
		outPayload = freshPayload
	}
	if c != nil {
		c.mu.Lock()
		c.snapshots[site] = entry
		c.mu.Unlock()
	}
	return outSummary, entry.checkedAt, outPayload, nil
}

func (c *statusMemoryCache) invalidate(site string) {
	if c == nil {
		return
	}
	c.mu.Lock()
	delete(c.snapshots, site)
	c.mu.Unlock()
}

func (c *statusMemoryCache) invalidateAll() {
	if c == nil {
		return
	}
	c.mu.Lock()
	clear(c.snapshots)
	c.mu.Unlock()
}

func (c *statusMemoryCache) getBaseline(site string, at time.Time) ([]store.StatusSample, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	entry := c.baselines[site]
	if entry == nil || at.Before(entry.computedAt) || at.Sub(entry.computedAt) >= statusBaselineTTL {
		return nil, false
	}
	return entry.samples, true
}

func (c *statusMemoryCache) setBaseline(site string, samples []store.StatusSample, at time.Time) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.baselines[site] = &statusBaselineEntry{
		samples:    samples,
		computedAt: at,
	}
	c.mu.Unlock()
}
