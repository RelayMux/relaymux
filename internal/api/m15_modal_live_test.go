//go:build modal_live

package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/store"
)

type batchECaseReport struct {
	Name            string         `json:"name"`
	InputType       string         `json:"input_type"`
	FileBytes       int64          `json:"file_bytes"`
	TaskID          string         `json:"task_id"`
	Status          string         `json:"status"`
	SubmitWallMs    int64          `json:"submit_wall_ms"`
	TotalWallMs     int64          `json:"total_wall_ms"`
	DurationMs      int64          `json:"duration_ms"`
	Partial         bool           `json:"partial"`
	FormatStatus    map[string]any `json:"format_status"`
	FormatErrors    map[string]any `json:"format_errors,omitempty"`
	OutputKinds     []string       `json:"output_kinds"`
	OutputSizes     map[string]int `json:"output_sizes"`
	ChargedMicro    int64          `json:"charged_micro"`
	CORSChecked     bool           `json:"cors_checked"`
	AnalysisSummary map[string]any `json:"analysis_summary,omitempty"`
}

// TestM15SheetSage2ModalLiveBatchE executes the budget-capped ($3.00) live Modal Batch E verification
// through the real RelayMux HTTP gateway, ModalDriver, Poller, S3 custody, CORS, and Ledger.
func TestM15SheetSage2ModalLiveBatchE(t *testing.T) {
	if os.Getenv("RELAYMUX_M15_LIVE") != "1" {
		t.Skip("set RELAYMUX_M15_LIVE=1 to run paid M15 Batch E live test")
	}
	credPath := strings.TrimSpace(os.Getenv("RELAYMUX_MODAL_CRED_FILE"))
	modalBin := strings.TrimSpace(os.Getenv("RELAYMUX_COMPUTE_MODAL_BIN"))
	pythonBin := strings.TrimSpace(os.Getenv("RELAYMUX_COMPUTE_PYTHON_BIN"))
	audioDir := strings.TrimSpace(os.Getenv("RELAYMUX_M15_AUDIO_DIR"))
	outDir := strings.TrimSpace(os.Getenv("RELAYMUX_M15_OUT_DIR"))
	appName := strings.TrimSpace(os.Getenv("RELAYMUX_M15_APP_NAME"))
	if appName == "" {
		appName = "rm-sheetsage2"
	}
	if credPath == "" || modalBin == "" || pythonBin == "" || audioDir == "" || outDir == "" {
		t.Fatal("missing required RELAYMUX_M15_* / RELAYMUX_COMPUTE_* environment variables")
	}
	_ = os.MkdirAll(outDir, 0o755)

	rawCreds, err := os.ReadFile(credPath)
	if err != nil {
		t.Fatalf("read cred file: %v", err)
	}
	idMatch := regexp.MustCompile(`--token-id\s+(\S+)`).FindSubmatch(rawCreds)
	secMatch := regexp.MustCompile(`--token-secret\s+(\S+)`).FindSubmatch(rawCreds)
	if len(idMatch) < 2 || len(secMatch) < 2 {
		t.Fatal("failed to parse modal token id/secret from cred file")
	}
	tokenID := string(idMatch[1])
	tokenSecret := string(secMatch[1])

	const (
		budgetCapUSD      = 3.00
		localStopGuardUSD = 2.50
		worstRatePerSec   = 0.00064 // 2x conservative L4(0.000206)+CPU(4*0.0000131)+RAM(16*0.00000222)+web
	)
	runStarted := time.Now()
	checkBudget := func(stage string) {
		t.Helper()
		est := time.Since(runStarted).Seconds() * worstRatePerSec
		if est >= localStopGuardUSD {
			t.Fatalf("BUDGET GUARD TRIGGERED at %s: local conservative estimate $%.4f >= $%.2f (cap $%.2f)",
				stage, est, localStopGuardUSD, budgetCapUSD)
		}
	}

	ctx := context.Background()
	logf := func(format string, args ...any) {
		t.Logf("[%s] "+format, append([]any{time.Now().Format("15:04:05")}, args...)...)
	}

	// Local in-memory S3 mock (supports up to 256 MiB objects and records transient vs asset keys).
	var (
		s3Mu    sync.Mutex
		s3Objs  = map[string][]byte{}
		s3Types = map[string]string{}
	)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/m15-live/")
		s3Mu.Lock()
		defer s3Mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, err := io.ReadAll(r.Body)
			if err != nil {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			s3Objs[key] = b
			s3Types[key] = r.Header.Get("Content-Type")
			w.WriteHeader(http.StatusOK)
		case http.MethodGet, http.MethodHead:
			b, ok := s3Objs[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			ct := s3Types[key]
			if ct == "" {
				ct = "application/octet-stream"
			}
			w.Header().Set("Content-Type", ct)
			w.Header().Set("Accept-Ranges", "bytes")
			if r.Method == http.MethodGet {
				_, _ = w.Write(b)
			}
		case http.MethodDelete:
			delete(s3Objs, key)
			delete(s3Types, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3Srv.Close()

	st, err := store.Open(ctx, store.Config{
		Driver:    store.DriverSQLite,
		DSN:       filepath.Join(t.TempDir(), "m15-live.db"),
		SecretKey: "m15-live-acceptance-secret-key-32b!!",
	})
	if err != nil {
		t.Fatal(err)
	}
	// Register store close via t.Cleanup BEFORE DrainAndStop cleanup (LIFO ensures DrainAndStop runs first).
	t.Cleanup(func() { _ = st.Close() })

	runnerPath, _ := filepath.Abs(filepath.Join("..", "..", "scripts", "compute", "relaymux-modal-runner.py"))
	modalDrv := compute.NewModalDriver(compute.ModalDriverConfig{
		PythonBin:      pythonBin,
		RunnerPath:     runnerPath,
		ModalBin:       modalBin,
		CommandTimeout: 20 * time.Minute,
	})
	srv, err := NewServer(st, nil, "m15-live", nil,
		WithEgressOptions(egress.Options{
			SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}},
		}),
		WithComputeOptions(
			compute.WithEnabled(true),
			compute.WithDrivers(modalDrv),
			compute.WithDrainTiming(2*time.Minute, 2*time.Second),
		),
		WithCORSAllowedOrigins([]string{"https://studio.relaymux.test"}),
	)
	if err != nil {
		t.Fatal(err)
	}

	admin, err := srv.AuthService().CreateUser(ctx, "m15-admin@example.test", rand.Text()+"A1!", domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: admin.ID, IP: "127.0.0.1"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{
		BaseCurrency:   domain.USD,
		MarginFloorBPS: 2000,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
		Enabled: true, Endpoint: s3Srv.URL, Bucket: "m15-live", Region: "auto",
		AccessKeyID: "ak-m15", SecretAccessKey: "sk-m15", ForcePathStyle: true,
		SignedURLTTLSec: 900, RetentionDays: 7, MaxStageBytes: 256 << 20,
	}, false); err != nil {
		t.Fatal(err)
	}

	// 1. Create Modal connection (direct egress verified earlier) & deploy art-modal-sheetsage2-v1.
	credJSON, _ := json.Marshal(map[string]string{
		"token_id":     tokenID,
		"token_secret": tokenSecret,
	})
	conn, err := st.CreateComputeConnection(ctx, actor, domain.ComputeConnection{
		Name:           "modal-m15-live",
		Driver:         domain.ComputeDriverModal,
		CredentialJSON: string(credJSON),
		EgressMode:     domain.EgressDirect,
		Enabled:        true,
	})
	if err != nil {
		t.Fatal(err)
	}
	verJob, err := srv.compute.VerifyConnection(ctx, actor, conn.ID, "m15-live-verify-"+rand.Text())
	if err != nil {
		t.Fatalf("VerifyConnection: %v", err)
	}
	logf("Connection verified: job=%s status=%s", verJob.ID, verJob.Status)

	dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
		Slug:         "sheetsage2",
		ConnectionID: conn.ID,
		ArtifactID:   "art-modal-sheetsage2-v1",
		Driver:       domain.ComputeDriverModal,
		AppName:      appName,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Two-tier cleanup guarantee: always stop per-second compute on exit or failure; preserve shared Volume!
	deployed := false
	t.Cleanup(func() {
		if !deployed {
			return
		}
		logf("Cleanup: draining & stopping %s (preserving relaymux-shared-models volume)...", appName)
		cleanCtx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		job, stopDep, stopErr := srv.compute.DrainAndStop(cleanCtx, actor, dep.ID, "m15-live-cleanup-"+rand.Text())
		logf("DrainAndStop result: err=%v job_status=%s lifecycle=%s", stopErr, job.Status, stopDep.LifecycleState)
	})

	deployStart := time.Now()
	logf("Deploying art-modal-sheetsage2-v1 as %s (CPU weight check + Modal deploy)...", appName)
	job, dep, err := srv.compute.Deploy(ctx, actor, dep.ID, "m15-live-deploy-"+rand.Text())
	if err != nil {
		t.Fatalf("Deploy failed (job=%s): %v\nlogs:\n%s", job.Status, err, job.SanitizedLog)
	}
	deployed = true
	deployDur := time.Since(deployStart)
	logf("Deploy succeeded in %s (state=%s)", deployDur.Round(time.Millisecond), dep.LifecycleState)
	checkBudget("post-deploy")

	// 2. CPU-only HealthCheck (must NOT wake GPU; retry briefly for freshly deployed web_app cold boot).
	healthStart := time.Now()
	var healthErr error
	for attempt := 1; attempt <= 6; attempt++ {
		dep, healthErr = srv.compute.HealthCheck(ctx, actor, dep.ID)
		if healthErr == nil {
			break
		}
		logf("CPU HealthCheck attempt %d/6 failed: %v", attempt, healthErr)
		time.Sleep(5 * time.Second)
	}
	if healthErr != nil {
		t.Fatalf("HealthCheck failed after retries: %v", healthErr)
	}
	logf("CPU HealthCheck succeeded in %s (health=%s)", time.Since(healthStart).Round(time.Millisecond), dep.HealthStatus)

	// 3. Explicit Publish as public + audio_ms (10,000 micro/sec retail vs 2,000 micro/sec cost -> 80% margin).
	pub, err := srv.compute.Publish(ctx, actor, dep.ID, compute.PublishRequest{
		ModelID:             "sheetsage2",
		DisplayName:         "SheetSage2 Music Transcription",
		AccessMode:          domain.AccessPublic,
		BillingMode:         domain.BillingItems,
		RetailSpecJSON:      `{"v":1,"items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":10000}]}]}`,
		CostSpecJSON:        `{"v":1,"currency":"USD","items":[{"meter":"audio_ms","basis":1000,"tiers":[{"price_micro":2000}]}]}`,
		VisibleInStorefront: true,
	})
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	logf("Published model=%s access=%s caps_len=%d", pub.Model.ID, pub.Model.AccessMode, len(pub.Model.CapabilitiesJSON))

	// Create customer account + API key with $50.00 test wallet balance (50,000,000 micro).
	customer, err := srv.AuthService().CreateUser(ctx, "m15-customer@example.test", rand.Text()+"U1!", domain.RoleUser, 50_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, apiKey, err := srv.AuthService().CreateAPIKey(ctx, customer.ID, "m15-live-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Verify GET /v1/models discovery & CORS preflight.
	{
		pre := httptest.NewRequest(http.MethodOptions, "/v1/audio/music/transcriptions", nil)
		pre.Header.Set("Origin", "https://studio.relaymux.test")
		preW := httptest.NewRecorder()
		srv.ServeHTTP(preW, pre)
		if preW.Code != http.StatusNoContent || preW.Header().Get("Access-Control-Allow-Origin") != "https://studio.relaymux.test" {
			t.Fatalf("CORS preflight failed: %d", preW.Code)
		}
		mReq := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
		mReq.Header.Set("Authorization", "Bearer "+apiKey)
		mW := httptest.NewRecorder()
		srv.ServeHTTP(mW, mReq)
		if mW.Code != http.StatusOK || !strings.Contains(mW.Body.String(), `"music_transcription"`) {
			t.Fatalf("GET /v1/models missing music_transcription: %d %s", mW.Code, mW.Body.String())
		}
	}

	// Start background Poller for live execution.
	pollerCtx, stopPoller := context.WithCancel(ctx)
	var pollerWG sync.WaitGroup
	pollerWG.Add(1)
	go func() {
		defer pollerWG.Done()
		srv.multimodal.Run(pollerCtx)
	}()
	defer func() {
		stopPoller()
		pollerWG.Wait()
	}()

	waitTask := func(taskID string, timeout time.Duration) (map[string]any, string) {
		t.Helper()
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			checkBudget("poll-" + taskID)
			req := httptest.NewRequest(http.MethodGet, "/v1/audio/music/transcriptions/"+taskID, nil)
			req.Header.Set("Authorization", "Bearer "+apiKey)
			req.Header.Set("Origin", "https://studio.relaymux.test")
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, req)
			if w.Code != http.StatusOK {
				t.Fatalf("GET transcription %s = %d %s", taskID, w.Code, w.Body.String())
			}
			raw := w.Body.String()
			for _, leak := range []string{tokenID, tokenSecret, "modal.run", "wk-", "ws-", "input_storage_key"} {
				if strings.Contains(raw, leak) {
					t.Fatalf("WHITE-LABEL LEAK %q in GET %s: %s", leak, taskID, raw)
				}
			}
			var body map[string]any
			_ = json.Unmarshal([]byte(raw), &body)
			stStr, _ := body["status"].(string)
			if stStr == "completed" || stStr == "failed" || stStr == "cancelled" {
				return body, raw
			}
			time.Sleep(2 * time.Second)
		}
		t.Fatalf("task %s timed out after %s", taskID, timeout)
		return nil, ""
	}

	runUploadCase := func(name, filename string, outputFormats []string, timeout time.Duration) (batchECaseReport, map[string]any, map[string][]byte) {
		t.Helper()
		checkBudget("start-" + name)
		filePath := filepath.Join(audioDir, filename)
		rawBytes, err := os.ReadFile(filePath)
		if err != nil {
			t.Fatalf("read %s: %v", filePath, err)
		}
		balBefore, _ := st.GetUserByID(ctx, customer.ID)

		pr, pw := io.Pipe()
		mw := multipart.NewWriter(pw)
		formCT := mw.FormDataContentType()
		go func() {
			_ = mw.WriteField("model", "sheetsage2")
			if len(outputFormats) > 0 {
				b, _ := json.Marshal(outputFormats)
				_ = mw.WriteField("output_formats", string(b))
			}
			fw, wErr := mw.CreateFormFile("file", filename)
			if wErr == nil {
				_, _ = io.Copy(fw, bytes.NewReader(rawBytes))
			}
			_ = mw.Close()
			_ = pw.Close()
		}()

		t0 := time.Now()
		req := httptest.NewRequest(http.MethodPost, "/v1/audio/music/transcriptions", pr)
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", formCT)
		req.Header.Set("Origin", "https://studio.relaymux.test")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		_ = pr.Close()
		submitMs := time.Since(t0).Milliseconds()
		if w.Code != http.StatusAccepted {
			t.Fatalf("case %s POST = %d %s", name, w.Code, w.Body.String())
		}
		var created map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &created)
		taskID := created["id"].(string)
		logf("[%s] submitted task=%s (%d bytes) in %dms", name, taskID, len(rawBytes), submitMs)

		doneBody, _ := waitTask(taskID, timeout)
		totalMs := time.Since(t0).Milliseconds()
		balAfter, _ := st.GetUserByID(ctx, customer.ID)

		rep, artifacts := inspectCompletedCase(t, srv, name, "upload", int64(len(rawBytes)), taskID, submitMs, totalMs, balBefore.BalanceMicro-balAfter.BalanceMicro, doneBody)
		logf("[%s] status=%s total=%dms dur_ms=%d partial=%v outputs=%v charged=%d held=%d",
			name, rep.Status, totalMs, rep.DurationMs, rep.Partial, rep.OutputKinds, rep.ChargedMicro, balAfter.HeldMicro)
		return rep, doneBody, artifacts
	}

	runAssetCase := func(name, filename, contentType string, outputFormats []string, timeout time.Duration) (batchECaseReport, map[string]any, map[string][]byte) {
		t.Helper()
		checkBudget("start-" + name)
		rawBytes, err := os.ReadFile(filepath.Join(audioDir, filename))
		if err != nil {
			t.Fatal(err)
		}
		stagedAsset, err := srv.media.StageBytes(ctx, media.StageBytesRequest{
			UserID: customer.ID, Data: rawBytes, ContentType: contentType,
		})
		if err != nil {
			t.Fatal(err)
		}
		balBefore, _ := st.GetUserByID(ctx, customer.ID)
		reqPayload := map[string]any{
			"model":          "sheetsage2",
			"audio_asset_id": stagedAsset.Asset.ID,
		}
		if len(outputFormats) > 0 {
			reqPayload["output_formats"] = outputFormats
		}
		jb, _ := json.Marshal(reqPayload)

		t0 := time.Now()
		req := httptest.NewRequest(http.MethodPost, "/v1/audio/music/transcriptions", bytes.NewReader(jb))
		req.Header.Set("Authorization", "Bearer "+apiKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "https://studio.relaymux.test")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		submitMs := time.Since(t0).Milliseconds()
		if w.Code != http.StatusAccepted {
			t.Fatalf("case %s POST asset = %d %s", name, w.Code, w.Body.String())
		}
		var created map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &created)
		taskID := created["id"].(string)
		logf("[%s] submitted asset=%s task=%s in %dms", name, stagedAsset.Asset.ID, taskID, submitMs)

		doneBody, _ := waitTask(taskID, timeout)
		totalMs := time.Since(t0).Milliseconds()
		balAfter, _ := st.GetUserByID(ctx, customer.ID)

		// Verify customer's referenced audio_asset_id was NEVER deleted from S3!
		s3Mu.Lock()
		_, assetKept := s3Objs[stagedAsset.Asset.StorageKey]
		s3Mu.Unlock()
		if !assetKept {
			t.Fatalf("case %s: customer audio_asset_id %s was deleted from S3!", name, stagedAsset.Asset.ID)
		}

		rep, artifacts := inspectCompletedCase(t, srv, name, "asset", int64(len(rawBytes)), taskID, submitMs, totalMs, balBefore.BalanceMicro-balAfter.BalanceMicro, doneBody)
		logf("[%s] status=%s total=%dms dur_ms=%d partial=%v outputs=%v charged=%d held=%d asset_preserved=true",
			name, rep.Status, totalMs, rep.DurationMs, rep.Partial, rep.OutputKinds, rep.ChargedMicro, balAfter.HeldMicro)
		return rep, doneBody, artifacts
	}

	var reports []batchECaseReport

	// Case 1: WAV (leading silence 2.0s + pickup + 4/4->3/4 meter change) — triggers first GPU cold start + GPU Snapshot creation.
	rep1, body1, arts1 := runUploadCase("case1_wav_cold_snapshot_build", "case1_silence_pickup_meter.wav", nil, 5*time.Minute)
	reports = append(reports, rep1)
	if rep1.Status != "completed" || rep1.Partial {
		t.Fatalf("case1 expected full completed, got %+v", rep1)
	}
	writeSanitizedJSON(t, filepath.Join(outDir, "sample_full_success.json"), body1)
	if rawA, ok := arts1["analysis"]; ok {
		_ = os.WriteFile(filepath.Join(outDir, "case1_analysis.json"), rawA, 0o644)
	}
	if rawABC, ok := arts1["abc"]; ok {
		_ = os.WriteFile(filepath.Join(outDir, "case1_score.abc"), rawABC, 0o644)
	}

	// Wait 25s (> scaledown_window=15s) so container scales to zero, then test GPU Snapshot cold restore!
	logf("Waiting 28s for L4 container scaledown (scaledown_window=15s) to verify GPU Snapshot restore...")
	time.Sleep(28 * time.Second)

	// Case 2: FLAC pure instrumental — exercises GPU Snapshot cold restore!
	rep2, _, _ := runUploadCase("case2_flac_snapshot_restore", "case2_instrumental.flac", nil, 4*time.Minute)
	reports = append(reports, rep2)
	if rep2.Status != "completed" {
		t.Fatalf("case2 expected completed, got %+v", rep2)
	}

	// Case 3: MP3 dual-voice via audio_asset_id — exercises warm container + asset input!
	rep3, _, _ := runAssetCase("case3_mp3_asset_warm", "case3_dual_voice.mp3", "audio/mpeg", nil, 3*time.Minute)
	reports = append(reports, rep3)
	if rep3.Status != "completed" {
		t.Fatalf("case3 expected completed, got %+v", rep3)
	}

	// Case 4: 300s (5-minute) > 32 MiB (52.9 MiB) WAV — exercises streaming >32 MiB upload + 300s long track!
	rep4, _, _ := runUploadCase("case4_wav_300s_53mib", "case4_long_300s_53mib.wav", nil, 6*time.Minute)
	reports = append(reports, rep4)
	if rep4.Status != "completed" || rep4.DurationMs < 299000 || rep4.DurationMs > 301000 {
		t.Fatalf("case4 expected 300s completed, got %+v", rep4)
	}

	// Case 5: Near-silence 4.0s WAV — exercises real partial=true (ABC fails while analysis/midi/events survive) & single audio_ms charge!
	rep5, body5, _ := runUploadCase("case5_silence_partial", "case5_silence_partial.wav", nil, 3*time.Minute)
	reports = append(reports, rep5)
	writeSanitizedJSON(t, filepath.Join(outDir, "sample_partial_or_silence.json"), body5)

	// Verify zero lingering transient uploads in S3 & zero held/debt in Ledger!
	s3Mu.Lock()
	var lingeringTransient []string
	for k := range s3Objs {
		if strings.Contains(k, "tmp/transcriptions/") {
			lingeringTransient = append(lingeringTransient, k)
		}
	}
	s3Mu.Unlock()
	if len(lingeringTransient) > 0 {
		t.Errorf("lingering transient S3 inputs: %v", lingeringTransient)
	}

	finalUser, _ := st.GetUserByID(ctx, customer.ID)
	finalBal, _ := srv.ledger.BalanceSummary(ctx, customer.ID)
	logf("Final wallet: balance=%d held=%d debt=%d", finalUser.BalanceMicro, finalBal.HeldMicro, finalBal.DebtMicro)
	if finalBal.HeldMicro != 0 || finalBal.DebtMicro != 0 {
		t.Fatalf("unexpected non-zero hold/debt: held=%d debt=%d", finalBal.HeldMicro, finalBal.DebtMicro)
	}

	summary := map[string]any{
		"app_name":               appName,
		"deploy_duration_ms":     deployDur.Milliseconds(),
		"total_test_duration_ms": time.Since(runStarted).Milliseconds(),
		"final_balance_micro":    finalUser.BalanceMicro,
		"final_held_micro":       finalBal.HeldMicro,
		"final_debt_micro":       finalBal.DebtMicro,
		"lingering_transient":    lingeringTransient,
		"cases":                  reports,
	}
	// Capture sanitized Modal app logs before DrainAndStop so we have exact GPU Snapshot / VRAM / infer_s metrics.
	{
		logCtx, cancelLogs := context.WithTimeout(ctx, 18*time.Second)
		cmd := exec.CommandContext(logCtx, modalBin, "app", "logs", appName, "--timestamps")
		var cleanEnv []string
		for _, kv := range os.Environ() {
			k := strings.ToUpper(strings.SplitN(kv, "=", 2)[0])
			if k == "HTTP_PROXY" || k == "HTTPS_PROXY" || k == "ALL_PROXY" || k == "NO_PROXY" || k == "MODAL_PROFILE" {
				continue
			}
			cleanEnv = append(cleanEnv, kv)
		}
		cmd.Env = append(cleanEnv, "MODAL_TOKEN_ID="+tokenID, "MODAL_TOKEN_SECRET="+tokenSecret, "NO_PROXY=*", "no_proxy=*", "NO_COLOR=1", "PYTHONUTF8=1")
		rawLogs, _ := cmd.CombinedOutput()
		cancelLogs()
		scrubbed := strings.ReplaceAll(string(rawLogs), tokenID, "[redacted]")
		scrubbed = strings.ReplaceAll(scrubbed, tokenSecret, "[redacted]")
		_ = os.WriteFile(filepath.Join(outDir, "modal_app_logs.txt"), []byte(scrubbed), 0o644)
	}

	rawSum, _ := json.MarshalIndent(summary, "", "  ")
	_ = os.WriteFile(filepath.Join(outDir, "batch_e_summary.json"), rawSum, 0o644)
}

