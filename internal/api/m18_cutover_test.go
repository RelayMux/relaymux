package api

import (
	"database/sql"
	"errors"
	"github.com/RelayMux/relaymux/internal/ops"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestM18AtomicLedgerCutover(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		st, err := store.Open(t.Context(), store.Config{Driver: store.DriverSQLite, DSN: filepath.Join(t.TempDir(), "ledger.sqlite")})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		exerciseAtomicCutover(t, st)
	})
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) { _, st := openM18PostgresServer(t, dsn); exerciseAtomicCutover(t, st) })
	}
}

func exerciseAtomicCutover(t *testing.T, st *store.Store) {
	t.Helper()
	ctx := t.Context()
	a := domain.Actor{UserID: "operator"}
	now := time.Now().UTC()
	if _, err := st.SaveCommerceSettings(ctx, a, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}
	user, err := st.CreateUser(ctx, domain.User{Email: "customer@cutover.test", PasswordHash: "fixture", Role: domain.RoleUser, BalanceMicro: 720000001})
	if err != nil {
		t.Fatal(err)
	}
	debtor, err := st.CreateUser(ctx, domain.User{Email: "debtor@cutover.test", PasswordHash: "fixture", Role: domain.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.SQLDB().ExecContext(ctx, "INSERT INTO user_debts(user_id,debt_micro) SELECT id,14400001 FROM users WHERE email='debtor@cutover.test'"); err != nil {
		t.Fatal(err)
	}
	tiny := int64(1)
	if _, err := st.CreateAPIKey(ctx, domain.APIKey{UserID: debtor.ID, KeyPrefix: "tiny", KeyHash: "tiny", BudgetMicro: &tiny}); err != nil {
		t.Fatal(err)
	}
	budget := int64(72000000)
	key, err := st.CreateAPIKey(ctx, domain.APIKey{UserID: user.ID, KeyPrefix: "cutover", KeyHash: "fixture", BudgetMicro: &budget})
	if err != nil {
		t.Fatal(err)
	}
	model, err := st.UpsertModel(ctx, domain.Model{ID: "cutover-text", Enabled: true, BillingMode: domain.BillingPerToken, InputMicroPer1M: 4800000, OutputMicroPer1M: 24000000, MinHoldMicro: 1000})
	if err != nil {
		t.Fatal(err)
	}
	prices, err := pricing.LoadPriceContext(ctx, st, model)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := st.CreatePlan(ctx, a, domain.SubscriptionPlan{Name: "Plan", Enabled: true, PriceMicro: budget, DurationDays: 30, Quota5hMicro: &budget, Quota7dMicro: &budget, ModelScope: []string{"*"}})
	if err != nil {
		t.Fatal(err)
	}
	sub, err := st.AdminGrantSubscription(ctx, a, user.ID, plan.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	req := store.HoldRequest{RequestID: "stream", APIKeyID: key.ID, UserID: user.ID, ModelID: model.ID, HoldMicro: 54000000, RetailRevision: model.RetailRevision, LedgerGeneration: prices.LedgerGeneration}
	if _, err := st.HoldBalance(ctx, req); err != nil {
		t.Fatal(err)
	}
	provider, err := st.CreateProvider(ctx, domain.Provider{Name: "fixture", ProtocolType: domain.ProtocolOpenAIChat, BaseURL: "https://example.test", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: model.ID, ProviderID: provider.ID, UpstreamModel: "fixture", Enabled: true, CostSpecJSON: `{"v":1,"currency":"CNY","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":100}]}]}`})
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := st.AdmitAsyncTask(ctx, store.AdmitTaskRequest{Task: domain.AsyncTask{UserID: user.ID, APIKeyID: key.ID, ModelID: model.ID, ProviderID: provider.ID, RouteID: route.ID, Modality: domain.ModalityImage, Endpoint: "/v1/images/generations"}, Hold: store.HoldRequest{RequestID: "async", UserID: user.ID, APIKeyID: key.ID, ModelID: model.ID, ForceWallet: true, HoldMicro: 100}, MaxAsyncTasks: 10})
	if err != nil {
		t.Fatal(err)
	}
	order, err := st.CreatePaymentOrder(ctx, domain.PaymentOrder{UserID: user.ID, Kind: "topup", AmountMicro: budget, Currency: domain.CNY})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateRedeemBatch(ctx, a, domain.RedeemBatch{Kind: "wallet", AmountMicro: &budget, CodeCount: 1}, []store.RedeemCodeRecord{{CodeHash: "fixture", CodeHint: "1"}}); err != nil {
		t.Fatal(err)
	}
	const batch = "cutover-fixture"
	transition := func(mode string) error {
		state, err := st.LedgerMaintenance(ctx)
		if err != nil {
			return err
		}
		return st.SetLedgerMaintenance(ctx, a, state, mode, batch)
	}
	if err := transition("draining"); err != nil {
		t.Fatal(err)
	}
	if err := transition("frozen"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	if _, err := st.SettleHold(ctx, req.RequestID, 54000000, "stream finished"); err != nil {
		t.Fatal(err)
	}
	if err := transition("frozen"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("active task", err)
	}
	if ok, err := st.FinalizeAsyncTask(ctx, store.FinalizeTaskRequest{TaskID: task.ID, Status: domain.TaskFailed, ReleaseHold: true, Usage: domain.UsageRecord{RequestID: task.RequestID, UserID: user.ID, APIKeyID: key.ID, ModelID: model.ID, ProviderID: provider.ID, RouteID: route.ID, Protocol: domain.ProtocolOpenAIChat, StatusCode: 502, ErrorCode: "fixture"}}); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, `UPDATE holds SET pending_usage_json='{"record":{"request_id":"async"}}' WHERE request_id='async'`); err != nil {
		t.Fatal(err)
	}
	if err := transition("frozen"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("pending async usage", err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, "UPDATE holds SET pending_usage_json=NULL WHERE request_id='async'"); err != nil {
		t.Fatal(err)
	}
	if err := st.RecoverUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if err := transition("frozen"); err != nil {
		t.Fatal(err)
	}
	manifest, err := st.FrozenLedgerManifest(ctx, 7200000, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	approval := store.CutoverApproval{BatchID: batch, SourceDigest: manifest.SourceDigest, RatePPM: 7200000, RateSource: "fixture", RateAt: now, Operator: a.UserID, Reviewer: "reviewer", BackupID: "fixture-backup"}
	if _, err := st.ApplyLedgerCutover(ctx, approval, pricing.ConvertLedgerRetail); !errors.Is(err, domain.ErrConflict) {
		t.Fatal("unapproved tiny key", err)
	}
	approval.AllowTinyBudgets = true
	fail := func(domain.Model, int64) (string, int64, error) { return "", 0, errors.New("interrupted") }
	if _, err := st.ApplyLedgerCutover(ctx, approval, fail); err == nil {
		t.Fatal("partial commit")
	}
	rollback, err := st.FrozenLedgerManifest(ctx, 7200000, "fixture")
	if err != nil || rollback.SourceDigest != manifest.SourceDigest {
		t.Fatal("rollback changed the source", err)
	}
	driver := "sqlite"
	if st.Driver() == store.DriverPostgres {
		driver = "pgx"
	}
	legacy, err := sql.Open(driver, st.DSN())
	if err != nil {
		t.Fatal(err)
	}
	defer legacy.Close()
	if err := legacy.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	started := make(chan struct{})
	done := make(chan error, 1)
	convert := func(m domain.Model, rate int64) (string, int64, error) {
		go func() {
			close(started)
			_, err := legacy.ExecContext(ctx, "UPDATE users SET balance_micro=balance_micro+1")
			done <- err
		}()
		<-started
		return pricing.ConvertLedgerRetail(m, rate)
	}
	var backup string
	if st.Driver() == store.DriverSQLite {
		backup = filepath.Join(t.TempDir(), "snapshot.sqlite")
		_, digest, err := ops.NewBackupService(st, nil, nil).BackupSQLiteLocal(ctx, backup)
		if err != nil {
			t.Fatal(err)
		}
		approval.BackupID = digest
	}
	report, err := st.ApplyLedgerCutover(ctx, approval, convert)
	if err != nil {
		t.Fatal(err)
	}
	if err := <-done; err == nil {
		t.Fatal("concurrent legacy writer escaped the transaction")
	}
	if again, err := st.ApplyLedgerCutover(ctx, approval, pricing.ConvertLedgerRetail); err != nil || report.TargetDigest != again.TargetDigest {
		t.Fatal("replay", err)
	}
	changed := approval
	changed.RatePPM++
	if _, err := st.ApplyLedgerCutover(ctx, changed, pricing.ConvertLedgerRetail); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	if err := transition("normal"); err == nil {
		t.Fatal("unguarded release")
	}
	if _, err := st.SQLDB().ExecContext(ctx, "UPDATE users SET balance_micro=balance_micro+1"); err == nil {
		t.Fatal("legacy writer escaped verifying")
	}
	st.TouchAPIKeyLastUsed(ctx, key.ID)
	if _, err := st.GetActiveSubscription(ctx, user.ID, now); err != nil {
		t.Fatal(err)
	}
	if err := st.CheckLedgerRestore(ctx, batch, approval.BackupID); err != nil {
		t.Fatal(err)
	}
	if backup != "" {
		recovered, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: backup})
		if err != nil {
			t.Fatal(err)
		}
		defer recovered.Close()
		snapshot, err := recovered.FrozenLedgerManifest(ctx, approval.RatePPM, approval.RateSource)
		if err != nil || snapshot.SourceDigest != approval.SourceDigest {
			t.Fatal("restored manifest", err)
		}
		if state, err := recovered.LedgerMaintenance(ctx); err != nil || state.Generation != 1 || state.Mode != "frozen" {
			t.Fatal(state, err)
		}
	}
	if err := st.CheckLedgerRestore(ctx, batch, "unrelated-backup"); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	if _, err := st.VerifyLedgerCutover(ctx, batch); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReleaseVerifiedLedger(ctx, batch, "other"); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatal(err)
	}
	if _, err := st.ReleaseVerifiedLedger(ctx, batch, approval.Reviewer); err != nil {
		t.Fatal(err)
	}
	if err := st.CheckLedgerRestore(ctx, batch, approval.BackupID); err == nil {
		t.Fatal("restore allowed after release")
	}
	if _, err := st.HoldBalance(ctx, store.HoldRequest{RequestID: "old", APIKeyID: key.ID, UserID: user.ID, ModelID: model.ID, HoldMicro: 1, LedgerGeneration: 1, RetailRevision: model.RetailRevision}); !errors.Is(err, domain.ErrConflict) {
		t.Fatal(err)
	}
	epoch, receipts, err := st.UserConversionReceipts(ctx, user.ID)
	if err != nil || epoch.Currency != domain.USD || len(receipts) != 2 || receipts[1].USD != 100000001 || receipts[1].Remainder != -6200000 {
		t.Fatal(epoch, receipts, err)
	}
	debt, err := st.GetUserDebt(ctx, debtor.ID)
	if err != nil || debt != 2000000 {
		t.Fatal(debt, err)
	}
	_, debtReceipts, err := st.UserConversionReceipts(ctx, debtor.ID)
	if err != nil || debtReceipts[0].Remainder != 1000000 {
		t.Fatal(debtReceipts, err)
	}
	tinyKeys, err := st.ListAPIKeys(ctx, debtor.ID)
	if err != nil || len(tinyKeys) != 1 || tinyKeys[0].BudgetMicro == nil || *tinyKeys[0].BudgetMicro != 0 {
		t.Fatal(tinyKeys, err)
	}
	active, err := st.GetActiveSubscription(ctx, user.ID, now)
	if err != nil || active == nil || active.Subscription.ID != sub.ID || active.Plan.Revision != 2 || active.Window5h.UsedMicro != 7500000 || active.Window7d.RemainingMicro != 2500000 {
		t.Fatal(active, err)
	}
	keys, err := st.ListAPIKeys(ctx, user.ID)
	if err != nil || len(keys) != 1 || *keys[0].BudgetMicro != 10000000 || keys[0].SpentMicro != 7500000 {
		t.Fatal(keys, err)
	}
	usd, err := st.GetModel(ctx, model.ID)
	if err != nil || usd.MinHoldMicro != 139 {
		t.Fatal(usd, err)
	}
	price, err := pricing.LoadPriceContext(ctx, st, usd)
	if err != nil {
		t.Fatal(err)
	}
	updatedRoute, err := st.GetRoute(ctx, route.ID)
	if err != nil {
		t.Fatal(err)
	}
	cost, err := price.Purchase(updatedRoute)
	if err != nil || cost.Rate != 7200000 || cost.Currency != domain.CNY {
		t.Fatal(cost, err)
	}
	quote, err := price.Retail.RetailQuote(pricing.TokenUsage(10000, 2000, 0, 0, 0))
	if err != nil || quote.Total != 13334 {
		t.Fatal(quote, err)
	}
	if _, err := st.ApplyReceivedPaymentWebhook(ctx, domain.PaymentWebhookPayload{EventID: "received", OrderID: order.ID, Status: "paid", Currency: domain.CNY, AmountMicro: budget}, "fixture", now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RedeemCode(ctx, user.ID, "fixture", now); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdjustBalanceAs(ctx, a, user.ID, 123, "adjust", "fixture", "usd-adjustment"); err != nil {
		t.Fatal(err)
	}
	var id string
	if err := st.SQLDB().QueryRowContext(ctx, "SELECT id FROM ledger_entries WHERE idempotency_key='usd-adjustment'").Scan(&id); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		corrected, err := st.CorrectLedgerEntry(ctx, a, id, "reverse original test adjustment")
		if err != nil || corrected.Duplicate != (i == 1) {
			t.Fatal(corrected, err)
		}
	}
	if err := st.CheckLedgerRestore(ctx, batch, approval.BackupID); err == nil {
		t.Fatal("restore permitted after USD business event")
	}
	if wallet, err := st.GetUserByID(ctx, user.ID); err != nil || wallet.BalanceMicro != 120000001 {
		t.Fatal(wallet.BalanceMicro, err)
	}
}
