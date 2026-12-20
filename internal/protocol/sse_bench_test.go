package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

const benchSSEFrame = `{"model":"public-model","id":"msg","choices":[{"index":0,"delta":{"content":"sample"}}]}`

func BenchmarkRelayStreamSameProtocol(b *testing.B) {
	input := strings.Repeat("data: "+benchSSEFrame+"\n\n", 32) + "data: [DONE]\n\n"
	now := time.Now()
	b.ReportAllocs()
	for b.Loop() {
		if _, err := RelayStream(context.Background(), io.Discard, nil, strings.NewReader(input),
			domain.ProtocolOpenAIChat, domain.ProtocolOpenAIChat, "public-model", now); err != nil {
			b.Fatal(err)
		}
	}
}

// Both frame cases use the same event decoder. The legacy case reproduces the
// previous second JSON parse, rewrite of an already-matching model, and per-frame buffer.
func BenchmarkRelayStreamSameProtocolFrame(b *testing.B) {
	b.Run("LegacyDoubleParse", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			var eventsObject, rewriteObject map[string]any
			if err := json.Unmarshal([]byte(benchSSEFrame), &eventsObject); err != nil {
				b.Fatal(err)
			}
			_ = parseUpstreamSSEObject(domain.ProtocolOpenAIChat, "", eventsObject)
			if err := json.Unmarshal([]byte(benchSSEFrame), &rewriteObject); err != nil {
				b.Fatal(err)
			}
			rewriteObject["model"] = "public-model"
			data, err := json.Marshal(rewriteObject)
			if err != nil {
				b.Fatal(err)
			}
			var buf bytes.Buffer
			writeSSEFrame(&buf, "", string(data))
			_, _ = io.Discard.Write(buf.Bytes())
		}
	})
	b.Run("SinglePass", func(b *testing.B) {
		b.ReportAllocs()
		var buf bytes.Buffer
		for b.Loop() {
			var obj map[string]any
			if err := json.Unmarshal([]byte(benchSSEFrame), &obj); err != nil {
				b.Fatal(err)
			}
			_ = parseUpstreamSSEObject(domain.ProtocolOpenAIChat, "", obj)
			writeSSEFrame(&buf, "", restoreModelInSSEObject(benchSSEFrame, obj, "public-model"))
			_, _ = io.Discard.Write(buf.Bytes())
		}
	})
}
