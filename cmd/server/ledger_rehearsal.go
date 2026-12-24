package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/payment"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

const rehearsalRate = 7200000
const rehearsalSource = "non-production fixed rate"

type rehearsalReport struct {
	Driver               store.Driver        `json:"driver"`
	Notice               string              `json:"notice"`
	Users                int                 `json:"users"`
	Started              time.Time           `json:"started_at"`
	Cutover              store.CutoverReport `json:"cutover"`
	BackupBytes          int64               `json:"backup_bytes"`
	JournalBytes         int64               `json:"journal_bytes"`
	LockMS               int64               `json:"lock_ms"`
	RestoreMS            int64               `json:"restore_ms"`
	FreezeMS             int64               `json:"freeze_ms"`
	Pending              int                 `json:"pending_events"`
	Processed            int                 `json:"processed_events"`
	Receipts             int                 `json:"receipts"`
	LedgerEntries        int                 `json:"migration_entries"`
	ReplayLines          int                 `json:"replay_lines"`
	ReplayDeltaNumerator int64               `json:"replay_delta_numerator"`
	RecoveryBalance      int64               `json:"recovery_cny_micro,string"`
	OldBalance           int64               `json:"restored_cny_micro,string"`
	NewBalance           int64               `json:"final_usd_micro,string"`
}

