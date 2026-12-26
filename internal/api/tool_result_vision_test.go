package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestToolResultVisionStrictResponsesUpstream(t *testing.T) {
	const (
		modelID      = "vision-tool-model"
		upstreamName = "upstream-vision-tool"
		inPer1M      = int64(10_000_000) // 10 micro / token
		outPer1M     = int64(20_000_000) // 20 micro / token
		inTokens     = int64(100)
		outTokens    = int64(25)
		wantCost     = int64(100*10 + 25*20) // 1500 micro
	)

	cases := []struct {
		name      string
		endpoint  string
		stream    bool
		body      string
		wantCalls int
		wantImage int
	}{
		{
			name:     "anthropic_non_stream",
			endpoint: "/v1/messages",
			stream:   false,
			body: `{"model":"` + modelID + `","max_tokens":128,"stream":false,"messages":[` +
				`{"role":"user","content":"inspect both"},` +
				`{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"shot","input":{}},{"type":"tool_use","id":"call_2","name":"shot","input":{}}]},` +
				`{"role":"user","content":[` +
				`{"type":"image","source":{"type":"base64","media_type":"image/jpg","data":"YWJj"}},` +
				`{"type":"tool_result","tool_use_id":"call_1","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"ZGVm"}}]},` +
				`{"type":"tool_result","tool_use_id":"call_2","content":[{"type":"text","text":"caption"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"Z2hp"}}]}` +
				`]}` +
				`]}`,
			wantCalls: 2,
			wantImage: 3,
		},
		{
			name:     "anthropic_stream",
			endpoint: "/v1/messages",
			stream:   true,
			body: `{"model":"` + modelID + `","max_tokens":128,"stream":true,"messages":[` +
				`{"role":"user","content":"inspect shot"},` +
				`{"role":"assistant","content":[{"type":"tool_use","id":"call_1","name":"shot","input":{}}]},` +
				`{"role":"user","content":[{"type":"tool_result","tool_use_id":"call_1","content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}}]}]}` +
				`]}`,
			wantCalls: 1,
			wantImage: 1,
		},
		{
			name:     "openai_chat_non_stream",
			endpoint: "/v1/chat/completions",
			stream:   false,
			body: `{"model":"` + modelID + `","stream":false,"messages":[` +
				`{"role":"user","content":"inspect shot"},` +
				`{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"shot","arguments":"{}"}}]},` +
				`{"role":"tool","tool_call_id":"call_1","content":[{"type":"image_url","image_url":{"url":"data:image/jpg;base64,YWJj"}}]}` +
				`]}`,
			wantCalls: 1,
			wantImage: 1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv, st := openM1TestServer(t)
			user, key := p0aUser(t, srv)
			if _, err := st.UpsertModel(t.Context(), domain.Model{
				ID:               modelID,
				Modality:         domain.ModalityLLM,
				AccessMode:       domain.AccessPublic,
				RoutingStrategy:  domain.RoutingFailover,
				BillingMode:      domain.BillingPerToken,
				InputMicroPer1M:  inPer1M,
				OutputMicroPer1M: outPer1M,
				MinHoldMicro:     1_000,
				Enabled:          true,
			}); err != nil {
				t.Fatal(err)
			}

			var hits atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if r.URL.Path != "/v1/responses" {
					t.Errorf("unexpected upstream path: %s", r.URL.Path)
					http.Error(w, "bad path", http.StatusBadRequest)
					return
				}
				var payload struct {
					Input []map[string]any `json:"input"`
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Errorf("decode upstream body: %v", err)
					http.Error(w, "bad json", http.StatusBadRequest)
					return
				}
				// Strictly enforce function_call -> contiguous function_call_output (string output) -> hoisted user.
				fcCount, fcoCount, imgCount := 0, 0, 0
				inFC, inFCO, doneFCO := false, false, false
				for _, item := range payload.Input {
					typ, _ := item["type"].(string)
					role, _ := item["role"].(string)
					switch {
					case typ == "function_call":
						fcCount++
						inFC = true
					case typ == "function_call_output":
						if !inFC && !inFCO {
							t.Errorf("function_call_output appeared without preceding function_call: %+v", payload.Input)
							http.Error(w, "misplaced output", http.StatusBadRequest)
							return
						}
						if doneFCO {
							t.Errorf("user message interrupted function_call_output batch: %+v", payload.Input)
							http.Error(w, "interrupted batch", http.StatusBadRequest)
							return
						}
						if _, isStr := item["output"].(string); !isStr {
							t.Errorf("function_call_output.output must be string, got %T: %+v", item["output"], item)
							http.Error(w, "non-string output", http.StatusBadRequest)
							return
						}
						inFC, inFCO = false, true
						fcoCount++
					case role == "user":
						if inFC {
							t.Errorf("user message inserted between function_call and function_call_output: %+v", payload.Input)
							http.Error(w, "user between call and output", http.StatusBadRequest)
							return
						}
						if inFCO {
							doneFCO = true
						}
						if blocks, ok := item["content"].([]any); ok {
							for _, rawBlk := range blocks {
								blk, _ := rawBlk.(map[string]any)
								if blk["type"] == "input_image" {
									imgCount++
								}
							}
						}
					}
				}
				if fcCount != tc.wantCalls || fcoCount != tc.wantCalls || imgCount != tc.wantImage {
					t.Errorf("got fc=%d fco=%d img=%d, want fc=%d fco=%d img=%d", fcCount, fcoCount, imgCount, tc.wantCalls, tc.wantCalls, tc.wantImage)
					http.Error(w, "mismatch", http.StatusBadRequest)
					return
				}

				resp := map[string]any{
					"id":     "resp_vision_ok",
					"object": "response",
					"status": "completed",
					"model":  upstreamName,
					"output": []any{map[string]any{
						"type": "message", "id": "msg_1", "role": "assistant", "status": "completed",
						"content": []any{map[string]any{"type": "output_text", "text": "saw image"}},
					}},
					"usage": map[string]any{"input_tokens": inTokens, "output_tokens": outTokens},
				}
				if !tc.stream {
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(resp)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				delta, _ := json.Marshal(map[string]any{"type": "response.output_text.delta", "delta": "saw image"})
				done, _ := json.Marshal(map[string]any{"type": "response.completed", "response": resp})
				fmt.Fprintf(w, "event: response.output_text.delta\ndata: %s\n\nevent: response.completed\ndata: %s\n\n", delta, done)
			}))
			defer upstream.Close()

			p0aProvider(t, st, domain.Provider{
				Name:         "strict-responses",
				ProtocolType: domain.ProtocolOpenAIResponses,
				BaseURL:      upstream.URL,
			}, modelID, upstreamName, 10)

			gateway := httptest.NewServer(srv)
			defer gateway.Close()

			before, err := st.GetUserByID(t.Context(), user.ID)
			if err != nil {
				t.Fatal(err)
			}

			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, gateway.URL+tc.endpoint, bytes.NewBufferString(tc.body))
			if err != nil {
				t.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Content-Type", "application/json")
			res, err := gateway.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := io.ReadAll(res.Body)
			res.Body.Close()
			if err != nil || res.StatusCode != http.StatusOK {
				t.Fatalf("status=%d body=%s err=%v", res.StatusCode, raw, err)
			}
			if !strings.Contains(string(raw), "saw image") {
				t.Fatalf("missing assistant reply in %s", raw)
			}
			if hits.Load() != 1 {
				t.Fatalf("upstream hits=%d, want 1", hits.Load())
			}

			after, err := st.GetUserByID(t.Context(), user.ID)
			if err != nil {
				t.Fatal(err)
			}
			if spent := before.BalanceMicro - after.BalanceMicro; spent != wantCost {
				t.Fatalf("settled cost=%d micro, want %d micro (before=%d after=%d)", spent, wantCost, before.BalanceMicro, after.BalanceMicro)
			}
		})
	}
}
