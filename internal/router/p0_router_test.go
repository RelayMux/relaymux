package router

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
	"modernc.org/sqlite"
)

func TestRouterRecordFailureDebounceAndSlotIsolation(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "router-p0-fixture"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name:           "debounce-prov",
		ProtocolType:   domain.ProtocolOpenAIChat,
		BaseURL:        "https://debounce.example.test",
		APIKey:         "sk-secret",
		MaxConcurrency: 4,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}

	var healthWrites atomic.Int64
	conn, err := st.SQLDB().Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = conn.Raw(func(raw any) error {
		return raw.(sqlite.AuthorizerRegisterer).RegisterAuthorizer(func(action sqlite.AuthorizerActionCode, table, col, _, _ string) sqlite.AuthorizerReturnCode {
			if action == sqlite.AuthUpdate && table == "providers" && col == "health_status" {
				healthWrites.Add(1)
			}
			return sqlite.AuthorizerOK
		})
	})
	_ = conn.Close()
	if err != nil {
		t.Fatal(err)
	}

	rt := New(st)
	base := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	now := base
	rt.nowFn = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}

	// 1. Initial 429 trips circuit and persists once.
	rt.RecordFailure(ctx, prov, http.StatusTooManyRequests, "", nil)
	if got := healthWrites.Load(); got != 1 {
		t.Fatalf("first RecordFailure persisted %d times, want 1", got)
	}

	// 2. Repeated 429 within < 5s extension must skip redundant DB writes.
	nowMu.Lock()
	now = base.Add(2 * time.Second)
	nowMu.Unlock()
	rt.RecordFailure(ctx, prov, http.StatusTooManyRequests, "", nil)
	if got := healthWrites.Load(); got != 1 {
		t.Fatalf("debounced RecordFailure persisted %d times, want 1", got)
	}

	// 3. Escalating from 429 to 401 auth circuit must persist immediately and extend to 60s.
	rt.RecordFailure(ctx, prov, http.StatusUnauthorized, "", nil)
	if got := healthWrites.Load(); got != 2 {
		t.Fatalf("auth escalation persisted %d times, want 2", got)
	}

	// 4. Subsequent 502 (30s) must neither shorten the 60s auth cooldown nor write DB.
	nowMu.Lock()
	now = base.Add(4 * time.Second)
	nowMu.Unlock()
	rt.RecordFailure(ctx, prov, http.StatusBadGateway, "", nil)
	if got := healthWrites.Load(); got != 2 {
		t.Fatalf("non-extending 502 persisted %d times, want 2", got)
	}
	until, active := rt.activeCooldown(prov.ID, nil, base.Add(50*time.Second))
	if !active || !until.After(base.Add(60*time.Second)) {
		t.Fatalf("expected 60s auth cooldown preserved past +50s, got active=%v until=%v", active, until)
	}

	// 5. Slot acquisition/release runs concurrently with RecordFailure under -race.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 100 {
				if release := rt.AcquireProviderSlot(prov.ID, 4); release != nil {
					_ = rt.ProviderSlotAvailable(prov.ID, 4)
					release()
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 50 {
			rt.RecordFailure(ctx, prov, http.StatusTooManyRequests, "", nil)
		}
	}()
	wg.Wait()
}