func runLedgerRehearsal(ctx context.Context, args []string, out io.Writer) (err error) {
	flags := flag.NewFlagSet("ledger-rehearsal", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	driver := flags.String("db-driver", "sqlite", "disposable fixture engine")
	count := flags.Int("users", 100, "synthetic accounts")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 || *count < 1 || *count > 10000 {
		return domain.ErrInvalidConfig
	}
	engine, err := store.ParseDriver(*driver)
	if err != nil {
		return err
	}
	if engine != store.DriverSQLite && engine != store.DriverPostgres {
		return domain.ErrInvalidConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	db := &rehearsalDB{driver: engine}
	defer func() { err = errors.Join(err, db.close()) }()
	if err := db.open(ctx); err != nil {
		return err
	}
	report, err := exerciseLedgerRehearsal(ctx, db, *count)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(report)
}

func exerciseLedgerRehearsal(ctx context.Context, db *rehearsalDB, count int) (rehearsalReport, error) {
	report := rehearsalReport{Driver: db.driver, Users: count, Started: time.Now().UTC()}
	batch := "rehearsal-" + rand.Text()
	report.Notice = fmt.Sprintf("Non-production %s. Scheduled wallet maintenance for up to 15 minutes. CNY 7.20 = USD 1. Balances round up, debts round down. Opening receipts are available under /api/v1/portal/conversion-receipts. Contact the test operator for reconciliation.", batch)
	st := db.st
	actor := domain.Actor{UserID: "fixture-operator"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		return report, err
	}
	var first domain.User
	for i := range count {
		user, err := st.CreateUser(ctx, domain.User{Email: fmt.Sprintf("fixture-%d@example.test", i), PasswordHash: "disabled", Role: domain.RoleUser, BalanceMicro: 72000000 + int64(i)})
		if err != nil {
			return report, err
		}
		if i == 0 {
			first = user
		}
	}
	model, err := st.UpsertModel(ctx, domain.Model{ID: "fixture-text", Enabled: true, Modality: domain.ModalityLLM, BillingMode: domain.BillingPerToken, InputMicroPer1M: 4800000, OutputMicroPer1M: 24000000, MinHoldMicro: 1000})
	if err != nil {
		return report, err
	}
	key, err := st.CreateAPIKey(ctx, domain.APIKey{UserID: first.ID, Name: "fixture", KeyPrefix: "fixture", KeyHash: rand.Text()})
	if err != nil {
		return report, err
	}
	order, err := st.CreatePaymentOrder(ctx, domain.PaymentOrder{Kind: "topup", UserID: first.ID, AmountMicro: 72000000, Currency: domain.CNY})
	if err != nil {
		return report, err
	}
	amount := int64(72000000)
	if _, err := st.CreateRedeemBatch(ctx, actor, domain.RedeemBatch{Kind: "wallet", CodeCount: 1, AmountMicro: &amount}, []store.RedeemCodeRecord{{CodeHash: "fixture-code", CodeHint: "fixture"}}); err != nil {
		return report, err
	}
	old, err := pricing.PreserveCNYRetail(model, rehearsalRate)
	if err != nil {
		return report, err
	}
	quantities := pricing.TokenUsage(10000, 2000, 0, 0, 0)
	cny, err := old.Original.RetailQuote(quantities)
	if err != nil {
		return report, err
	}
	usd, err := old.USD.RetailQuote(quantities)
	if err != nil {
		return report, err
	}
	report.ReplayLines = len(cny.Lines)
	report.ReplayDeltaNumerator = usd.Total*rehearsalRate - cny.Total*domain.FXScale
	if report.ReplayDeltaNumerator >= int64(report.ReplayLines)*rehearsalRate || report.ReplayDeltaNumerator <= -int64(report.ReplayLines)*rehearsalRate {
		return report, domain.ErrConflict
	}
	hold := store.HoldRequest{RequestID: "fixture-inference", UserID: first.ID, APIKeyID: key.ID, ModelID: model.ID, HoldMicro: cny.Total, RetailRevision: model.RetailRevision, LedgerGeneration: 1}
	if _, err := st.HoldBalance(ctx, hold); err != nil {
		return report, err
	}
	inboxStore, err := store.OpenPaymentInbox(ctx, filepath.Join(db.dir, "inbox.sqlite"))
	if err != nil {
		return report, err
	}
	defer inboxStore.Close()
	secret := rand.Text()
	inbox, err := payment.NewInbox(inboxStore, secret, rand.Text()+rand.Text())
	if err != nil {
		return report, err
	}
	transition := func(mode string) error {
		state, err := st.LedgerMaintenance(ctx)
		if err != nil {
			return err
		}
		return st.SetLedgerMaintenance(ctx, actor, state, mode, batch)
	}
	freeze := time.Now()
	if err := transition("draining"); err != nil {
		return report, err
	}
	if err := transition("frozen"); !errors.Is(err, domain.ErrConflict) {
		return report, fmt.Errorf("freeze allowed active request")
	}
	usage := domain.UsageRecord{RequestID: hold.RequestID, UserID: first.ID, APIKeyID: key.ID, ModelID: model.ID, Protocol: domain.ProtocolOpenAIChat, InputTokens: 10000, OutputTokens: 2000, ChargeMicro: cny.Total, StatusCode: 200}
	if err := st.FinalizeUsage(ctx, usage, false); err != nil {
		return report, err
	}
	if err := transition("frozen"); err != nil {
		return report, err
	}
	event := domain.PaymentWebhookPayload{EventID: "fixture-payment", OrderID: order.ID, Status: "paid", Currency: domain.CNY, AmountMicro: order.AmountMicro}
	raw, err := json.Marshal(event)
	if err != nil {
		return report, err
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	for i := range 2 {
		result, err := inbox.Receive(ctx, event.EventID, ts, payment.SignPayload(secret, ts, raw), raw)
		if err != nil || result.Duplicate != (i == 1) {
			return report, fmt.Errorf("receipt mismatch: %w", err)
		}
	}
	receipts, err := inboxStore.PendingReceipts(ctx, 100)
	if err != nil || len(receipts) != 1 {
		return report, domain.ErrConflict
	}
	report.Pending = len(receipts)
	if n, err := inbox.Drain(ctx, st); n != 0 || !errors.Is(err, domain.ErrLedgerMaintenance) {
		return report, domain.ErrConflict
	}
	if err := executeRehearsalCutover(ctx, db, &report, batch, first.ID, event); err != nil {
		return report, err
	}
	report.FreezeMS = time.Since(freeze).Milliseconds()
	report.Processed, err = inbox.Drain(ctx, st)
	if err != nil || report.Processed != 1 {
		return report, domain.ErrConflict
	}
	if err := st.CheckLedgerRestore(ctx, batch, report.Cutover.Approval.BackupID); err == nil {
		return report, domain.ErrConflict
	}
	if _, err := st.RedeemCode(ctx, first.ID, "fixture-code", time.Now()); err != nil {
		return report, err
	}
	if _, err := st.RedeemCode(ctx, first.ID, "fixture-code", time.Now()); !errors.Is(err, domain.ErrInvalidRedeemCode) {
		return report, domain.ErrConflict
	}
	user, err := st.GetUserByID(ctx, first.ID)
	if err != nil {
		return report, err
	}
	report.NewBalance = user.BalanceMicro
	if report.NewBalance != 29986667 || report.OldBalance != 71904000 {
		return report, domain.ErrConflict
	}
	totals, err := st.PaymentCurrencyTotals(ctx, report.Started.Add(-time.Minute))
	if err != nil || totals.Receipts[domain.CNY] != "72000000" || totals.WalletCredit[domain.USD] != "10000000" {
		return report, domain.ErrConflict
	}
	return report, nil
}

func executeRehearsalCutover(ctx context.Context, db *rehearsalDB, report *rehearsalReport, batch, user string, event domain.PaymentWebhookPayload) error {
	st := db.st
	manifest, err := st.FrozenLedgerManifest(ctx, rehearsalRate, rehearsalSource)
	if err != nil {
		return err
	}
	size, backup, err := db.backup(ctx)
	if err != nil {
		return err
	}
	report.BackupBytes = size
	approved := store.CutoverApproval{BatchID: batch, RatePPM: rehearsalRate, RateSource: rehearsalSource, RateAt: report.Started, SourceDigest: manifest.SourceDigest, BackupID: backup, Operator: "fixture-operator", Reviewer: "fixture-reviewer"}
	before, err := db.journalSize(ctx)
	if err != nil {
		return err
	}
	start := time.Now()
	if _, err := st.ApplyLedgerCutover(ctx, approved, func(domain.Model, int64) (string, int64, error) { return "", 0, errors.New("rehearsal interruption") }); err == nil {
		return domain.ErrConflict
	}
	unchanged, err := st.FrozenLedgerManifest(ctx, rehearsalRate, rehearsalSource)
	if err != nil || unchanged.SourceDigest != manifest.SourceDigest {
		return domain.ErrConflict
	}
	start = time.Now()
	if _, err := st.ApplyLedgerCutover(ctx, approved, pricing.ConvertLedgerRetail); err != nil {
		return err
	}
	report.LockMS = time.Since(start).Milliseconds()
	after, err := db.journalSize(ctx)
	if err != nil {
		return err
	}
	report.JournalBytes = after - before
	if report.JournalBytes <= 0 {
		return fmt.Errorf("missing transaction journal measurement")
	}
	if err := st.CheckLedgerRestore(ctx, batch, backup); err != nil {
		return err
	}
	start = time.Now()
	recovered, err := db.restore(ctx)
	if err != nil {
		return err
	}
	defer recovered.Close()
	source, err := recovered.FrozenLedgerManifest(ctx, rehearsalRate, rehearsalSource)
	if err != nil || source.SourceDigest != manifest.SourceDigest {
		return fmt.Errorf("restored manifest differs: %w", err)
	}
	old, err := recovered.GetUserByID(ctx, user)
	if err != nil {
		return err
	}
	report.OldBalance = old.BalanceMicro
	report.RestoreMS = time.Since(start).Milliseconds()
	state, err := recovered.LedgerMaintenance(ctx)
	if err != nil {
		return err
	}
	if err := recovered.SetLedgerMaintenance(ctx, domain.Actor{UserID: "fixture-reviewer"}, state, "normal", batch); err != nil {
		return err
	}
	for i := range 2 {
		result, err := recovered.ApplyReceivedPaymentWebhook(ctx, event, "fixture-recovery", report.Started)
		if err != nil || result.Duplicate != (i == 1) {
			return domain.ErrConflict
		}
	}
	wallet, err := recovered.GetUserByID(ctx, user)
	if err != nil {
		return err
	}
	report.RecoveryBalance = wallet.BalanceMicro
	if report.RecoveryBalance != report.OldBalance+event.AmountMicro {
		return domain.ErrConflict
	}
	if time.Since(report.Started) > 15*time.Minute {
		return fmt.Errorf("maintenance budget exceeded")
	}
	if _, err := st.VerifyLedgerCutover(ctx, batch); err != nil {
		return err
	}
	if err := st.SQLDB().QueryRowContext(ctx, "SELECT COUNT(*) FROM ledger_conversion_receipts").Scan(&report.Receipts); err != nil {
		return err
	}
	if err := st.SQLDB().QueryRowContext(ctx, "SELECT COUNT(*) FROM ledger_entries WHERE event_type LIKE 'migration_%'").Scan(&report.LedgerEntries); err != nil {
		return err
	}
	if report.Receipts != 2*report.Users || report.LedgerEntries != 2*report.Users {
		return domain.ErrConflict
	}
	report.Cutover, err = st.ReleaseVerifiedLedger(ctx, batch, approved.Reviewer)
	return err
}
