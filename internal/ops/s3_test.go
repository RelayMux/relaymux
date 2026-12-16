package ops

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
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

func TestS3ClientSigV4PutGetDelete(t *testing.T) {
	const (
		accessKey = "AKIA_TEST_KEY"
		secretKey = "SECRET_TEST_KEY_12345"
		region    = "auto"
		bucket    = "relaymux-media"
	)

	var (
		mu      sync.Mutex
		objects = map[string][]byte{}
		ctypes  = map[string]string{}
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		sum := sha256.Sum256(raw)
		payloadHash := hex.EncodeToString(sum[:])

		amzDate := r.Header.Get("X-Amz-Date")
		if len(amzDate) < 8 || r.Header.Get("X-Amz-Content-Sha256") != payloadHash {
			http.Error(w, "missing or mismatched sigv4 headers", http.StatusForbidden)
			return
		}
		headers := map[string]string{
			"host":                 r.Host,
			"x-amz-content-sha256": payloadHash,
			"x-amz-date":           amzDate,
		}
		if ct := strings.TrimSpace(r.Header.Get("Content-Type")); ct != "" {
			headers["content-type"] = ct
		}
		expectedAuth := BuildSigV4Authorization(r.Method, r.URL, headers, payloadHash, accessKey, secretKey, region, "s3", amzDate, amzDate[:8])
		if r.Header.Get("Authorization") != expectedAuth {
			http.Error(w, "invalid sigv4 signature", http.StatusForbidden)
			return
		}

		prefix := "/" + bucket + "/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		key := strings.TrimPrefix(r.URL.Path, prefix)

		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			objects[key] = raw
			ctypes[key] = r.Header.Get("Content-Type")
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[key]
			if !ok {
				http.NotFound(w, r)
				return
			}
			if ct := ctypes[key]; ct != "" {
				w.Header().Set("Content-Type", ct)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			delete(objects, key)
			delete(ctypes, key)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	pool := egress.NewPool(egress.Options{SSRF: egress.SSRFPolicy{AllowLoopback: true}})
	client, err := NewS3Client(domain.S3Config{
		Enabled:         true,
		Endpoint:        srv.URL,
		Region:          region,
		Bucket:          bucket,
		Prefix:          "tenant-a",
		AccessKeyID:     accessKey,
		SecretAccessKey: secretKey,
		ForcePathStyle:  true,
	}, pool)
	if err != nil {
		t.Fatalf("NewS3Client: %v", err)
	}

	ctx := context.Background()
	key := client.BuildKey("assets/sample image.png")
	payload := []byte("fake-png-binary-content")
	sum := sha256.Sum256(payload)
	hexSum := hex.EncodeToString(sum[:])

	if err := client.PutObject(ctx, key, bytes.NewReader(payload), int64(len(payload)), "image/png", hexSum); err != nil {
		t.Fatalf("PutObject: %v", err)
	}

	stream, err := client.GetObject(ctx, key)
	if err != nil {
		t.Fatalf("GetObject: %v", err)
	}
	got, _ := io.ReadAll(stream.Body)
	_ = stream.Body.Close()
	if !bytes.Equal(got, payload) || stream.ContentType != "image/png" {
		t.Fatalf("unexpected GetObject result: len=%d ct=%q", len(got), stream.ContentType)
	}

	if err := client.DeleteObject(ctx, key); err != nil {
		t.Fatalf("DeleteObject: %v", err)
	}
	if _, err := client.GetObject(ctx, key); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestS3ClientBlocksPrivateEndpointByDefault(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client, err := NewS3Client(domain.S3Config{
		Enabled:         true,
		Endpoint:        srv.URL,
		Region:          "auto",
		Bucket:          "bucket",
		AccessKeyID:     "AKIA",
		SecretAccessKey: "SUPER_SECRET_SHOULD_NOT_LEAK",
		ForcePathStyle:  true,
	}, egress.NewPool(egress.Options{}))
	if err != nil {
		t.Fatalf("NewS3Client: %v", err)
	}
	err = client.PutObject(context.Background(), "k.bin", bytes.NewReader([]byte("x")), 1, "application/octet-stream", "")
	if err == nil {
		t.Fatal("expected SSRF-blocked error for loopback endpoint under default policy")
	}
	if strings.Contains(err.Error(), "SUPER_SECRET_SHOULD_NOT_LEAK") {
		t.Fatalf("S3 secret leaked in error: %v", err)
	}
}
