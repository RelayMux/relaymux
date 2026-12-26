package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
	"github.com/RelayMux/relaymux/internal/store"
)

func openTestMediaServiceWithTimeouts(t *testing.T, s3URL string, timeouts TransferTimeouts) (*Service, *store.Store, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "unit-test-secret"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	user, err := st.CreateUser(ctx, domain.User{Email: "transfer@example.test", PasswordHash: "hash", Role: domain.RoleUser, Status: "active"})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	if _, err := st.SaveMediaS3Settings(ctx, domain.Actor{UserID: "admin"}, domain.S3Config{
		Enabled:         true,
		Endpoint:        s3URL,
		Region:          "auto",
		Bucket:          "media-bucket",
		Prefix:          "custody",
		AccessKeyID:     "AKIA_MEDIA",
		SecretAccessKey: "SECRET_MEDIA",
		ForcePathStyle:  true,
		SignedURLTTLSec: 600,
		RetentionDays:   7,
		MaxStageBytes:   4 << 20,
	}, false); err != nil {
		t.Fatalf("SaveMediaS3Settings: %v", err)
	}

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	return NewService(st, pool, WithTransferTimeouts(timeouts)), st, user.ID
}

type chunkedSlowReader struct {
	data  []byte
	pos   int
	chunk int
	delay time.Duration
}

func (r *chunkedSlowReader) Read(p []byte) (int, error) {
	if r.pos >= len(r.data) {
		return 0, io.EOF
	}
	time.Sleep(r.delay)
	end := min(len(r.data), r.pos+r.chunk, r.pos+len(p))
	n := copy(p, r.data[r.pos:end])
	r.pos += n
	return n, nil
}

func (r *chunkedSlowReader) Seek(offset int64, whence int) (int64, error) {
	var next int64
	switch whence {
	case io.SeekStart:
		next = offset
	case io.SeekCurrent:
		next = int64(r.pos) + offset
	case io.SeekEnd:
		next = int64(len(r.data)) + offset
	default:
		return 0, errors.New("invalid whence")
	}
	if next < 0 || next > int64(len(r.data)) {
		return 0, errors.New("seek out of range")
	}
	r.pos = int(next)
	return next, nil
}

func TestTransferTimeoutsClampedBelowStagingGrace(t *testing.T) {
	got := (TransferTimeouts{MaxItemStageTime: stagingGrace + time.Minute}).normalized()
	if got.MaxItemStageTime >= stagingGrace {
		t.Fatalf("MaxItemStageTime (%s) must be strictly < stagingGrace (%s)", got.MaxItemStageTime, stagingGrace)
	}
	if MaxItemStageTime >= stagingGrace {
		t.Fatalf("default MaxItemStageTime (%s) must be strictly < stagingGrace (%s)", MaxItemStageTime, stagingGrace)
	}
}

func TestStageFromURLSteadySlowDownloadSucceedsAcrossIdleTimeout(t *testing.T) {
	s3Srv, objs, mu := newMockS3Server(t)
	flusherPayload := bytes.Repeat([]byte("A"), 5)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		w.WriteHeader(http.StatusOK)
		fl, _ := w.(http.Flusher)
		for i := range flusherPayload {
			_, _ = w.Write(flusherPayload[i : i+1])
			if fl != nil {
				fl.Flush()
			}
			time.Sleep(45 * time.Millisecond)
		}
	}))
	defer upstream.Close()

	// Total download time (~225ms) exceeds DownloadIdleTimeout (110ms), yet every chunk makes progress.
	svc, _, userID := openTestMediaServiceWithTimeouts(t, s3Srv.URL, TransferTimeouts{
		MaxItemStageTime:    3 * time.Second,
		FetchHeaderTimeout:  500 * time.Millisecond,
		DownloadIdleTimeout: 110 * time.Millisecond,
		UploadIdleTimeout:   500 * time.Millisecond,
		UploadCommitTimeout: 500 * time.Millisecond,
	})
	staged, err := svc.StageFromURL(t.Context(), StageURLRequest{
		UserID:    userID,
		SourceURL: upstream.URL + "/slow-steady.mp3",
	})
	if err != nil {
		t.Fatalf("steady slow download failed: %v", err)
	}
	if staged.Asset.SizeBytes != int64(len(flusherPayload)) {
		t.Fatalf("unexpected size: %d", staged.Asset.SizeBytes)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(objs) != 1 {
		t.Fatalf("expected 1 stored object, got %d", len(objs))
	}
}

