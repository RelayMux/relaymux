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
}
