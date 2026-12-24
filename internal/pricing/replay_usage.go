package pricing

import (
	"encoding/json"
	"regexp"

	"github.com/RelayMux/relaymux/internal/domain"
)

type ReplayUsage struct {
	Quantities Quantities `json:"quantities"`
	Options    Options    `json:"options,omitempty"`
}

var replayOptionPattern = regexp.MustCompile(`(?i)^(?:[0-9]{1,5}(?:x|:)[0-9]{1,5}|[0-9]{1,4}[kp]|auto|default|standard|low|medium|high|hd|flex|priority|batch|fast|turbo|pro|normal|square|portrait|landscape)$`)

// EncodeReplayUsage only stores quantities and normalized public billing
// dimensions. Request payloads, prompts, and routing hints never enter it.
func EncodeReplayUsage(q Quantities, opts Options) (json.RawMessage, error) {
	sample := ReplayUsage{Quantities: q, Options: Options{}}
	for _, key := range requestOptionKeys {
		if value := opts[key]; replayOptionPattern.MatchString(value) {
			sample.Options[key] = value
		}
	}
	return json.Marshal(sample)
}

func HistoricalReplayUsage(row domain.UsageRecord) (ReplayUsage, bool) {
	if len(row.ReplayUsage) > 0 {
		var sample ReplayUsage
		err := decodeSpec(string(row.ReplayUsage), &sample)
		return sample, err == nil && len(sample.Quantities) > 0
	}
	switch row.Protocol {
	case domain.ProtocolOpenAIChat, domain.ProtocolOpenAIResponses, domain.ProtocolAnthropic, domain.ProtocolGemini:
		return ReplayUsage{Quantities: Quantities{
			Input: row.InputTokens, Output: row.OutputTokens, Cached: row.CachedInputTokens, Written: row.CacheWriteTokens,
			Reasoning: row.ReasoningTokens, Calls: 1,
		}}, true
	default:
		return ReplayUsage{}, false
	}
}