func TestStageFromURLFetchHeaderAndDownloadIdleTimeouts(t *testing.T) {
	const secretCanary = "tok=super-secret-query-token"
	s3Srv, _, _ := newMockS3Server(t)

	t.Run("fetch header timeout", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		}))
		defer upstream.Close()

		svc, _, userID := openTestMediaServiceWithTimeouts(t, s3Srv.URL, TransferTimeouts{
			MaxItemStageTime:    3 * time.Second,
			FetchHeaderTimeout:  120 * time.Millisecond,
			DownloadIdleTimeout: 500 * time.Millisecond,
		})
		_, err := svc.StageFromURL(t.Context(), StageURLRequest{
			UserID:    userID,
			SourceURL: upstream.URL + "/hang?" + secretCanary,
		})
		var se *StageError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StageError, got %T: %v", err, err)
		}
		if se.Phase != "upstream_fetch" || se.Category != "timeout" || se.HTTPStatus != 0 {
			t.Fatalf("unexpected StageError: %+v", se)
		}
		if strings.Contains(err.Error(), secretCanary) || strings.Contains(err.Error(), upstream.URL) {
			t.Fatalf("StageError leaked source URL/secret: %v", err)
		}
	})

	t.Run("download body stall", func(t *testing.T) {
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "audio/mpeg")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("partial"))
			if fl, ok := w.(http.Flusher); ok {
				fl.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-time.After(time.Second):
			}
		}))
		defer upstream.Close()

		svc, _, userID := openTestMediaServiceWithTimeouts(t, s3Srv.URL, TransferTimeouts{
			MaxItemStageTime:    3 * time.Second,
			FetchHeaderTimeout:  500 * time.Millisecond,
			DownloadIdleTimeout: 120 * time.Millisecond,
		})
		_, err := svc.StageFromURL(t.Context(), StageURLRequest{
			UserID:    userID,
			SourceURL: upstream.URL + "/stall?" + secretCanary,
		})
		var se *StageError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StageError, got %T: %v", err, err)
		}
		if se.Phase != "upstream_download" || se.Category != "timeout" || se.DownloadMS < 80 {
			t.Fatalf("unexpected StageError: %+v", se)
		}
		if strings.Contains(err.Error(), secretCanary) || strings.Contains(err.Error(), upstream.URL) {
			t.Fatalf("StageError leaked source URL/secret: %v", err)
		}
	})
}

