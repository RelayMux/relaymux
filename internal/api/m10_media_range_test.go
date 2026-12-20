package api

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/media"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestM10SignedMediaByteRanges(t *testing.T) {
	const data = "0123456789"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PUT" {
			_, _ = io.Copy(io.Discard, r.Body)
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		http.ServeContent(w, r, "private.mp4", time.Time{}, bytes.NewReader([]byte(data)))
	}))
	defer upstream.Close()
	srv, st := openM1TestServer(t)
	ctx := t.Context()
	u, err := st.CreateUser(ctx, domain.User{Email: "m10-media@example.test", Role: domain.RoleUser, PasswordHash: "fixture", Status: "active"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveMediaS3Settings(ctx, domain.Actor{UserID: "admin"}, domain.S3Config{
		Enabled: true, Endpoint: upstream.URL, Bucket: "private-bucket", Region: "auto",
		AccessKeyID: "test-key", SecretAccessKey: "test-secret", ForcePathStyle: true,
	}, false); err != nil {
		t.Fatal(err)
	}
	key, token, err := srv.AuthService().CreateAPIKey(ctx, u.ID, "fixture", []string{"*"}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AdjustUserBalance(ctx, u.ID, 500_000, "topup", "fixture", "video-test"); err != nil {
		t.Fatal(err)
	}
	p, err := st.CreateProvider(ctx, domain.Provider{Name: "video", BaseURL: "https://provider.example.test", ProtocolType: domain.ProtocolOpenAIChat, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	m, err := st.UpsertModel(ctx, domain.Model{ID: "range-video", Modality: domain.ModalityVideo, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	route, err := st.CreateRoute(ctx, domain.ModelRoute{ModelID: m.ID, ProviderID: p.ID, UpstreamModel: "video", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	task, _, err := st.AdmitAsyncTask(ctx, store.AdmitTaskRequest{
		Task: domain.AsyncTask{UserID: u.ID, APIKeyID: key.ID, ModelID: m.ID, ProviderID: p.ID, RouteID: route.ID,
			Endpoint: "/v1/videos", Modality: domain.ModalityVideo, TimeoutAt: time.Now().Add(time.Minute)},
		Hold: store.HoldRequest{RequestID: "range-fixture", UserID: u.ID, APIKeyID: key.ID, ModelID: m.ID, HoldMicro: 1000, ForceWallet: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	staged, err := srv.media.StageBytes(ctx, media.StageBytesRequest{TaskID: task.ID, UserID: u.ID, ContentType: "video/mp4", Data: []byte(data)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SQLDB().ExecContext(ctx, "UPDATE async_tasks SET status='completed', result_json=? WHERE id=?",
		fmt.Sprintf(`{"video":{"asset_id":%q}}`, staged.Asset.ID), task.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{staged.SignedPath, "/v1/videos/" + task.ID + "/content"} {
		for _, tt := range []struct {
			method, rangeHeader, contentRange, body string
			status                                  int
		}{
			{"GET", "", "", data, 200},
			{"GET", "bytes=2-5", "bytes 2-5/10", "2345", 206},
			{"GET", "bytes=8-", "bytes 8-9/10", "89", 206},
			{"GET", "bytes=-3", "bytes 7-9/10", "789", 206},
			{"HEAD", "bytes=2-5", "bytes 2-5/10", "", 206},
			{"HEAD", "bytes=100-", "bytes */10", "", 416},
			{"GET", "bytes=10-11", "bytes */10", "", 416},
			{"GET", "bytes=4-2", "bytes */10", "", 416},
			{"GET", "bytes=0-1,3-4", "bytes */10", "", 416},
		} {
			req := httptest.NewRequest(tt.method, path, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			if tt.rangeHeader != "" {
				req.Header.Set("Range", tt.rangeHeader)
			}
			w := httptest.NewRecorder()
			srv.ServeHTTP(w, req)
			if w.Code != tt.status || w.Header().Get("Accept-Ranges") != "bytes" || w.Header().Get("Content-Range") != tt.contentRange ||
				((tt.status != 416 || tt.method == "HEAD") && w.Body.String() != tt.body) {
				t.Errorf("%s %s %q: HTTP %d headers %v body %q", path, tt.method, tt.rangeHeader, w.Code, w.Header(), w.Body)
			}
		}
	}
	bad := httptest.NewRequest("GET", staged.SignedPath+"tampered", nil)
	bad.Header.Set("Range", "bytes=1000-")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, bad)
	if w.Code != 403 || w.Header().Get("Content-Range") != "" {
		t.Fatalf("unsigned caller received range metadata: %d %v", w.Code, w.Header())
	}
}
