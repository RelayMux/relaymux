package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM3MigrationAndMediaSettingsParity(t *testing.T) {
	t.Run("sqlite", func(t *testing.T) {
		st, err := Open(context.Background(), Config{Driver: DriverSQLite, DSN: ":memory:", SecretKey: "m3-test"})
		if err != nil {
			t.Fatalf("open sqlite: %v", err)
		}
		defer func() { _ = st.Close() }()
		exerciseM3Foundation(t, st)
	})
	if dsn := os.Getenv("RELAYMUX_TEST_POSTGRES_DSN"); dsn != "" {
		t.Run("postgres", func(t *testing.T) {
			st, err := Open(context.Background(), Config{Driver: DriverPostgres, DSN: dsn, SecretKey: "m3-test"})
			if err != nil {
				t.Fatalf("open postgres: %v", err)
			}
			defer func() { _ = st.Close() }()
			exerciseM3Foundation(t, st)
		})
	}
}

func exerciseM3Foundation(t *testing.T, st *Store) {
	t.Helper()
	ctx := context.Background()

	// Route plugin_id & plugin_config_json round-trip.
	prov, err := st.CreateProvider(ctx, domain.Provider{
		Name:         "M3 Prov " + newID("p"),
		ProtocolType: domain.ProtocolOpenAIChat,
		BaseURL:      "https://api.vendor.test/v1",
		APIKey:       "sk-vendor",
		Enabled:      true,
	})
	if err != nil {
		t.Fatalf("CreateProvider: %v", err)
	}
	modelID := "m3-vid-" + newID("m")
	if _, err := st.UpsertModel(ctx, domain.Model{
		ID:          modelID,
		DisplayName: "M3 Video",
		Modality:    domain.ModalityVideo,
		BillingMode: domain.BillingPerCall,
		FixedMicro:  1_000_000,
		Enabled:     true,
	}); err != nil {
		t.Fatalf("UpsertModel: %v", err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{
		ModelID:          modelID,
		ProviderID:       prov.ID,
		UpstreamModel:    "fal-ai/kling-video",
		PluginID:         "fal-video",
		PluginConfigJSON: `{"poll_interval_ms":2000}`,
		Enabled:          true,
	})
	if err != nil {
		t.Fatalf("CreateRoute: %v", err)
	}
	if route.PluginID != "fal-video" || route.PluginConfigJSON != `{"poll_interval_ms":2000}` {
		t.Fatalf("unexpected route plugin fields: %+v", route)
	}

	// Media & Backup S3 settings encrypt secrets at rest and redact when includeSecret=false.
	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	savedMedia, err := st.SaveMediaS3Settings(ctx, actor, domain.S3Config{
		Enabled:         true,
		Endpoint:        "https://r2.example.test",
		Region:          "auto",
		Bucket:          "media",
		AccessKeyID:     "AKIA_M",
		SecretAccessKey: "SECRET_M",
		ForcePathStyle:  true,
	}, false)
	if err != nil {
		t.Fatalf("SaveMediaS3Settings: %v", err)
	}
	if !savedMedia.HasSecret || savedMedia.SecretAccessKey != "" {
		t.Fatalf("expected redacted secret on default read: %+v", savedMedia)
	}
	withSecret, err := st.MediaS3Settings(ctx, true)
	if err != nil || withSecret.SecretAccessKey != "SECRET_M" {
		t.Fatalf("expected decrypted secret, got %+v err=%v", withSecret, err)
	}

	// MediaAsset lifecycle.
	u, err := st.CreateUser(ctx, domain.User{Email: newID("u") + "@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	asset, err := st.CreateMediaAsset(ctx, domain.MediaAsset{
		UserID:      u.ID,
		StorageKey:  "assets/" + newID("k") + ".png",
		ContentType: "image/png",
		Status:      domain.MediaStaging,
		ExpiresAt:   time.Now().UTC().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateMediaAsset: %v", err)
	}
	ready, err := st.MarkMediaAssetReady(ctx, asset.ID, "image/png", 1234, "deadbeef")
	if err != nil {
		t.Fatalf("MarkMediaAssetReady: %v", err)
	}
	if ready.Status != domain.MediaReady || ready.SizeBytes != 1234 || ready.SHA256 != "deadbeef" {
		t.Fatalf("unexpected ready asset: %+v", ready)
	}

	// RenewTaskLease supports CAS renewal for both submitting and in_progress tasks.
	key, err := st.CreateAPIKey(ctx, domain.APIKey{UserID: u.ID, KeyPrefix: "m3", KeyHash: newID("hash")})
	if err != nil {
		t.Fatalf("CreateAPIKey: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	lease1 := now.Add(30 * time.Second)
	lease2 := now.Add(60 * time.Second)
	admitted, _, err := st.AdmitAsyncTask(ctx, AdmitTaskRequest{
		Task: domain.AsyncTask{
			UserID:     u.ID,
			APIKeyID:   key.ID,
			ModelID:    modelID,
			ProviderID: prov.ID,
			RouteID:    route.ID,
			PluginID:   "fal-video",
			Modality:   domain.ModalityVideo,
			Endpoint:   "/v1/videos",
			TimeoutAt:  now.Add(5 * time.Minute),
		},
		Hold: HoldRequest{
			RequestID: newID("req"),
			UserID:    u.ID,
			APIKeyID:  key.ID,
			ModelID:   modelID,
			Endpoint:  "/v1/videos",
			HoldMicro: 0,
			Now:       now,
		},
	})
	if err != nil {
		t.Fatalf("AdmitAsyncTask: %v", err)
	}
	ok, err := st.TransitionTaskSubmitting(ctx, admitted.ID, lease1)
	if err != nil || !ok {
		t.Fatalf("TransitionTaskSubmitting: ok=%v err=%v", ok, err)
	}
	if ok, err := st.RenewTaskLease(ctx, admitted.ID, lease1, lease2, now); err != nil || !ok {
		t.Fatalf("RenewTaskLease submitting failed: ok=%v err=%v", ok, err)
	}
	if ok, err := st.RenewTaskLease(ctx, admitted.ID, lease1, lease2.Add(time.Second), now); err != nil || ok {
		t.Fatalf("RenewTaskLease stale submitting should fail: ok=%v err=%v", ok, err)
	}
	if ok, err := st.TransitionTaskInProgress(ctx, admitted.ID, "up-1", now, &lease2); err != nil || !ok {
		t.Fatalf("TransitionTaskInProgress: ok=%v err=%v", ok, err)
	}
	leased, err := st.LeaseDueTasks(ctx, now, 30*time.Second, 10)
	if err != nil || len(leased) != 1 || leased[0].ID != admitted.ID || leased[0].LeaseUntil == nil {
		t.Fatalf("LeaseDueTasks in_progress: len=%d err=%v", len(leased), err)
	}
	gotLease := *leased[0].LeaseUntil
	nextLease := gotLease.Add(30 * time.Second)
	if ok, err := st.RenewTaskLease(ctx, admitted.ID, gotLease, nextLease, now); err != nil || !ok {
		t.Fatalf("RenewTaskLease in_progress failed: ok=%v err=%v", ok, err)
	}
	if ok, err := st.RenewTaskLease(ctx, admitted.ID, gotLease, nextLease.Add(time.Second), now); err != nil || ok {
		t.Fatalf("RenewTaskLease stale in_progress should fail: ok=%v err=%v", ok, err)
	}
}
