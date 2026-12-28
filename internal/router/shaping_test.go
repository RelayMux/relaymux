package router

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestRouterProactiveShapingAndBoundedWaitQueue(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "shaping-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	rt := New(st)
	var mu sync.Mutex
	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	rt.nowFn = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}

	prov := domain.Provider{
		ID:             "prv_shaping",
		MaxConcurrency: 5,
		RPMLimit:       2,
		TPMLimit:       1000,
		MaxQueueWaitMs: 2000,
	}

	// 1. Proactive RPM limit=2 allows 2 calls, 3rd returns PermitRateSaturated immediately (no wait, no circuit trip).
	p1, st1 := rt.AcquireProviderPermit(prov, 200)
	if st1 != PermitAcquired || p1 == nil {
		t.Fatalf("p1 status = %v", st1)
	}
	p1.Release()
	p1.RecordActualTokens(500)

	p2, st2 := rt.AcquireProviderPermit(prov, 200)
	if st2 != PermitAcquired || p2 == nil {
		t.Fatalf("p2 status = %v", st2)
	}
	p2.Release()

	start := time.Now()
	_, st3 := rt.AcquireProviderPermitWait(ctx, prov, 100, time.Second)
	if st3 != PermitRateSaturated {
		t.Fatalf("expected PermitRateSaturated on 3rd RPM hit, got %v", st3)
	}
	if time.Since(start) > 200*time.Millisecond {
		t.Fatalf("proactive RPM hit waited instead of failing over immediately: %v", time.Since(start))
	}

	// Advance 61s -> RPM clears; test proactive TPM calibration.
	mu.Lock()
	now = now.Add(61 * time.Second)
	mu.Unlock()
	provTPM := domain.Provider{ID: "prv_tpm", MaxConcurrency: 5, TPMLimit: 1000}
	pt1, stt1 := rt.AcquireProviderPermit(provTPM, 300)
	if stt1 != PermitAcquired {
		t.Fatalf("pt1 status = %v", stt1)
	}
	pt1.Release()
	pt1.RecordActualTokens(920) // Post-Release calibration!
	if rt.ProviderShapingAvailable(provTPM, 100) {
		t.Fatal("ProviderShapingAvailable should be false when 920+100 > 1000")
	}
	if _, stt2 := rt.AcquireProviderPermit(provTPM, 100); stt2 != PermitRateSaturated {
		t.Fatalf("expected PermitRateSaturated after TPM calibration, got %v", stt2)
	}

	// 2. Bounded FIFO wait queue + unified slot sharing with AcquireProviderSlot (real clock).
	realRT := New(st)
	qProv := domain.Provider{
		ID:             "prv_queue",
		MaxConcurrency: 2,
		MaxQueueWaitMs: 1500,
		MaxQueueDepth:  4,
	}

	// Hold 1 slot via legacy AcquireProviderSlot (used by multimodal); release must wake AcquireProviderPermitWait!
	legacyRelease := realRT.AcquireProviderSlot(qProv.ID, qProv.MaxConcurrency)
	if legacyRelease == nil {
		t.Fatal("legacy slot acquire failed")
	}
	secondPermit, stSecond := realRT.AcquireProviderPermit(qProv, 0)
	if stSecond != PermitAcquired {
		t.Fatal("second slot acquire failed")
	}

	woke := make(chan PermitStatus, 1)
	go func() {
		p, st := realRT.AcquireProviderPermitWait(ctx, qProv, 0, time.Second)
		if p != nil {
			p.Release()
		}
		woke <- st
	}()
	time.Sleep(30 * time.Millisecond)
	legacyRelease() // Must wake the queued waiter!
	if got := <-woke; got != PermitAcquired {
		t.Fatalf("legacy slot release failed to wake queued waiter: %v", got)
	}
	secondPermit.Release()

	// 6 concurrent bursts on concurrency=2, queue_depth=4 -> 6/6 succeed.
	var okCount atomic.Int32
	var wg sync.WaitGroup
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, st := realRT.AcquireProviderPermitWait(ctx, qProv, 0, 2*time.Second)
			if st != PermitAcquired {
				t.Errorf("burst waiter failed: %v", st)
				return
			}
			okCount.Add(1)
			time.Sleep(35 * time.Millisecond)
			p.Release()
		}()
	}
	wg.Wait()
	if okCount.Load() != 6 {
		t.Fatalf("okCount = %d, want 6", okCount.Load())
	}

	// Queue depth overflow -> PermitQueueFull immediately.
	smallProv := domain.Provider{ID: "prv_small", MaxConcurrency: 1, MaxQueueWaitMs: 2000, MaxQueueDepth: 1}
	holder, _ := realRT.AcquireProviderPermit(smallProv, 0)
	defer holder.Release()
	waitCtx, cancelWait := context.WithCancel(ctx)
	defer cancelWait()
	go func() {
		p, _ := realRT.AcquireProviderPermitWait(waitCtx, smallProv, 0, 2*time.Second)
		if p != nil {
			p.Release()
		}
	}()
	for range 40 {
		if realRT.ProviderQueueDepth(smallProv.ID) == 1 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, stFull := realRT.AcquireProviderPermitWait(ctx, smallProv, 0, 2*time.Second); stFull != PermitQueueFull {
		t.Fatalf("expected PermitQueueFull when depth=1 reached, got %v", stFull)
	}
}
