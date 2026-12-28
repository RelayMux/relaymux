package protocol

import "github.com/RelayMux/relaymux/internal/domain"

// CanonicalPart represents a single content block inside a message.
type CanonicalPart struct {
	Type        string // "text", "image", "thinking", "tool_call", "tool_result"
	Text        string
	ImageURL    string
	ImageBase64 string
	ImageFileID string
	MediaType   string
	Detail      string
	Signature   string
	ToolCallID  string
	ToolName    string
	Arguments   string
	ToolIsError bool
	ToolImages  []CanonicalPart // only populated when Type == "tool_result"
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

// ReasoningConfig holds normalized cross-protocol thinking / reasoning controls.
type ReasoningConfig struct {
	Mode         string // "", "enabled", "disabled", "adaptive"
	Effort       string // "", "low", "medium", "high"
	BudgetTokens int64
}

// CanonicalRequest is the normalized multi-protocol inference request.
type CanonicalRequest struct {
	session                OutboundSession
	Model                  string
	Stream                 bool
	System                 string
	Messages               []CanonicalMessage
	Tools                  []CanonicalTool
	MaxTokens              int64
	Temperature            *float64
	TopP                   *float64
	Reasoning              *ReasoningConfig
	ModelSupportsReasoning bool
	ForceDisableReasoning  bool
	PromptCacheKey         string
	MetadataUserID         string
	RawBodyMap             map[string]any
	SourceProtocol         domain.ProtocolType
	Embedding              *EmbeddingRequest
}

// CanonicalResponse is the normalized non-streaming response.
type CanonicalResponse struct {
	ID         string
	Model      string
	Parts      []CanonicalPart
	StopReason string // "stop", "length", "tool_calls"
	Failed     bool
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
	Kind             EventKind
	ID               string
	Model            string
	Text             string
	Signature        string
	ToolIndex        int
	ToolID           string
	ToolName         string
	ToolArgs         string
	ToolArgsComplete bool
	StopReason       string
	Usage            Usage
}
