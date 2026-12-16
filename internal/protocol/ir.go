package protocol

import (
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/ledger"
)

// Usage stores normalized, non-overlapping billable token counts across all 4 protocols.
// Invariant: InputTokens excludes CachedInputTokens; OutputTokens excludes ReasoningTokens.
type Usage struct {
	InputTokens       int64
	OutputTokens      int64
	CachedInputTokens int64
	CacheWriteTokens  int64
	ReasoningTokens   int64
	Observed          bool
}

// Merge overlays non-zero fields from newer SSE frames (required for Anthropic message_start + message_delta).
func (u *Usage) Merge(other Usage) {
	if !other.Observed {
		return
	}
	u.Observed = true
	if other.InputTokens > 0 {
		u.InputTokens = other.InputTokens
	}
	if other.OutputTokens > 0 {
		u.OutputTokens = other.OutputTokens
	}
	if other.CachedInputTokens > 0 {
		u.CachedInputTokens = other.CachedInputTokens
	}
	if other.CacheWriteTokens > 0 {
		u.CacheWriteTokens = other.CacheWriteTokens
	}
	if other.ReasoningTokens > 0 {
		u.ReasoningTokens = other.ReasoningTokens
	}
}

// CanonicalPart represents a single content block inside a message.
type CanonicalPart struct {
	Type        string // "text", "thinking", "tool_call", "tool_result"
	Text        string
	Signature   string
	ToolCallID  string
	ToolName    string
	Arguments   string
	ToolIsError bool
}

// CanonicalMessage represents a role-attributed turn in Canonical IR.
type CanonicalMessage struct {
	Role  string // "system", "user", "assistant", "tool"
	Parts []CanonicalPart
}

// CanonicalTool represents a callable function declaration.
type CanonicalTool struct {
	Name        string
	Description string
	Parameters  any
}

// CanonicalRequest is the normalized multi-protocol inference request.
type CanonicalRequest struct {
	Model          string
	Stream         bool
	System         string
	Messages       []CanonicalMessage
	Tools          []CanonicalTool
	MaxTokens      int64
	Temperature    *float64
	TopP           *float64
	PromptCacheKey string
	MetadataUserID string
	RawBodyMap     map[string]any
	SourceProtocol domain.ProtocolType
}

// CanonicalResponse is the normalized non-streaming response.
type CanonicalResponse struct {
	ID         string
	Model      string
	Parts      []CanonicalPart
	StopReason string // "stop", "length", "tool_calls"
	Usage      Usage
}

// ToolCallState tracks incremental tool_calls fragments indexed by tool slot.
type ToolCallState struct {
	Index     int
	ID        string
	Name      string
	Arguments string
}

// EventKind enumerates canonical streaming events emitted by the SSE state machine.
type EventKind string

const (
	EventMessageStart      EventKind = "message_start"
	EventTextDelta         EventKind = "text_delta"
	EventThinkingDelta     EventKind = "thinking_delta"
	EventThinkingSignature EventKind = "thinking_signature"
	EventToolCallDelta     EventKind = "tool_call_delta"
	EventUsage             EventKind = "usage"
	EventFinish            EventKind = "finish"
)

// CanonicalEvent is one deterministic incremental delta in the streaming state machine.
type CanonicalEvent struct {
	Kind       EventKind
	ID         string
	Model      string
	Text       string
	Signature  string
	ToolIndex  int
	ToolID     string
	ToolName   string
	ToolArgs   string
	StopReason string
	Usage      Usage
}

// FinalizeUsage reconciles observed upstream usage against deterministic emitted output fallback
// (covering missing trailing usage frames and mid-stream client disconnects).
func FinalizeUsage(observed Usage, estimatedInput int64, emittedText, emittedThinking, emittedToolArgs string) Usage {
	out := observed
	if !out.Observed || (out.InputTokens == 0 && out.CachedInputTokens == 0 && estimatedInput > 0) {
		out.InputTokens = estimatedInput
	}
	if !out.Observed || (out.OutputTokens == 0 && (emittedText != "" || emittedToolArgs != "")) {
		out.OutputTokens = ledger.EstimateTextTokens(emittedText + emittedToolArgs)
	}
	if (!out.Observed || out.ReasoningTokens == 0) && emittedThinking != "" {
		out.ReasoningTokens = ledger.EstimateTextTokens(emittedThinking)
	}
	return out
}