func inspectCompletedCase(
	t *testing.T,
	srv *Server,
	name, inputType string,
	fileBytes int64,
	taskID string,
	submitMs, totalMs, chargedMicro int64,
	body map[string]any,
) (batchECaseReport, map[string][]byte) {
	t.Helper()
	rep := batchECaseReport{
		Name:         name,
		InputType:    inputType,
		FileBytes:    fileBytes,
		TaskID:       taskID,
		Status:       fmt.Sprint(body["status"]),
		SubmitWallMs: submitMs,
		TotalWallMs:  totalMs,
		ChargedMicro: chargedMicro,
		OutputSizes:  map[string]int{},
	}
	artifacts := map[string][]byte{}
	if meta, ok := body["metadata"].(map[string]any); ok {
		if d, ok := meta["duration_ms"].(float64); ok {
			rep.DurationMs = int64(d)
		}
		if p, ok := meta["partial"].(bool); ok {
			rep.Partial = p
		}
		if fs, ok := meta["format_status"].(map[string]any); ok {
			rep.FormatStatus = fs
		}
		if fe, ok := meta["format_errors"].(map[string]any); ok {
			rep.FormatErrors = fe
		}
	}
	outs, _ := body["outputs"].([]any)
	corsOK := len(outs) > 0
	for _, rawOut := range outs {
		o, ok := rawOut.(map[string]any)
		if !ok {
			continue
		}
		kind := fmt.Sprint(o["type"])
		rep.OutputKinds = append(rep.OutputKinds, kind)
		u, err := url.Parse(fmt.Sprint(o["url"]))
		if err != nil {
			t.Fatalf("%s invalid output url %v: %v", name, o["url"], err)
		}
		req := httptest.NewRequest(http.MethodGet, u.RequestURI(), nil)
		req.Header.Set("Origin", "https://studio.relaymux.test")
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != "https://studio.relaymux.test" {
			t.Fatalf("%s output %s fetch failed: code=%d acao=%q", name, kind, w.Code, w.Header().Get("Access-Control-Allow-Origin"))
		}
		b := w.Body.Bytes()
		rep.OutputSizes[kind] = len(b)
		artifacts[kind] = b
		if kind == "midi" && (len(b) < 4 || string(b[:4]) != "MThd") {
			t.Fatalf("%s invalid MIDI header", name)
		}
		if kind == "events" && !json.Valid(b) {
			t.Fatalf("%s invalid events JSON", name)
		}
		if kind == "analysis" {
			var doc map[string]any
			if err := json.Unmarshal(b, &doc); err != nil {
				t.Fatalf("%s invalid analysis.json: %v", name, err)
			}
			summary := map[string]any{"schema_version": doc["schema_version"], "duration_ms": doc["duration_ms"]}
			for _, field := range []string{"beats", "downbeats_ms", "melody", "chords", "key", "structure"} {
				if arr, ok := doc[field].([]any); ok {
					summary[field+"_count"] = len(arr)
					if len(arr) > 0 {
						summary[field+"_first"] = arr[0]
					}
				}
			}
			rep.AnalysisSummary = summary
		}
	}
	rep.CORSChecked = corsOK
	return rep, artifacts
}

func writeSanitizedJSON(t *testing.T, dst string, body map[string]any) {
	t.Helper()
	raw, _ := json.MarshalIndent(body, "", "  ")
	redacted := regexp.MustCompile(`sig=[0-9a-f]+`).ReplaceAllString(string(raw), "sig=[redacted]")
	redacted = strings.ReplaceAll(redacted, "http://example.com", "https://api.example.com")
	_ = os.WriteFile(dst, []byte(redacted+"\n"), 0o644)
}
