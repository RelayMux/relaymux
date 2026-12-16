package ops

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestSQLiteBackupChecksumVerifyAndRestoreToEmptyDB(t *testing.T) {
	var (
		mu   sync.Mutex
		objs = map[string][]byte{}
	)
	s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/bkp-bucket/")
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			objs[key] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := objs[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/x-sqlite3")
			_, _ = w.Write(b)
		}
	}))
	defer s3Srv.Close()

	ctx := context.Background()
	srcPath := filepath.Join(t.TempDir(), "source.db")
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: srcPath, SecretKey: "bkp-secret"})
	if err != nil {
		t.Fatalf("open source store: %v", err)
	}
	defer func() { _ = st.Close() }()

	actor := domain.Actor{UserID: "admin", IP: "127.0.0.1"}
	if _, err := st.SaveBackupS3Settings(ctx, actor, domain.S3Config{
		Enabled:         true,
		Endpoint:        s3Srv.URL,
		Region:          "auto",
		Bucket:          "bkp-bucket",
		Prefix:          "prod",
		AccessKeyID:     "AKIA",
		SecretAccessKey: "SECRET",
		ForcePathStyle:  true,
	}, false); err != nil {
		t.Fatalf("SaveBackupS3Settings: %v", err)
	}

	if _, err := st.UpsertModel(ctx, domain.Model{
		ID: "backup-model-1", DisplayName: "Backup Model", Modality: domain.ModalityVideo,
		BillingMode: domain.BillingPerCall, FixedMicro: 500_000, Enabled: true,
	}); err != nil {
		t.Fatalf("UpsertModel: %v", err)
	}

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	bkpSvc := NewBackupService(st, pool, nil)

	run, err := bkpSvc.RunBackup(ctx, "manual")
	if err != nil {
		t.Fatalf("RunBackup: %v", err)
	}
	if run.Status != "completed" || run.SizeBytes == 0 || len(run.SHA256) != 64 || !strings.HasPrefix(run.StorageKey, "prod/backups/sqlite-") {
		t.Fatalf("unexpected backup run: %+v", run)
	}

	// Wrong expected SHA-256 must fail cleanly before overwriting target.
	restoredPath := filepath.Join(t.TempDir(), "restored.db")
	if err := bkpSvc.RestoreSQLite(ctx, run.StorageKey, strings.Repeat("0", 64), restoredPath); !errors.Is(err, domain.ErrInvalidSignature) {
		t.Fatalf("expected checksum mismatch error, got %v", err)
	}

	// Valid checksum restores cleanly into a fresh DB file preserving all data.
	if err := bkpSvc.RestoreSQLite(ctx, run.StorageKey, run.SHA256, restoredPath); err != nil {
		t.Fatalf("RestoreSQLite: %v", err)
	}
	restored, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: restoredPath, SecretKey: "bkp-secret"})
	if err != nil {
		t.Fatalf("open restored store: %v", err)
	}
	defer func() { _ = restored.Close() }()

	m, err := restored.GetModel(ctx, "backup-model-1")
	if err != nil || m.DisplayName != "Backup Model" || m.Modality != domain.ModalityVideo {
		t.Fatalf("restored model missing or corrupted: %+v err=%v", m, err)
	}
}
