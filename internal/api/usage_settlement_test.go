package api

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestMessagesReportedZeroSettlement(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		write, output, expected int64
	}{
		{"cache_write_only", 5000, 20, 10020},
		{"explicit_zero", 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			srv, st := openM1TestServer(t)
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if err := json.NewEncoder(w).Encode(map[string]any{
					"id": "m", "type": "message", "role": "assistant", "model": "source", "content": []any{}, "stop_reason": "end_turn",
					"usage": map[string]int64{"input_tokens": 0, "cache_read_input_tokens": 0, "cache_creation_input_tokens": tc.write, "output_tokens": tc.output},
				}); err != nil {
					t.Error(err)
				}
			}))
			defer up.Close()
			p, err := st.CreateProvider(ctx, domain.Provider{Name: "local", ProtocolType: domain.ProtocolAnthropic, BaseURL: up.URL, APIKey: rand.Text(), Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			m, err := st.UpsertModel(ctx, domain.Model{ID: "local", Modality: domain.ModalityLLM, AccessMode: domain.AccessPublic, BillingMode: domain.BillingPerToken, InputMicroPer1M: 1000000, OutputMicroPer1M: 1000000, CacheWriteMicroPer1M: 2000000, MinHoldMicro: 1000, Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			_, err = st.CreateRoute(ctx, domain.ModelRoute{ModelID: m.ID, ProviderID: p.ID, UpstreamModel: "source", Priority: 10, Enabled: true})
			if err != nil {
				t.Fatal(err)
			}
			u, err := srv.AuthService().CreateUser(ctx, "local@example.test", rand.Text()+"A1!", domain.RoleUser, 10000000)
			if err != nil {
				t.Fatal(err)
			}
			_, key, err := srv.AuthService().CreateAPIKey(ctx, u.ID, "test", []string{"*"}, nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			local := httptest.NewServer(srv)
			defer local.Close()
			req, err := http.NewRequest(http.MethodPost, local.URL+"/v1/messages", strings.NewReader(`{"model":"local","max_tokens":64,"messages":[{"role":"user","content":"`+strings.Repeat("a", 17500)+`"}]}`))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("x-api-key", key)
			req.Header.Set("Content-Type", "application/json")
			res, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if _, err := io.Copy(io.Discard, res.Body); err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != 200 {
				t.Fatal(res.StatusCode)
			}
			after, err := st.GetUserByID(ctx, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := st.ListUsageRecords(ctx, u.ID, 5)
			if err != nil || len(rows) != 1 {
				t.Fatalf("records=%d err=%v", len(rows), err)
			}
			debit := u.BalanceMicro - after.BalanceMicro
			t.Logf("HTTP=%d in=%d written=%d usage=%d debited=%d held=%d expected=%d", res.StatusCode, rows[0].InputTokens, rows[0].CacheWriteTokens, rows[0].ChargeMicro, debit, after.HeldMicro, tc.expected)
			if rows[0].InputTokens != 0 || rows[0].CacheWriteTokens != tc.write || debit != tc.expected || rows[0].ChargeMicro != tc.expected || after.HeldMicro != 0 {
				t.Error("mismatched settlement")
			}
		})
	}
}
