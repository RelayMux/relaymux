package ledger

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

func setupLedgerFixture(t *testing.T, initialBalance int64) (*store.Store, *Service, domain.User, domain.APIKey) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:"})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	u, err := st.CreateUser(ctx, domain.User{
		Email:        "ledger@example.test",
		PasswordHash: "hashed",
		Role:         domain.RoleUser,
		Status:       "active",
		BalanceMicro: initialBalance,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	k, err := st.CreateAPIKey(ctx, domain.APIKey{
		UserID:    u.ID,
		Name:      "k1",
		KeyPrefix: "sk-rm-test...1234",
		KeyHash:   "hash_test_key_1",
		Status:    "active",
	})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	return st, NewService(st, DefaultHoldConfig()), u, k
}

func TestConcurrentCASHoldPreventsOverdraft(t *testing.T) {
	ctx := context.Background()
	const (
		totalSlots = 10
		holdAmt    = int64(100_000)
		workers    = 50
	)
	_, svc, u, k := setupLedgerFixture(t, totalSlots*holdAmt)

	var (
		succeeded    atomic.Int32
		insufficient atomic.Int32
		otherErr     atomic.Int32
		wg           sync.WaitGroup
	)
	start := make(chan struct{})
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_, err := svc.Hold(ctx, store.HoldRequest{
				RequestID: fmt.Sprintf("req_conc_%d", idx),
				UserID:    u.ID,
				APIKeyID:  k.ID,
				ModelID:   "gpt-5.2",
				Endpoint:  "/v1/chat/completions",
				HoldMicro: holdAmt,
			})
			switch {
			case err == nil:
				succeeded.Add(1)
			case errors.Is(err, domain.ErrInsufficientBalance):
				insufficient.Add(1)
			default:
				otherErr.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()

	if succeeded.Load() != totalSlots || insufficient.Load() != workers-totalSlots || otherErr.Load() != 0 {
		t.Fatalf("concurrent CAS holds = ok:%d insuf:%d other:%d, want ok:%d insuf:%d other:0",
			succeeded.Load(), insufficient.Load(), otherErr.Load(), totalSlots, workers-totalSlots)
	}

	summary, err := svc.BalanceSummary(ctx, u.ID)
	if err != nil {
		t.Fatalf("BalanceSummary: %v", err)
	}
	if summary.BalanceMicro != 0 || summary.HeldMicro != totalSlots*holdAmt || summary.DebtMicro != 0 {
		t.Fatalf("unexpected post-race summary: %+v", summary)
	}
}

func TestOverdraftDebtBlocksNewCallsAndAutoRepaysOnTopup(t *testing.T) {
	ctx := context.Background()
	_, svc, u, k := setupLedgerFixture(t, 150_000)

	// Hold 100k (leaves 50k available).
	if _, err := svc.Hold(ctx, store.HoldRequest{
		RequestID: "req_over_1",
		UserID:    u.ID,
		APIKeyID:  k.ID,
		ModelID:   "claude-sonnet-4-6",
		HoldMicro: 100_000,
	}); err != nil {
		t.Fatalf("Hold: %v", err)
	}

	// Settle for 220k -> drains remaining 50k and records 70k debt.
	res, err := svc.Settle(ctx, "req_over_1", 220_000, "stream settle")
	if err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if res.DebtRecorded != 70_000 || res.TotalDebtMicro != 70_000 || res.BalanceAfter != 0 {
		t.Fatalf("unexpected settle result: %+v", res)
	}

	// Duplicate Settle must be idempotent no-op.
	dup, err := svc.Settle(ctx, "req_over_1", 220_000, "dup")
	if err != nil || !dup.AlreadyFinalized {
		t.Fatalf("expected duplicate settle to be idempotent, got %+v err=%v", dup, err)
	}

	// Any new Hold while indebted MUST return ErrOutstandingDebt.
	if _, err := svc.Hold(ctx, store.HoldRequest{
		RequestID: "req_blocked_debt",
		UserID:    u.ID,
		APIKeyID:  k.ID,
		ModelID:   "claude-sonnet-4-6",
		HoldMicro: 1_000,
	}); !errors.Is(err, domain.ErrOutstandingDebt) {
		t.Fatalf("expected ErrOutstandingDebt, got %v", err)
	}

	// Topup 100k -> auto-repays 70k debt first, credits net 30k to balance.
	adj, err := svc.Adjust(ctx, u.ID, 100_000, "topup", "manual recharge", "idem_topup_1")
	if err != nil {
		t.Fatalf("Adjust topup: %v", err)
	}
	if adj.RepaidDebtMicro != 70_000 || adj.NetCreditedMicro != 30_000 || adj.BalanceAfterMicro != 30_000 || adj.RemainingDebt != 0 {
		t.Fatalf("unexpected topup debt-repay result: %+v", adj)
	}

	// Duplicate idempotency key is strictly idempotent.
	adjDup, err := svc.Adjust(ctx, u.ID, 100_000, "topup", "retry", "idem_topup_1")
	if err != nil || !adjDup.Duplicate || adjDup.BalanceAfterMicro != 30_000 {
		t.Fatalf("duplicate topup must be no-op: %+v err=%v", adjDup, err)
	}

	// Now Hold + Release returns exact funds.
	if _, err := svc.Hold(ctx, store.HoldRequest{
		RequestID: "req_rel_1",
		UserID:    u.ID,
		APIKeyID:  k.ID,
		ModelID:   "claude-sonnet-4-6",
		HoldMicro: 10_000,
	}); err != nil {
		t.Fatalf("Hold after debt repay: %v", err)
	}
	if released, err := svc.Release(ctx, "req_rel_1", "upstream 502"); err != nil || !released {
		t.Fatalf("Release failed: released=%v err=%v", released, err)
	}
	sum, _ := svc.BalanceSummary(ctx, u.ID)
	if sum.BalanceMicro != 30_000 || sum.HeldMicro != 0 || sum.DebtMicro != 0 {
		t.Fatalf("post-release balance mismatch: %+v", sum)
	}
}

func TestDynamicPreHoldEstimatorCJKAndMedia(t *testing.T) {
	model := domain.Model{
		ID:               "claude-sonnet-4-6",
		BillingMode:      domain.BillingPerToken,
		InputMicroPer1M:  12_000_000, // 12 credits / 1M in
		OutputMicroPer1M: 60_000_000, // 60 credits / 1M out
		MinHoldMicro:     1_000,
	}
	body := map[string]any{
		"messages": []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{"type": "text", "text": strings.Repeat("模型路由测试", 100)}, // 600 CJK runes -> 720 toks
					map[string]any{"type": "image_url", "image_url": map[string]any{"url": "https://example.test/a.png"}},
				},
			},
		},
		"max_tokens": float64(200),
	}
	inToks := EstimateRequestInputTokens(body, 0)
	if inToks != 1720 {
		t.Fatalf("EstimateRequestInputTokens = %d, want 1720 (720 CJK + 1000 image)", inToks)
	}
	book, err := pricing.Retail(model)
	if err != nil {
		t.Fatal(err)
	}
	hold, err := ComputeDynamicHoldMicro(model, book, body, inToks, DefaultHoldConfig())
	if err != nil {
		t.Fatal(err)
	}
	// 1720 * 12 + 200 * 60 = 20_640 + 12_000 = 32_640 micro
	if hold != 32_640 {
		t.Fatalf("ComputeDynamicHoldMicro = %d, want 32640", hold)
	}
}

func TestEstimateRequestInputTokensResponsesToolOutput(t *testing.T) {
	strBody := map[string]any{
		"input": []any{
			map[string]any{
				"type":    "function_call_output",
				"call_id": "call_1",
				"output":  strings.Repeat("a", 70), // ceil(70*10/35) = 20 tokens
			},
		},
	}
	if got := EstimateRequestInputTokens(strBody, 0); got != 20 {
		t.Fatalf("string function_call_output tokens = %d, want 20", got)
	}

	arrBody := map[string]any{
		"input": []any{
			map[string]any{
				"type":    "function_call_output",
				"call_id": "call_1",
				"output": []any{
					map[string]any{"type": "input_text", "text": strings.Repeat("a", 70)}, // 20 tokens
					map[string]any{"type": "input_image", "image_url": "data:image/png;base64,YWJj"},
				},
			},
		},
	}
	if got := EstimateRequestInputTokens(arrBody, 0); got != 1020 {
		t.Fatalf("array function_call_output tokens = %d, want 1020 (20 text + 1000 image)", got)
	}
}
