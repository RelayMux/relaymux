package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pricing"
	"github.com/RelayMux/relaymux/internal/store"
)

const testCutoverRatePPM = "7200000"

type ledgerCLIFixture struct {
	driver  store.Driver
	dsn     string
	st      *store.Store
	userID  string
	keyID   string
	modelID string
	holdReq store.HoldRequest
	cnyBill int64
	rateAt  string
}

func TestLedgerCutoverCLIEndToEnd(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		dsn := filepath.Join(t.TempDir(), "prod.sqlite")
		st, err := store.Open(t.Context(), store.Config{Driver: store.DriverSQLite, DSN: dsn, SecretKey: rand.Text()})
		if err != nil {
			t.Fatal(err)
		}
		f := seedLedgerCutoverFixture(t, store.DriverSQLite, dsn, st)
		exerciseLedgerCutoverCLI(t, f)
	})

	if baseDSN := strings.TrimSpace(os.Getenv("RELAYMUX_TEST_POSTGRES_DSN")); baseDSN != "" {
		t.Run("postgres", func(t *testing.T) {
			dsn := isolatedPostgresSchemaDSN(t, baseDSN)
			st, err := store.Open(t.Context(), store.Config{Driver: store.DriverPostgres, DSN: dsn, SecretKey: rand.Text()})
			if err != nil {
				t.Fatal(err)
			}
			f := seedLedgerCutoverFixture(t, store.DriverPostgres, dsn, st)
			exerciseLedgerCutoverCLI(t, f)
		})
	}
}

func isolatedPostgresSchemaDSN(t *testing.T, baseDSN string) string {
	t.Helper()
	schema := "cutover_cli_" + strings.ToLower(rand.Text()[:12])
	admin, err := sql.Open("pgx", baseDSN)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.ExecContext(t.Context(), "CREATE SCHEMA "+schema); err != nil {
		_ = admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.ExecContext(context.Background(), "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
		_ = admin.Close()
	})
	u, err := url.Parse(baseDSN)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}

