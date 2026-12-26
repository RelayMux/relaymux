package pricingsync

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

var (
	referenceDecimal = regexp.MustCompile(`^(?:0|[1-9][0-9]*)(?:\.[0-9]+)?(?:[eE][+-]?[0-9]{1,2})?$`)
	referenceModel   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,239}$`)
	openAIThreshold  = regexp.MustCompile(`(?m)^.*\*\*Long\*\*.*\*\*Short\*\*.*up to ([0-9,]+) input tokens, including cached input\.[ \t]+Above ([0-9,]+) input tokens, .* apply to all input and output tokens .*$`)
	openAIUnits      = regexp.MustCompile(`(?m)^[ \t]*Prices per 1M tokens\.\s+Standard\s*\z`)
	openAILabeledID  = regexp.MustCompile(`^([a-z0-9][a-z0-9.-]+) \(<([0-9]+)K context length\)$`)
)

const (
	openAIHeaderTiered = "| Model | Short context input | Short context output | Short context cached input | Short context 30m write | Short context 12h write | Long context input | Long context output | Long context cached input | Long context 30m write | Long context 12h write |"
	openAIHeaderFlat   = "| Model | Input | Output | Cached input |"
)

func parseOpenAIStandard(raw []byte) ([]domain.ReferencePrice, error) {
	doc := strings.ReplaceAll(string(raw), "\r\n", "\n")
	const heading = "\n### Standard pricing data\n"
	prefix, body, ok := strings.Cut(doc, heading)
	threshold := openAIThreshold.FindStringSubmatch(prefix)
	if !ok || strings.Contains(body, heading) || !openAIUnits.MatchString(prefix) || len(threshold) != 3 || threshold[1] != threshold[2] {
		return nil, fmt.Errorf("OpenAI standard pricing heading, units or context rule changed")
	}
	limit, err := strconv.ParseInt(strings.ReplaceAll(threshold[1], ",", ""), 10, 64)
	if err != nil || limit < 1 || limit > 100_000_000 {
		return nil, fmt.Errorf("invalid OpenAI context threshold")
	}
	lines := strings.Split(strings.TrimLeft(body, "\n"), "\n")
	if len(lines) < 7 || strings.TrimSpace(lines[0]) != openAIHeaderTiered {
		return nil, fmt.Errorf("missing OpenAI short/long pricing table")
	}
	tiered, remaining, err := readOpenAIReferenceTable(lines[1:], 5, limit)
	if err != nil {
		return nil, err
	}
	if len(remaining) == 0 || strings.TrimSpace(remaining[0]) != openAIHeaderFlat {
		return nil, fmt.Errorf("missing OpenAI standard flat pricing table")
	}
	flat, remaining, err := readOpenAIReferenceTable(remaining[1:], 3, 0)
	if err != nil {
		return nil, err
	}
	if len(remaining) == 0 || !strings.HasPrefix(strings.TrimSpace(remaining[0]), "<a id=") {
		return nil, fmt.Errorf("OpenAI standard pricing section is incomplete or has unknown tables")
	}
	tieredIDs := make(map[string]struct{}, len(tiered)/10)
	for _, row := range tiered {
		tieredIDs[row.Model] = struct{}{}
	}
	for _, row := range flat {
		if _, ambiguous := tieredIDs[row.Model]; ambiguous {
			return nil, fmt.Errorf("OpenAI billing model has both flat and tiered standard rates")
		}
	}
	return append(tiered, flat...), nil
}

type openAIReferenceColumn struct {
	meter   string
	minutes int64
}

var openAIReferenceColumns = []openAIReferenceColumn{{"input_tokens", 0}, {"output_tokens", 0}, {"cache_read_tokens", 0}, {"cache_write_tokens", 30}, {"cache_write_tokens", 720}}

func readOpenAIReferenceTable(lines []string, columns int, limit int64) ([]domain.ReferencePrice, []string, error) {
	width := columns + 1
	if limit != 0 {
		width += columns
	}
	if len(lines) < 2 || strings.TrimSpace(lines[0]) != "|"+strings.Repeat(" --- |", width) {
		return nil, nil, fmt.Errorf("malformed OpenAI pricing separator")
	}
	prices := []domain.ReferencePrice{}
	for i, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "|") || line == openAIHeaderFlat && limit != 0 {
			if len(prices) == 0 {
				break
			}
			return prices, lines[i+1:], nil
		}
		if !strings.HasSuffix(line, "|") || len(prices) > 4000 {
			return nil, nil, fmt.Errorf("malformed or oversized OpenAI pricing table")
		}
		cells := strings.Split(line[1:len(line)-1], "|")
		if len(cells) != width {
			return nil, nil, fmt.Errorf("unexpected OpenAI pricing column count")
		}
		model, label := strings.TrimSpace(cells[0]), ""
		if match := openAILabeledID.FindStringSubmatch(model); len(match) == 3 {
			if limit == 0 || limit%1000 != 0 || match[2] != strconv.FormatInt(limit/1000, 10) {
				return nil, nil, fmt.Errorf("OpenAI billing model label disagrees with the context threshold")
			}
			model, label = match[1], model
		}
		if !referenceModel.MatchString(model) || strings.ContainsAny(model, ":/") {
			return nil, nil, fmt.Errorf("invalid OpenAI billing model identifier")
		}
		for j, cell := range cells[1:] {
			column := openAIReferenceColumns[j%columns]
			key := domain.ReferenceKey{Vendor: "openai", Model: model, Region: "global", ServiceTier: "standard",
				Modality: "text", Meter: column.meter, Retention: column.minutes, Unit: "token", Currency: domain.USD}
			if limit != 0 {
				key.Context, key.ContextLimit = "short", limit
				if j >= columns {
					key.Context = "long"
				}
			}
			p := domain.ReferencePrice{ReferenceKey: key, SourceLabel: label, Raw: strings.TrimSpace(cell), State: "not_applicable"}
			if p.Raw != "-" || j%columns < 2 {
				amount, ok := strings.CutPrefix(p.Raw, "$")
				if !ok || strings.ContainsAny(amount, "eE") {
					return nil, nil, fmt.Errorf("unexpected USD rate for OpenAI pricing row %d", i+1)
				}
				p.PriceMicro, p.Basis, ok = referenceAmount(amount, domain.TokensPer1M)
				if !ok {
					return nil, nil, fmt.Errorf("unrepresentable OpenAI rate in pricing row %d", i+1)
				}
				p.State = "priced"
			}
			prices = append(prices, p)
		}
	}
	return nil, nil, fmt.Errorf("empty or truncated OpenAI pricing table")
}

// Preserve integral micro amounts per original basis when possible. Increase
// the basis only when fractional micro amounts require more precision.
func referenceAmount(s string, basis int64) (int64, int64, bool) {
	if basis <= 0 || len(s) > 48 || !referenceDecimal.MatchString(s) {
		return 0, 0, false
	}
	rate, ok := new(big.Rat).SetString(s)
	if !ok {
		return 0, 0, false
	}
	rate.Mul(rate, big.NewRat(domain.MicroScale, 1))
	scaledBasis := new(big.Int).Mul(big.NewInt(basis), rate.Denom())
	if !rate.Num().IsInt64() || !scaledBasis.IsInt64() {
		return 0, 0, false
	}
	return rate.Num().Int64(), scaledBasis.Int64(), true
}

type liteLLMReference struct {
	Vendor     string          `json:"litellm_provider"`
	Mode       string          `json:"mode"`
	Input      json.RawMessage `json:"input_cost_per_token"`
	Output     json.RawMessage `json:"output_cost_per_token"`
	Cache      json.RawMessage `json:"cache_read_input_token_cost"`
	CacheWrite json.RawMessage `json:"cache_creation_input_token_cost"`
}

func parseLiteLLMDiscovery(raw []byte) ([]domain.ReferencePrice, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return nil, fmt.Errorf("LiteLLM discovery root must be an object")
	}
	prices := []domain.ReferencePrice{}
	seen := map[string]struct{}{}
	for dec.More() {
		token, err := dec.Token()
		id, ok := token.(string)
		if err != nil || !ok || len(seen) >= 20000 {
			return nil, fmt.Errorf("invalid or oversized LiteLLM model index")
		}
		if _, duplicate := seen[id]; duplicate {
			return nil, fmt.Errorf("duplicate model in LiteLLM discovery index")
		}
		seen[id] = struct{}{}
		var row liteLLMReference
		if id == "sample_spec" {
			var sample json.RawMessage
			if err := dec.Decode(&sample); err != nil {
				return nil, fmt.Errorf("invalid LiteLLM discovery schema example")
			}
			continue
		}
		if err := dec.Decode(&row); err != nil {
			return nil, fmt.Errorf("invalid LiteLLM discovery row")
		}
		if referenceModel.MatchString(id) && referenceModel.MatchString(row.Vendor) && referenceModel.MatchString(row.Mode) {
			prices = appendLiteLLMReference(prices, id, row)
		}
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') || dec.Decode(new(any)) != io.EOF || len(prices) == 0 {
		return nil, fmt.Errorf("empty or truncated LiteLLM discovery index")
	}
	return prices, nil
}

func appendLiteLLMReference(prices []domain.ReferencePrice, id string, row liteLLMReference) []domain.ReferencePrice {
	key := domain.ReferenceKey{
		Vendor:      row.Vendor,
		Model:       id,
		Region:      "global",
		ServiceTier: "standard",
		Modality:    row.Mode,
		Currency:    domain.USD,
	}
	initial := len(prices)
	fields := []struct {
		meter string
		raw   json.RawMessage
	}{
		{meter: "input_tokens", raw: row.Input},
		{meter: "output_tokens", raw: row.Output},
		{meter: "cache_read_tokens", raw: row.Cache},
		{meter: "cache_write_tokens", raw: row.CacheWrite},
	}
	for _, field := range fields {
		trimmed := string(bytes.TrimSpace(field.raw))
		if trimmed == "" || trimmed == "null" {
			continue
		}
		key.Meter, key.Unit = field.meter, "token"
		p := domain.ReferencePrice{ReferenceKey: key, State: "unsupported"}
		if len(trimmed) <= 48 {
			p.Raw = trimmed
			if referenceDecimal.MatchString(trimmed) {
				if amount, basis, ok := referenceAmount(trimmed, 1); ok {
					p.PriceMicro, p.Basis, p.State = amount, basis, "priced"
				}
			}
		}
		prices = append(prices, p)
	}
	if len(prices) == initial {
		key.Meter = "model"
		prices = append(prices, domain.ReferencePrice{ReferenceKey: key, State: "missing"})
	}
	return prices
}