func TestUploadProgressReaderSteadyAndCommitTimeout(t *testing.T) {
	t.Run("steady slow upload succeeds beyond idle timeout", func(t *testing.T) {
		s3Srv, objs, mu := newMockS3Server(t)
		svc, st, userID := openTestMediaServiceWithTimeouts(t, s3Srv.URL, TransferTimeouts{
			MaxItemStageTime:    3 * time.Second,
			UploadIdleTimeout:   110 * time.Millisecond,
			UploadCommitTimeout: 400 * time.Millisecond,
		})
		cfg, client, err := svc.s3Client(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		data := bytes.Repeat([]byte("Z"), 60)
		sum := sha256.Sum256(data)
		slow := &chunkedSlowReader{data: data, chunk: 10, delay: 40 * time.Millisecond} // ~240ms total > 110ms idle
		staged, err := svc.uploadAndPersist(t.Context(), cfg, client, "", userID, "audio/mpeg", slow, int64(len(data)), hex.EncodeToString(sum[:]), 0)
		if err != nil {
			t.Fatalf("steady slow upload failed: %v", err)
		}
		mu.Lock()
		got := objs[staged.Asset.StorageKey]
		mu.Unlock()
		if !bytes.Equal(got, data) {
			t.Fatalf("uploaded bytes mismatch: got=%d want=%d", len(got), len(data))
		}
		_ = st
	})

	t.Run("EOF commit header hang retries once with new key", func(t *testing.T) {
		var (
			mu       sync.Mutex
			putKeys  []string
			delKeys  []string
			objects  = map[string][]byte{}
			attempts atomic.Int32
		)
		s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := strings.TrimPrefix(r.URL.Path, "/media-bucket/")
			switch r.Method {
			case http.MethodPut:
				n := attempts.Add(1)
				body, _ := io.ReadAll(r.Body)
				mu.Lock()
				putKeys = append(putKeys, key)
				objects[key] = body
				mu.Unlock()
				if n == 1 {
					// Drain body completely, then hang before sending response headers.
					select {
					case <-r.Context().Done():
					case <-time.After(2 * time.Second):
					}
					return
				}
				w.WriteHeader(http.StatusOK)
			case http.MethodDelete:
				mu.Lock()
				delKeys = append(delKeys, key)
				delete(objects, key)
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer s3Srv.Close()

		svc, st, userID := openTestMediaServiceWithTimeouts(t, s3Srv.URL, TransferTimeouts{
			MaxItemStageTime:    3 * time.Second,
			UploadIdleTimeout:   400 * time.Millisecond,
			UploadCommitTimeout: 100 * time.Millisecond,
		})
		payload := []byte("commit-timeout-retry-payload")
		staged, err := svc.StageBytes(t.Context(), StageBytesRequest{
			UserID:      userID,
			Data:        payload,
			ContentType: "audio/mpeg",
		})
		if err != nil {
			t.Fatalf("expected second attempt to succeed, got %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(putKeys) != 2 || putKeys[0] == putKeys[1] {
			t.Fatalf("expected 2 distinct PUT keys, got %v", putKeys)
		}
		if len(delKeys) != 1 || delKeys[0] != putKeys[0] {
			t.Fatalf("expected cleanup DELETE for first key %q, got %v", putKeys[0], delKeys)
		}
		if !bytes.Equal(objects[putKeys[1]], payload) {
			t.Fatalf("second key content mismatch")
		}
		if staged.Asset.StorageKey != putKeys[1] {
			t.Fatalf("ready asset should point to second key")
		}
		// Verify first media_assets row was marked expired.
		var expiredCount int
		if err := st.SQLDB().QueryRowContext(t.Context(), "SELECT COUNT(*) FROM media_assets WHERE status='expired'").Scan(&expiredCount); err != nil || expiredCount != 1 {
			t.Fatalf("expected 1 expired first-attempt row, got %d err=%v", expiredCount, err)
		}
	})

	t.Run("zero-byte body arms commit timeout", func(t *testing.T) {
		expired := make(chan struct{}, 1)
		ur := newUploadProgressReader(bytes.NewReader(nil), 0, time.Second, 60*time.Millisecond, func() {
			expired <- struct{}{}
		})
		defer ur.stop()
		select {
		case <-expired:
		case <-time.After(500 * time.Millisecond):
			t.Fatal("zero-byte upload reader did not fire commit timeout")
		}
		if !ur.wasExpired() {
			t.Fatal("expected wasExpired() == true")
		}
	})
}

func TestStageFromURLRetryPolicy(t *testing.T) {
	t.Run("5xx retries once without re-fetching upstream", func(t *testing.T) {
		var upstreamHits, putHits, delHits atomic.Int32
		var (
			mu      sync.Mutex
			putKeys []string
			delKeys []string
		)
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			upstreamHits.Add(1)
			w.Header().Set("Content-Type", "audio/mpeg")
			_, _ = w.Write([]byte("audio-bytes-once"))
		}))
		defer upstream.Close()
		s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := strings.TrimPrefix(r.URL.Path, "/media-bucket/")
			switch r.Method {
			case http.MethodPut:
				n := putHits.Add(1)
				mu.Lock()
				putKeys = append(putKeys, key)
				mu.Unlock()
				if n == 1 {
					http.Error(w, "PRIVATE_S3_503_BODY", http.StatusServiceUnavailable)
					return
				}
				w.WriteHeader(http.StatusOK)
			case http.MethodDelete:
				delHits.Add(1)
				mu.Lock()
				delKeys = append(delKeys, key)
				mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer s3Srv.Close()

		svc, _, userID := openTestMediaServiceWithTimeouts(t, s3Srv.URL, TransferTimeouts{MaxItemStageTime: 3 * time.Second})
		if _, err := svc.StageFromURL(t.Context(), StageURLRequest{UserID: userID, SourceURL: upstream.URL + "/a.mp3"}); err != nil {
			t.Fatalf("expected 5xx retry success, got %v", err)
		}
		if upstreamHits.Load() != 1 || putHits.Load() != 2 || delHits.Load() != 1 {
			t.Fatalf("unexpected counts: upstream=%d put=%d del=%d", upstreamHits.Load(), putHits.Load(), delHits.Load())
		}
		mu.Lock()
		defer mu.Unlock()
		if putKeys[0] == putKeys[1] || delKeys[0] != putKeys[0] {
			t.Fatalf("expected distinct keys and cleanup of first key: puts=%v dels=%v", putKeys, delKeys)
		}
	})

	t.Run("4xx does not retry and hides response body", func(t *testing.T) {
		var putHits atomic.Int32
		s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPut:
				putHits.Add(1)
				http.Error(w, "TOP_SECRET_S3_403_REASON", http.StatusForbidden)
			case http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer s3Srv.Close()

		svc, _, userID := openTestMediaServiceWithTimeouts(t, s3Srv.URL, TransferTimeouts{MaxItemStageTime: 3 * time.Second})
		_, err := svc.StageBytes(t.Context(), StageBytesRequest{UserID: userID, Data: []byte("abc"), ContentType: "audio/mpeg"})
		var se *StageError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StageError, got %v", err)
		}
		if putHits.Load() != 1 || se.Attempts != 1 || se.HTTPStatus != http.StatusForbidden {
			t.Fatalf("unexpected 4xx StageError: puts=%d se=%+v", putHits.Load(), se)
		}
		if strings.Contains(err.Error(), "TOP_SECRET_S3_403_REASON") {
			t.Fatalf("StageError leaked S3 response body: %v", err)
		}
	})

	t.Run("double 5xx stops after 2 attempts", func(t *testing.T) {
		var putHits, delHits atomic.Int32
		s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPut:
				putHits.Add(1)
				w.WriteHeader(http.StatusBadGateway)
			case http.MethodDelete:
				delHits.Add(1)
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer s3Srv.Close()

		svc, _, userID := openTestMediaServiceWithTimeouts(t, s3Srv.URL, TransferTimeouts{MaxItemStageTime: 3 * time.Second})
		_, err := svc.StageBytes(t.Context(), StageBytesRequest{UserID: userID, Data: []byte("abc"), ContentType: "audio/mpeg"})
		var se *StageError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StageError, got %v", err)
		}
		if putHits.Load() != 2 || delHits.Load() != 2 || se.Attempts != 2 || se.HTTPStatus != http.StatusBadGateway {
			t.Fatalf("unexpected double 5xx result: puts=%d dels=%d se=%+v", putHits.Load(), delHits.Load(), se)
		}
	})

	t.Run("db_mark_ready failure never retries", func(t *testing.T) {
		var putHits atomic.Int32
		s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPut:
				putHits.Add(1)
				w.WriteHeader(http.StatusOK)
			case http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer s3Srv.Close()

		svc, st, userID := openTestMediaServiceWithTimeouts(t, s3Srv.URL, TransferTimeouts{MaxItemStageTime: 3 * time.Second})
		if _, err := st.SQLDB().ExecContext(t.Context(), `CREATE TRIGGER block_mark_ready BEFORE UPDATE OF status ON media_assets
			WHEN NEW.status='ready' BEGIN SELECT RAISE(ABORT, 'DB_SECRET_MSG'); END`); err != nil {
			t.Fatal(err)
		}
		_, err := svc.StageBytes(t.Context(), StageBytesRequest{UserID: userID, Data: []byte("abc"), ContentType: "audio/mpeg"})
		var se *StageError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StageError, got %v", err)
		}
		if putHits.Load() != 1 || se.Attempts != 1 || se.Phase != "db_mark_ready" || se.Category != "database" {
			t.Fatalf("unexpected db_mark_ready error: puts=%d se=%+v", putHits.Load(), se)
		}
		if strings.Contains(err.Error(), "DB_SECRET_MSG") {
			t.Fatalf("StageError leaked DB error message: %v", err)
		}
	})

	t.Run("parent timeout prevents retry", func(t *testing.T) {
		var putHits atomic.Int32
		s3Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodPut:
				putHits.Add(1)
				select {
				case <-r.Context().Done():
				case <-time.After(time.Second):
				}
			case http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			}
		}))
		defer s3Srv.Close()

		svc, _, userID := openTestMediaServiceWithTimeouts(t, s3Srv.URL, TransferTimeouts{
			MaxItemStageTime:    120 * time.Millisecond,
			UploadIdleTimeout:   500 * time.Millisecond,
			UploadCommitTimeout: 500 * time.Millisecond,
		})
		_, err := svc.StageBytes(t.Context(), StageBytesRequest{UserID: userID, Data: []byte("abc"), ContentType: "audio/mpeg"})
		var se *StageError
		if !errors.As(err, &se) {
			t.Fatalf("expected *StageError, got %v", err)
		}
		if putHits.Load() != 1 || se.Attempts != 1 || se.Category != "timeout" {
			t.Fatalf("expected single attempt on parent timeout: puts=%d se=%+v", putHits.Load(), se)
		}
	})
}