func seedLedgerCutoverFixture(t *testing.T, driver store.Driver, dsn string, st *store.Store) ledgerCLIFixture {
	t.Helper()
	ctx := t.Context()
	actor := domain.Actor{UserID: "seed-admin"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.CNY}); err != nil {
		t.Fatal(err)
	}
	user, err := st.CreateUser(ctx, domain.User{
		Email:        "cutover-cli@example.test",
		PasswordHash: "disabled",
		Role:         domain.RoleUser,
		BalanceMicro: 72_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	model, err := st.UpsertModel(ctx, domain.Model{
		ID:               "cli-cutover-model",
		DisplayName:      "CLI Cutover Model",
		Enabled:          true,
		AccessMode:       domain.AccessPublic,
		Modality:         domain.ModalityLLM,
		BillingMode:      domain.BillingPerToken,
		InputMicroPer1M:  4_800_000,
		OutputMicroPer1M: 24_000_000,
		MinHoldMicro:     1_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	key, err := st.CreateAPIKey(ctx, domain.APIKey{
		UserID:    user.ID,
		Name:      "cli-key",
		KeyPrefix: "sk-rm-cli",
		KeyHash:   rand.Text(),
	})
	if err != nil {
		t.Fatal(err)
	}
	preserved, err := pricing.PreserveCNYRetail(model, 7_200_000)
	if err != nil {
		t.Fatal(err)
	}
	quote, err := preserved.Original.RetailQuote(pricing.TokenUsage(10_000, 2_000, 0, 0, 0))
	if err != nil {
		t.Fatal(err)
	}
	hold := store.HoldRequest{
		RequestID:        "cli-inflight-req",
		UserID:           user.ID,
		APIKeyID:         key.ID,
		ModelID:          model.ID,
		HoldMicro:        quote.Total,
		RetailRevision:   model.RetailRevision,
		LedgerGeneration: 1,
	}
	if _, err := st.HoldBalance(ctx, hold); err != nil {
		t.Fatal(err)
	}
	// Close fixture handle so CLI commands open the existing database independently.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	return ledgerCLIFixture{
		driver:  driver,
		dsn:     dsn,
		userID:  user.ID,
		keyID:   key.ID,
		modelID: model.ID,
		holdReq: hold,
		cnyBill: quote.Total,
		rateAt:  time.Now().UTC().Add(-time.Minute).Format(time.RFC3339),
	}
}

func runCLIJSON(t *testing.T, args []string, dest any) {
	t.Helper()
	var out bytes.Buffer
	if err := runWithIO(t.Context(), args, &out, discardLogger(), nil); err != nil {
		t.Fatalf("cli %v failed: %v", args, err)
	}
	if dest != nil {
		if err := json.Unmarshal(out.Bytes(), dest); err != nil {
			t.Fatalf("decode cli %v output %q: %v", args, out.String(), err)
		}
	}
}

func expectCLIFail(t *testing.T, args []string) {
	t.Helper()
	var out bytes.Buffer
	if err := runWithIO(t.Context(), args, &out, discardLogger(), nil); err == nil {
		t.Fatalf("expected cli %v to fail, got output: %s", args, out.String())
	}
}

func exerciseLedgerCutoverCLI(t *testing.T, f ledgerCLIFixture) {
	t.Helper()
	ctx := t.Context()
	dbArgs := []string{"--db-driver", string(f.driver), "--db-dsn", f.dsn}
	batchID := "batch-cli-" + strings.ToLower(rand.Text()[:8])
	rateSource := "boc-spot-2026-12-26"
	operator := "op-alice"
	reviewer := "rev-bob"
	backupID := "sha256:0123456789abcdef"

	// 1. Initial read-only maintenance query.
	var status ledgerMaintenanceResponse
	runCLIJSON(t, append([]string{"ledger-maintenance"}, dbArgs...), &status)
	if status.Maintenance.Mode != "normal" || status.Maintenance.Generation != 1 || status.Currency.Currency != domain.CNY {
		t.Fatalf("unexpected initial status: %+v", status)
	}

	// 2. Rejections before draining/freezing.
	expectCLIFail(t, append([]string{"ledger-maintenance", "--batch-id", batchID}, dbArgs...))
	expectCLIFail(t, append([]string{"ledger-maintenance", "--operator", operator}, dbArgs...))
	expectCLIFail(t, append([]string{"ledger-maintenance", "--to", "verifying", "--batch-id", batchID, "--operator", operator}, dbArgs...))
	expectCLIFail(t, append([]string{"ledger-maintenance", "--to", "frozen", "--batch-id", batchID, "--operator", operator}, dbArgs...))
	expectCLIFail(t, append([]string{"ledger-maintenance", "--to", "draining", "--batch-id", batchID}, dbArgs...))
	expectCLIFail(t, append([]string{"ledger-maintenance", "--to", "draining", "--operator", operator}, dbArgs...))
	expectCLIFail(t, append([]string{"ledger-manifest", "--rate-ppm", testCutoverRatePPM, "--rate-source", rateSource}, dbArgs...))

	// 3. Transition normal -> draining.
	var drained ledgerMaintenanceTransitionResponse
	runCLIJSON(t, append([]string{"ledger-maintenance", "--to", "draining", "--batch-id", batchID, "--operator", operator}, dbArgs...), &drained)
	if drained.Previous.Mode != "normal" || drained.Current.Mode != "draining" || drained.Current.BatchID != batchID {
		t.Fatalf("unexpected draining transition: %+v", drained)
	}

	// 4. Freeze MUST be blocked by the active in-flight hold.
	expectCLIFail(t, append([]string{"ledger-maintenance", "--to", "frozen", "--batch-id", batchID, "--operator", operator}, dbArgs...))

	// Settle the in-flight request cleanly, then freeze.
	st, err := store.Open(ctx, store.Config{Driver: f.driver, DSN: f.dsn, SecretKey: rand.Text()})
	if err != nil {
		t.Fatal(err)
	}
	err = st.FinalizeUsage(ctx, domain.UsageRecord{
		RequestID:    f.holdReq.RequestID,
		UserID:       f.userID,
		APIKeyID:     f.keyID,
		ModelID:      f.modelID,
		Protocol:     domain.ProtocolOpenAIChat,
		InputTokens:  10_000,
		OutputTokens: 2_000,
		ChargeMicro:  f.cnyBill,
		StatusCode:   200,
	}, false)
	if err != nil {
		_ = st.Close()
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	var frozen ledgerMaintenanceTransitionResponse
	runCLIJSON(t, append([]string{"ledger-maintenance", "--to", "frozen", "--batch-id", batchID, "--operator", operator}, dbArgs...), &frozen)
	if frozen.Previous.Mode != "draining" || frozen.Current.Mode != "frozen" || frozen.Current.BatchID != batchID {
		t.Fatalf("unexpected frozen transition: %+v", frozen)
	}

	// 5. Export frozen manifest & verify digest.
	var manifest store.LedgerPreflight
	runCLIJSON(t, append([]string{"ledger-manifest", "--rate-ppm", testCutoverRatePPM, "--rate-source", rateSource}, dbArgs...), &manifest)
	if manifest.BaseCurrency != domain.CNY || manifest.Disposition != "inventory_only" || len(manifest.SourceDigest) != 64 {
		t.Fatalf("unexpected frozen manifest: %+v", manifest)
	}
	expectCLIFail(t, append([]string{"ledger-manifest", "--rate-ppm", "100", "--rate-source", rateSource}, dbArgs...))
	expectCLIFail(t, append([]string{"ledger-manifest", "--rate-ppm", testCutoverRatePPM}, dbArgs...))

	// 6. Strict approval validation rejections on ledger-cutover.
	badDigest := strings.Repeat("0", 64)
	if badDigest == manifest.SourceDigest {
		badDigest = strings.Repeat("1", 64)
	}
	expectCLIFail(t, append([]string{
		"ledger-cutover",
		"--batch-id", batchID, "--source-digest", manifest.SourceDigest,
		"--rate-ppm", testCutoverRatePPM, "--rate-source", rateSource, "--rate-at", f.rateAt,
		"--operator", operator, "--reviewer", operator, "--backup-id", backupID,
	}, dbArgs...))
	expectCLIFail(t, append([]string{
		"ledger-cutover",
		"--batch-id", batchID, "--source-digest", badDigest,
		"--rate-ppm", testCutoverRatePPM, "--rate-source", rateSource, "--rate-at", f.rateAt,
		"--operator", operator, "--reviewer", reviewer, "--backup-id", backupID,
	}, dbArgs...))
	expectCLIFail(t, append([]string{
		"ledger-cutover",
		"--batch-id", batchID, "--source-digest", "not-hex",
		"--rate-ppm", testCutoverRatePPM, "--rate-source", rateSource, "--rate-at", f.rateAt,
		"--operator", operator, "--reviewer", reviewer, "--backup-id", backupID,
	}, dbArgs...))
	expectCLIFail(t, append([]string{
		"ledger-cutover",
		"--batch-id", batchID, "--source-digest", manifest.SourceDigest,
		"--rate-ppm", testCutoverRatePPM, "--rate-source", rateSource,
		"--rate-at", time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		"--operator", operator, "--reviewer", reviewer, "--backup-id", backupID,
	}, dbArgs...))
	expectCLIFail(t, append([]string{
		"ledger-cutover",
		"--batch-id", batchID, "--source-digest", manifest.SourceDigest,
		"--rate-ppm", testCutoverRatePPM, "--rate-source", rateSource, "--rate-at", f.rateAt,
		"--operator", operator, "--reviewer", reviewer,
	}, dbArgs...))

	// 7. Fault injection proves atomic rollback and zero partial commits.
	cutoverArgs := append([]string{
		"ledger-cutover",
		"--batch-id", batchID, "--source-digest", manifest.SourceDigest,
		"--rate-ppm", testCutoverRatePPM, "--rate-source", rateSource, "--rate-at", f.rateAt,
		"--operator", operator, "--reviewer", reviewer, "--backup-id", backupID,
	}, dbArgs...)
	var sink bytes.Buffer
	err = runLedgerCutoverWithConverter(ctx, cutoverArgs[1:], &sink, func(domain.Model, int64) (string, int64, error) {
		return "", 0, errors.New("injected cutover failure")
	})
	if err == nil {
		t.Fatal("expected injected cutover failure")
	}
	var afterRollback store.LedgerPreflight
	runCLIJSON(t, append([]string{"ledger-manifest", "--rate-ppm", testCutoverRatePPM, "--rate-source", rateSource}, dbArgs...), &afterRollback)
	if afterRollback.SourceDigest != manifest.SourceDigest {
		t.Fatalf("digest changed after failed cutover: got %s want %s", afterRollback.SourceDigest, manifest.SourceDigest)
	}

	// 8. Real atomic cutover + identical replay idempotency + mismatched replay conflict.
	var firstReport store.CutoverReport
	runCLIJSON(t, cutoverArgs, &firstReport)
	if firstReport.Generation != 2 || firstReport.Approval.BatchID != batchID || firstReport.TargetDigest == "" {
		t.Fatalf("unexpected cutover report: %+v", firstReport)
	}
	var replayReport store.CutoverReport
	runCLIJSON(t, cutoverArgs, &replayReport)
	if replayReport.TargetDigest != firstReport.TargetDigest || replayReport.Generation != 2 {
		t.Fatalf("idempotent replay mismatch: %+v vs %+v", replayReport, firstReport)
	}
	conflictArgs := append([]string{
		"ledger-cutover",
		"--batch-id", batchID, "--source-digest", manifest.SourceDigest,
		"--rate-ppm", testCutoverRatePPM, "--rate-source", rateSource, "--rate-at", f.rateAt,
		"--operator", operator, "--reviewer", reviewer, "--backup-id", backupID + "-different",
	}, dbArgs...)
	expectCLIFail(t, conflictArgs)

	// 9. Reject bypassing ledger-verify with ledger-maintenance --to normal in verifying state.
	expectCLIFail(t, append([]string{"ledger-maintenance", "--to", "normal", "--batch-id", batchID, "--operator", operator}, dbArgs...))

	// 10. Read-only verify keeps mode=verifying and rejects --reviewer without --release.
	expectCLIFail(t, append([]string{"ledger-verify", "--batch-id", batchID, "--reviewer", reviewer}, dbArgs...))
	var verified ledgerVerifyResponse
	runCLIJSON(t, append([]string{"ledger-verify", "--batch-id", batchID}, dbArgs...), &verified)
	if verified.Mode != "verifying" || verified.Released || verified.Report.TargetDigest != firstReport.TargetDigest {
		t.Fatalf("unexpected read-only verify output: %+v", verified)
	}

	// 11. Release requires matching independent reviewer.
	expectCLIFail(t, append([]string{"ledger-verify", "--batch-id", batchID, "--release"}, dbArgs...))
	expectCLIFail(t, append([]string{"ledger-verify", "--batch-id", batchID, "--release", "--reviewer", operator}, dbArgs...))
	var released ledgerVerifyResponse
	runCLIJSON(t, append([]string{"ledger-verify", "--batch-id", batchID, "--release", "--reviewer", reviewer}, dbArgs...), &released)
	if released.Mode != "normal" || !released.Released || released.Report.VerifiedAt == 0 {
		t.Fatalf("unexpected release verify output: %+v", released)
	}

	// 12. Admin settings still refuse direct base_currency changes back to CNY.
	verifySt, err := store.Open(ctx, store.Config{Driver: f.driver, DSN: f.dsn, SecretKey: rand.Text()})
	if err != nil {
		t.Fatal(err)
	}
	commerce, err := verifySt.CommerceSettings(ctx)
	if err != nil {
		_ = verifySt.Close()
		t.Fatal(err)
	}
	if commerce.BaseCurrency != domain.USD {
		_ = verifySt.Close()
		t.Fatalf("expected USD after cutover, got %s", commerce.BaseCurrency)
	}
	cny := domain.CNY
	rev := commerce.Revision
	if _, err := verifySt.SaveCommerceSettings(ctx, domain.Actor{UserID: operator}, domain.CommerceSettings{
		Revision:     rev,
		BaseCurrency: domain.CNY,
	}); err == nil {
		_ = verifySt.Close()
		t.Fatal("SaveCommerceSettings allowed changing locked USD base_currency back to CNY")
	}
	if _, err := verifySt.SaveSettingsAtomic(ctx, domain.Actor{UserID: operator}, domain.SettingsAtomicPatch{
		Commerce: &domain.CommerceSettingsPatch{
			Revision:     &rev,
			BaseCurrency: &cny,
		},
	}); err == nil {
		_ = verifySt.Close()
		t.Fatal("SaveSettingsAtomic allowed changing locked USD base_currency back to CNY")
	}
	if err := verifySt.Close(); err != nil {
		t.Fatal(err)
	}

	// 13. Live server reports USD / generation=2 on public endpoints.
	t.Setenv("RELAYMUX_ENV", "development")
	t.Setenv("RELAYMUX_SECRET_KEY", "")
	srvCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	addr, errCh := startTestServer(t, srvCtx, []string{
		"serve", "--addr", "127.0.0.1:0", "--db-driver", string(f.driver), "--db-dsn", f.dsn,
	}, discardLogger())
	client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}
	defer client.CloseIdleConnections()

	dcResp, err := client.Get("http://" + addr + "/api/v1/public/display-currency")
	if err != nil {
		t.Fatal(err)
	}
	dcBody, _ := io.ReadAll(dcResp.Body)
	_ = dcResp.Body.Close()
	if dcResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/public/display-currency status=%d body=%s", dcResp.StatusCode, dcBody)
	}
	var dc struct {
		Currency   string `json:"currency"`
		Generation string `json:"generation"`
	}
	if err := json.Unmarshal(dcBody, &dc); err != nil {
		t.Fatalf("decode display-currency: %v (%s)", err, dcBody)
	}
	if dc.Currency != "USD" || dc.Generation != "2" {
		t.Fatalf("display-currency = %+v, want USD/2", dc)
	}

	modelsResp, err := client.Get("http://" + addr + "/api/v1/public/models")
	if err != nil {
		t.Fatal(err)
	}
	modelsBody, _ := io.ReadAll(modelsResp.Body)
	_ = modelsResp.Body.Close()
	if modelsResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/public/models status=%d body=%s", modelsResp.StatusCode, modelsBody)
	}
	var pubModels struct {
		BaseCurrency string `json:"base_currency"`
	}
	if err := json.Unmarshal(modelsBody, &pubModels); err != nil {
		t.Fatalf("decode public models: %v (%s)", err, modelsBody)
	}
	if pubModels.BaseCurrency != "USD" {
		t.Fatalf("public models base_currency = %q, want USD", pubModels.BaseCurrency)
	}

	cancel()
	waitForServerExit(t, errCh)
}

func TestLedgerCutoverCLIRejectsMissingAndInMemoryDSN(t *testing.T) {
	t.Setenv("RELAYMUX_DB_DSN", "")
	missing := filepath.Join(t.TempDir(), "does-not-exist.sqlite")
	for _, args := range [][]string{
		{"ledger-maintenance"},
		{"ledger-maintenance", "--db-dsn", ":memory:"},
		{"ledger-maintenance", "--db-dsn", "file:mem?mode=memory&cache=shared"},
		{"ledger-maintenance", "--db-dsn", missing},
		{"ledger-maintenance", "--db-driver", "mysql", "--db-dsn", missing},
		{"ledger-manifest", "--db-dsn", missing, "--rate-ppm", testCutoverRatePPM, "--rate-source", "test"},
		{"ledger-verify", "--db-dsn", ":memory:", "--batch-id", "b1"},
		{"ledger-maintenance", "--db-dsn", missing, "extra"},
	} {
		expectCLIFail(t, args)
	}
	// Verify the nonexistent SQLite file was never silently created.
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing sqlite path should not be created: %v", err)
	}
}
