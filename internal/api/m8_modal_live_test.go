//go:build modal_live

package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/compute"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

// TestM8ModalLiveClosedLoop is the human-approved paid Modal acceptance run. It never runs in CI:
// it requires the modal_live build tag plus RELAYMUX_MODAL_LIVE=1 and operator-supplied credentials.
func TestM8ModalLiveClosedLoop(t *testing.T) {
	if os.Getenv("RELAYMUX_MODAL_LIVE") != "1" {
		t.Skip("set RELAYMUX_MODAL_LIVE=1 to run the paid Modal acceptance test")
	}
	tokenID := strings.TrimSpace(os.Getenv("RELAYMUX_MODAL_TOKEN_ID"))
	tokenSecret := strings.TrimSpace(os.Getenv("RELAYMUX_MODAL_TOKEN_SECRET"))
	proxyRaw := strings.TrimSpace(os.Getenv("RELAYMUX_MODAL_PROXY_URL"))
	appName := strings.TrimSpace(os.Getenv("RELAYMUX_MODAL_APP_NAME"))
	if appName == "" {
		appName = "rm-ace-e2e"
	}
	if tokenID == "" || tokenSecret == "" || proxyRaw == "" || os.Getenv("RELAYMUX_TEST_WORKSPACE_ID") == "" || os.Getenv("RELAYMUX_TEST_ENVIRONMENT") == "" {
		t.Fatal("RELAYMUX_MODAL_TOKEN_ID/SECRET, RELAYMUX_MODAL_PROXY_URL, RELAYMUX_TEST_WORKSPACE_ID and RELAYMUX_TEST_ENVIRONMENT are required")
	}
	proxyURL, err := url.Parse(proxyRaw)
	if err != nil || proxyURL.Hostname() == "" || proxyURL.Port() == "" {
		t.Fatalf("invalid RELAYMUX_MODAL_PROXY_URL")
	}
	proxyPort, _ := strconv.Atoi(proxyURL.Port())

	ctx := context.Background()
	logf := func(format string, args ...any) {
		t.Logf("[%s] "+format, append([]any{time.Now().Format("15:04:05")}, args...)...)
	}

	// In-memory S3 stand-in for white-label media custody (the only loopback target allowed by SSRF policy here).
	var (
		s3Mu      sync.Mutex
		s3Objects = map[string][]byte{}
	)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		switch r.Method {
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			s3Mu.Lock()
			s3Objects[key] = body
			s3Mu.Unlock()
		case http.MethodGet:
			s3Mu.Lock()
			data, ok := s3Objects[key]
			s3Mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write(data)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer s3Srv.Close()

	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: filepath.Join(t.TempDir(), "live.db"), SecretKey: "m8-live-acceptance-secret-key-32b!!"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	modalDrv := compute.NewModalDriver(compute.ModalDriverConfig{
		SocketPath:     os.Getenv("RELAYMUX_COMPUTE_LAUNCHER_SOCKET"),
		CommandTimeout: 75 * time.Minute,
	})
	srv, err := NewServer(st, nil, "m8-live", nil,
		WithEgressOptions(egress.Options{
			SSRF: egress.SSRFPolicy{AllowedCIDRs: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}},
		}),
		WithComputeOptions(
			compute.WithEnabled(true),
			compute.WithDrivers(modalDrv),
			compute.WithDrainTiming(10*time.Minute, 2*time.Second),
		),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	adminPass := rand.Text() + "A1!"
	admin, err := srv.AuthService().CreateUser(ctx, "m8-live-admin@example.test", adminPass, domain.RoleAdmin, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, adminTok, adminSess, err := srv.AuthService().Login(ctx, admin.Email, adminPass, "127.0.0.1", "live")
	if err != nil {
		t.Fatal(err)
	}
	actor := domain.Actor{UserID: admin.ID, IP: "127.0.0.1"}
	if _, err := st.SaveCommerceSettings(ctx, actor, domain.CommerceSettings{BaseCurrency: domain.Currency("USD")}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
		Enabled: true, Endpoint: s3Srv.URL, Bucket: "rm-live", Region: "us-east-1",
		AccessKeyID: "ak-live", SecretAccessKey: "sk-live", ForcePathStyle: true,
		SignedURLTTLSec: 900, RetentionDays: 1, MaxStageBytes: 64 << 20,
	}, false); err != nil {
		t.Fatal(err)
	}
	proxyRec, err := st.CreateProxy(ctx, domain.EgressProxy{
		Name: "local-egress", Protocol: proxyURL.Scheme, Host: proxyURL.Hostname(), Port: proxyPort, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	adminCall := func(method, path string, body any) (int, []byte) {
		t.Helper()
		var rb io.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rb = bytes.NewReader(b)
		}
		req := httptest.NewRequest(method, path, rb)
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: adminTok})
		req.Header.Set(auth.CSRFHeaderName, adminSess.CSRFToken)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, req)
		return w.Code, w.Body.Bytes()
	}
	mustAdmin := func(method, path string, body any, want int) []byte {
		t.Helper()
		code, raw := adminCall(method, path, body)
		if code != want {
			t.Fatalf("%s %s = %d want %d body=%s", method, path, code, want, string(raw))
		}
		return raw
	}

	// 1. Encrypted operator connection bound to the fail-closed isolated proxy.
	var conn domain.ComputeConnection
	_ = json.Unmarshal(mustAdmin(http.MethodPost, "/api/v1/admin/compute/connections", map[string]any{
		"name":         "modal-live",
		"driver":       "modal",
		"workspace_id": os.Getenv("RELAYMUX_TEST_WORKSPACE_ID"), "environment_name": os.Getenv("RELAYMUX_TEST_ENVIRONMENT"),
		"credential_json": `{"token_id":"` + tokenID + `","token_secret":"` + tokenSecret + `"}`,
		"egress_mode":     "proxy_required",
		"proxy_id":        proxyRec.ID,
	}, http.StatusCreated), &conn)
	logf("connection created %s", conn.ID)
	mustAdmin(http.MethodPost, "/api/v1/admin/compute/connections/"+conn.ID+"/verify", map[string]any{}, http.StatusOK)
	logf("connection verified through isolated proxy")

	var dep domain.ComputeDeployment
	_ = json.Unmarshal(mustAdmin(http.MethodPost, "/api/v1/admin/compute/deployments", map[string]any{
		"slug": "ace-step-1-5", "connection_id": conn.ID, "artifact_id": "art-modal-ace-step-1-5-v1", "app_name": appName,
	}, http.StatusCreated), &dep)

	// Teardown safety net: the remote app is stopped even if any assertion below fails.
	stoppedByFlow := false
	t.Cleanup(func() {
		if stoppedByFlow {
			return
		}
		logf("cleanup: forcing remote stop of %s", appName)
		cctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		full, _ := st.GetComputeConnection(cctx, conn.ID, true)
		info, _ := egress.BuildProxyURL(proxyRec)
		_, stopErr := modalDrv.Stop(cctx, compute.DriverContext{Connection: full, ProxyURL: info.NormalizedURL}, domain.ComputeDeployment{AppName: appName})
		if stopErr != nil {
			t.Errorf("cleanup stop failed: %v", stopErr)
		}
	})

	// 2. Deploy (prewarm weights on CPU, then deploy the two-tier app). Never auto-publishes.
	deployStart := time.Now()
	code, raw := adminCall(http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/deploy", map[string]any{"idempotency_key": "live-deploy-" + appName})
	logf("deploy submit returned %d after %s", code, time.Since(deployStart).Round(time.Second))
	if code != http.StatusAccepted && code != http.StatusOK {
		t.Fatalf("deploy failed: %d %s", code, string(raw))
	}
	var deploySubmit struct {
		Job domain.ComputeJob `json:"job"`
	}
	_ = json.Unmarshal(raw, &deploySubmit)
	for deadline := time.Now().Add(20 * time.Minute); ; {
		j, err := st.GetComputeJob(ctx, deploySubmit.Job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == domain.ComputeJobSucceeded {
			break
		}
		if j.Status == domain.ComputeJobFailed || j.Status == domain.ComputeJobNeedsReconcile {
			t.Fatalf("deploy job %s ended in %s: %s", j.ID, j.Status, j.ErrorMessage)
		}
		if time.Now().After(deadline) {
			t.Fatalf("deploy job %s timed out in %s", j.ID, j.Status)
		}
		time.Sleep(2 * time.Second)
	}
	logf("deploy completed after %s", time.Since(deployStart).Round(time.Second))
	depNow, _ := st.GetComputeDeployment(ctx, dep.ID, false)
	if depNow.PublishedModelID != nil || depNow.LifecycleState != domain.ComputeStateDeployed {
		t.Fatalf("deploy must stop at deployed without auto-publish: %+v", depNow)
	}
	logf("deployed base_url host=%s", hostOnly(depNow.BaseURL))

	// 3. CPU-only health verification via internal/egress (proxy_required).
	var healthOK bool
	for i := 0; i < 6 && !healthOK; i++ {
		code, raw = adminCall(http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/health", map[string]any{})
		healthOK = code == http.StatusOK
		if !healthOK {
			logf("health attempt %d: %d %s", i+1, code, truncate(string(raw), 200))
			time.Sleep(10 * time.Second)
		}
	}
	if !healthOK {
		t.Fatal("CPU health verification never passed")
	}
	logf("CPU health verified")

	// 4. Explicit Publish with fixed retail and conservative procurement cap (L3 margin guard).
	mustAdmin(http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/publish", map[string]any{
		"model_id":              "ace-step-1.5",
		"display_name":          "ACE-Step 1.5 Music",
		"billing_mode":          "per_call",
		"fixed_micro":           200_000,
		"cost_spec_json":        `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":50000}]}]}`,
		"visible_in_storefront": true,
	}, http.StatusOK)
	logf("published ace-step-1.5 into unified catalog")

	// 5. Customer async invocation with a virtual API key.
	cust, err := srv.AuthService().CreateUser(ctx, "m8-live-cust@example.test", rand.Text()+"U1!", domain.RoleUser, 1_000_000)
	if err != nil {
		t.Fatal(err)
	}
	_, apiKey, err := srv.AuthService().CreateAPIKey(ctx, cust.ID, "live-key", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/audio/music", strings.NewReader(`{"model":"ace-step-1.5","prompt":"Warm cinematic lo-fi electric piano, soft vinyl texture, gentle brushed drums","instrumental":true,"duration":15,"bpm":88,"key_scale":"C major","audio_format":"mp3","seed":42}`))
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted {
		t.Fatalf("POST /v1/audio/music = %d %s", w.Code, w.Body.String())
	}
	var queued struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &queued)
	logf("customer task %s queued", queued.ID)

	invokeStart := time.Now()
	var task domain.AsyncTask
	for time.Since(invokeStart) < 12*time.Minute {
		_ = srv.multimodal.ProcessOnce(ctx)
		task, _ = st.GetAsyncTask(ctx, queued.ID, false)
		if task.Status.IsTerminal() {
			break
		}
		_, _ = st.SQLDB().ExecContext(ctx, `UPDATE async_tasks SET next_poll_at = ?, lease_until = NULL WHERE id = ? AND status = 'in_progress'`,
			time.Now().UTC().Format(time.RFC3339Nano), queued.ID)
		time.Sleep(5 * time.Second)
	}
	logf("task terminal status=%s after %s err=%s", task.Status, time.Since(invokeStart).Round(time.Second), task.ErrorMessage)
	if task.Status != domain.TaskCompleted {
		t.Fatalf("music task did not complete: %+v", task)
	}

	// 6. White-label result, signed media download, and zero vendor/credential leakage.
	tr := httptest.NewRequest(http.MethodGet, "/v1/tasks/"+queued.ID, nil)
	tr.Header.Set("Authorization", "Bearer "+apiKey)
	tw := httptest.NewRecorder()
	srv.ServeHTTP(tw, tr)
	rawTask := tw.Body.String()
	for _, leak := range []string{tokenID, tokenSecret, "modal.run", appName, "wk-", "ws-"} {
		if strings.Contains(rawTask, leak) {
			t.Fatalf("customer task view leaked %q", leak)
		}
	}
	var view struct {
		Result struct {
			Audio struct {
				URL       string `json:"url"`
				SizeBytes int64  `json:"size_bytes"`
			} `json:"audio"`
			DurationSeconds float64 `json:"duration_seconds"`
			Observation     struct {
				GPUElapsedSec float64 `json:"gpu_elapsed_sec"`
			} `json:"observation"`
		} `json:"result"`
	}
	_ = json.Unmarshal([]byte(rawTask), &view)
	mw := httptest.NewRecorder()
	srv.ServeHTTP(mw, httptest.NewRequest(http.MethodGet, view.Result.Audio.URL, nil))
	audio := mw.Body.Bytes()
	if mw.Code != http.StatusOK || len(audio) < 1024 || int64(len(audio)) != view.Result.Audio.SizeBytes {
		t.Fatalf("signed media download failed: code=%d len=%d declared=%d", mw.Code, len(audio), view.Result.Audio.SizeBytes)
	}
	mp3Like := bytes.HasPrefix(audio, []byte("ID3")) || (audio[0] == 0xFF && audio[1]&0xE0 == 0xE0)
	logf("audio custody OK: %d bytes, mp3_header=%v, duration=%.1fs, gpu_elapsed_obs=%.2fs", len(audio), mp3Like, view.Result.DurationSeconds, view.Result.Observation.GPUElapsedSec)
	if !mp3Like {
		t.Fatal("downloaded audio does not look like MP3")
	}

	// 7. Exact int64 settlement: fixed retail 200_000 micro, nothing left held.
	custAfter, _ := st.GetUserByID(ctx, cust.ID)
	logf("ledger: balance=%d held=%d", custAfter.BalanceMicro, custAfter.HeldMicro)
	if custAfter.BalanceMicro != 800_000 || custAfter.HeldMicro != 0 {
		t.Fatalf("expected balance=800000 held=0, got %d/%d", custAfter.BalanceMicro, custAfter.HeldMicro)
	}

	// 8. Drain & Stop through the transactional fence, then confirm remote state via Runner inspect.
	stopRaw := mustAdmin(http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/drain-stop", map[string]any{"idempotency_key": "live-stop-" + appName}, http.StatusAccepted)
	var stopSubmit struct {
		Job domain.ComputeJob `json:"job"`
	}
	_ = json.Unmarshal(stopRaw, &stopSubmit)
	for deadline := time.Now().Add(3 * time.Minute); ; {
		j, err := st.GetComputeJob(ctx, stopSubmit.Job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if j.Status == domain.ComputeJobSucceeded {
			break
		}
		if j.Status == domain.ComputeJobFailed || j.Status == domain.ComputeJobNeedsReconcile {
			t.Fatalf("drain-stop job %s ended in %s: %s", j.ID, j.Status, j.ErrorMessage)
		}
		if time.Now().After(deadline) {
			t.Fatalf("drain-stop job %s timed out in %s", j.ID, j.Status)
		}
		time.Sleep(time.Second)
	}
	final, _ := st.GetComputeDeployment(ctx, dep.ID, false)
	logf("deployment lifecycle=%s", final.LifecycleState)
	if final.LifecycleState != domain.ComputeStateStopped {
		t.Fatalf("expected stopped, got %s", final.LifecycleState)
	}
	code, raw = adminCall(http.MethodPost, "/api/v1/admin/compute/deployments/"+dep.ID+"/reconcile", map[string]any{"idempotency_key": "live-reconcile-" + appName})
	final, err = st.GetComputeDeployment(ctx, dep.ID, false)
	if code != http.StatusOK || err != nil || final.LifecycleState != domain.ComputeStateStopped {
		t.Fatalf("post-stop reconcile HTTP %d: state=%s err=%v", code, final.LifecycleState, err)
	}
	stoppedByFlow = true

	jobs, err := st.ListComputeJobs(ctx, dep.ID, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range jobs {
		if strings.Contains(j.SanitizedLog, tokenSecret) || strings.Contains(j.SanitizedLog, tokenID) {
			t.Fatalf("job %s log leaked deployment credential", j.ID)
		}
	}
}

func hostOnly(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
