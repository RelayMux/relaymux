package guardrails

import (
	"container/list"
	"crypto/sha256"
	"encoding/binary"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const verdictCacheLimit = 4096

type cacheEntry struct {
	key     [sha256.Size]byte
	verdict Verdict
	expires time.Time
}

type verdictCache struct {
	mu     sync.Mutex
	items  map[[sha256.Size]byte]*list.Element
	recent list.List
	epoch  atomic.Uint64
	hits   atomic.Uint64
	misses atomic.Uint64
}

func verdictKey(cfg domain.GuardrailsSettings, stage string, input moderationInput) [sha256.Size]byte {
	h := sha256.New()
	var length [8]byte
	write := func(value string) {
		binary.LittleEndian.PutUint64(length[:], uint64(len(value)))
		_, _ = h.Write(length[:])
		_, _ = h.Write([]byte(value))
	}
	if len(cfg.ExternalEndpoints) == 0 {
		ep := domain.GuardrailsExternalEndpoint{Provider: cfg.ExternalProvider, Model: cfg.ExternalModel}
		if ep.Provider == "" {
			ep.Provider = domain.GuardrailsOpenAIModeration
		}
		for _, val := range []string{ep.Provider, cfg.ExternalURL, moderationModel(ep), cfg.ExternalAPIKey,
			stage, cfg.ExternalStage, strconv.FormatBool(cfg.BlockControversial), strconv.FormatBool(cfg.CheckLatestUserOnly), strconv.Itoa(cfg.CacheTTLSec)} {
			write(val)
		}
	} else {
		// Every member shares one verdict namespace for the active pool policy.
		write("endpoint_pool")
		write(strconv.FormatInt(cfg.Revision, 10))
		policies := make([]string, 0, len(cfg.ExternalEndpoints))
		for _, ep := range cfg.EffectiveExternalEndpoints() {
			policies = append(policies, ep.Provider+":"+strconv.FormatBool(ep.BlockControversial)+":"+moderationModel(ep))
		}
		slices.Sort(policies)
		policies = slices.Compact(policies)
		write(strconv.Itoa(len(policies)))
		for _, policy := range policies {
			write(policy)
		}
		for _, val := range []string{stage, cfg.ExternalStage, strconv.FormatBool(cfg.CheckLatestUserOnly), strconv.Itoa(cfg.CacheTTLSec)} {
			write(val)
		}
	}
	write(input.Text)
	for _, image := range input.Images {
		write(image)
	}
	var key [sha256.Size]byte
	h.Sum(key[:0])
	return key
}

func (c *verdictCache) get(key [sha256.Size]byte) (Verdict, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if elem := c.items[key]; elem != nil {
		entry := elem.Value.(cacheEntry)
		if time.Now().Before(entry.expires) {
			c.recent.MoveToFront(elem)
			c.hits.Add(1)
			return entry.verdict, true
		}
		c.remove(elem)
	}
	c.misses.Add(1)
	return Verdict{}, false
}

func (c *verdictCache) put(entry cacheEntry, epoch uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if epoch != c.epoch.Load() {
		return
	}
	if c.items == nil {
		c.items = make(map[[sha256.Size]byte]*list.Element)
	}
	if elem := c.items[entry.key]; elem != nil {
		c.remove(elem)
	}
	c.items[entry.key] = c.recent.PushFront(entry)
	if c.recent.Len() > verdictCacheLimit {
		c.remove(c.recent.Back())
	}
}

func (c *verdictCache) remove(elem *list.Element) {
	c.recent.Remove(elem)
	delete(c.items, elem.Value.(cacheEntry).key)
}

func (e *Engine) InvalidateCache() {
	c := &e.cache
	c.mu.Lock()
	defer c.mu.Unlock()
	c.epoch.Add(1)
	clear(c.items)
	c.recent.Init()
}
