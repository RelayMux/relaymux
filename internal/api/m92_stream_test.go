package api

import (
	"bufio"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestM92LiveGatewayDeltaBeforeCompletion(t *testing.T) {
	srv, st := openM1TestServer(t)
	ack := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+`{"id":"chatcmpl-x","object":"chat.completion.chunk","model":"private-text","choices":[{"index":0,"delta":{"role":"assistant","content":"early"},"finish_reason":null}]}`+"\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-ack:
		case <-time.After(5 * time.Second):
			t.Error("content buffered until end")
			return
		}
		io.WriteString(w, "data: "+`{"id":"chatcmpl-x","object":"chat.completion.chunk","model":"private-text","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":1,"total_tokens":5}}`+"\n\ndata: [DONE]\n\n")
	}))
	defer upstream.Close()
	key := seedSingleRouteCustomer(t, srv, st, upstream.URL, "text", "private-text")
	gateway := httptest.NewServer(srv)
	defer gateway.Close()
	req, err := http.NewRequestWithContext(t.Context(), "POST", gateway.URL+"/v1/chat/completions", strings.NewReader(`{"model":"text","messages":[{"role":"user","content":"hi"}],"stream":true}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	res, err := gateway.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	scanner := bufio.NewScanner(res.Body)
	early, done := false, false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "private-text") {
			t.Fatal("upstream leaked")
		}
		if !early && strings.Contains(line, "early") {
			early = true
			close(ack)
		}
		if strings.Contains(line, "[DONE]") {
			done = true
		}
	}
	if !early || !done || scanner.Err() != nil {
		t.Fatal(res.Status, early, done, scanner.Err())
	}
	usage, err := st.ListUsageRecords(t.Context(), mustUserIDForKey(t, srv, key), 10)
	if err != nil || len(usage) != 1 || usage[0].OutputTokens != 1 {
		t.Fatal(usage, err)
	}
}
