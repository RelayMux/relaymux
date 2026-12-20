package protocol

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/ledger"
)

const maxEmbeddingInputs = 2048

type EmbeddingRequest struct {
	Operation domain.OutboundOperation
	format    string
	items     []embeddingInput
}

type embeddingInput struct {
	text       []string
	tokens     int
	dimensions int
	native     map[string]any
}

func DecodeEmbeddingRequest(raw []byte, model string, op domain.OutboundOperation) (CanonicalRequest, error) {
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !json.Valid(raw) || dec.Decode(&obj) != nil || obj == nil {
		return CanonicalRequest{}, invalidEmbedding("expected JSON object")
	}
	req := CanonicalRequest{Model: strings.TrimSpace(model), RawBodyMap: obj, Embedding: &EmbeddingRequest{Operation: op}}
	var err error
	if op == domain.OpEmbeddings {
		req.Model = strings.TrimSpace(strField(obj["model"]))
		req.SourceProtocol = domain.ProtocolOpenAIChat
		req.Embedding.format = strField(obj["encoding_format"])
		if v, ok := obj["encoding_format"]; ok && v != "float" && v != "base64" {
			return CanonicalRequest{}, invalidEmbedding("encoding_format must be float or base64")
		}
		req.Embedding.items, err = decodeOpenAIEmbeddingInput(obj)
	} else {
		req.SourceProtocol = domain.ProtocolGemini
		req.Embedding.items, err = decodeGeminiEmbeddingInput(obj, req.Model, op)
	}
	if err != nil {
		return CanonicalRequest{}, err
	}
	for _, item := range req.Embedding.items {
		var parts []CanonicalPart
		for _, txt := range item.text {
			parts = append(parts, CanonicalPart{Type: "text", Text: txt})
		}
		req.Messages = append(req.Messages, CanonicalMessage{Role: "user", Parts: parts})
	}
	return req, nil
}

func invalidEmbedding(reason string) error {
	return fmt.Errorf("%w: %s", domain.ErrInvalidConfig, reason)
}

func decodeOpenAIEmbeddingInput(obj map[string]any) ([]embeddingInput, error) {
	dims, err := embeddingDimension(obj, "dimensions")
	if err != nil {
		return nil, err
	}
	var inputs []any
	switch v := obj["input"].(type) {
	case string:
		inputs = []any{v}
	case []any:
		inputs = v
		if len(v) > 0 {
			if _, ok := v[0].(json.Number); ok {
				inputs = []any{v}
			}
		}
	}
	if len(inputs) == 0 || len(inputs) > maxEmbeddingInputs {
		return nil, invalidEmbedding("invalid embedding input count")
	}
	_, isText := inputs[0].(string)
	items := make([]embeddingInput, 0, len(inputs))
	for _, value := range inputs {
		item := embeddingInput{dimensions: dims}
		switch v := value.(type) {
		case string:
			if !isText || v == "" {
				return nil, invalidEmbedding("expected non-empty strings or token arrays")
			}
			item.text = []string{v}
		case []any:
			if isText || len(v) == 0 || len(v) > maxEmbeddingInputs {
				return nil, invalidEmbedding("invalid embedding token array")
			}
			for _, raw := range v {
				n, ok := raw.(json.Number)
				if _, err := strconv.ParseUint(string(n), 10, 31); !ok || err != nil {
					return nil, invalidEmbedding("embedding token IDs must be non-negative integers")
				}
			}
			item.tokens = len(v)
		default:
			return nil, invalidEmbedding("expected non-empty strings or token arrays")
		}
		items = append(items, item)
	}
	return items, nil
}

func decodeGeminiEmbeddingInput(obj map[string]any, model string, op domain.OutboundOperation) ([]embeddingInput, error) {
	requests := []any{obj}
	if op == domain.OpBatchEmbed {
		requests, _ = obj["requests"].([]any)
	}
	if len(requests) == 0 || len(requests) > maxEmbeddingInputs {
		return nil, invalidEmbedding("invalid embedding input count")
	}
	items := make([]embeddingInput, 0, len(requests))
	for _, raw := range requests {
		m, _ := raw.(map[string]any)
		if wire, present := m["model"]; present && wire != model && wire != "models/"+model {
			return nil, invalidEmbedding("embedding model must match the path")
		}
		content, _ := m["content"].(map[string]any)
		parts, _ := content["parts"].([]any)
		if len(parts) == 0 {
			return nil, invalidEmbedding("embedding content requires text parts")
		}
		item := embeddingInput{native: m}
		for _, rawPart := range parts {
			p, _ := rawPart.(map[string]any)
			txt := strField(p["text"])
			if txt == "" || len(p) != 1 {
				return nil, fmt.Errorf("%w: embedding requires text-only content", domain.ErrUnsupportedProtocol)
			}
			item.text = append(item.text, txt)
		}
		dims, err := geminiEmbeddingDimension(m)
		if err != nil {
			return nil, err
		}
		for _, key := range []string{"embedContentConfig", "embed_content_config"} {
			if config, ok := m[key].(map[string]any); ok {
				nested, err := geminiEmbeddingDimension(config)
				if err != nil || (dims != 0 && nested != 0 && dims != nested) {
					return nil, invalidEmbedding("conflicting or invalid outputDimensionality")
				}
				dims = max(dims, nested)
			}
		}
		item.dimensions = dims
		items = append(items, item)
	}
	return items, nil
}

func geminiEmbeddingDimension(m map[string]any) (int, error) {
	camel, err := embeddingDimension(m, "outputDimensionality")
	if err != nil {
		return 0, err
	}
	snake, err := embeddingDimension(m, "output_dimensionality")
	if err != nil || (camel != 0 && snake != 0 && camel != snake) {
		return 0, invalidEmbedding("conflicting or invalid outputDimensionality")
	}
	return max(camel, snake), nil
}

func embeddingDimension(m map[string]any, key string) (int, error) {
	raw, present := m[key]
	if !present {
		return 0, nil
	}
	n, ok := raw.(json.Number)
	dim, err := strconv.Atoi(string(n))
	if !ok || err != nil || dim <= 0 {
		return 0, invalidEmbedding("embedding dimensions must be a positive integer")
	}
	return dim, nil
}

func (e *EmbeddingRequest) EstimateInputTokens() int64 {
	var total int64
	for _, item := range e.items {
		total += int64(item.tokens)
		for _, txt := range item.text {
			total += ledger.EstimateTextTokens(txt)
		}
	}
	return total
}

// EncodeEmbeddingUpstream builds the selected southbound action and body.
func EncodeEmbeddingUpstream(p domain.Provider, req CanonicalRequest, model string) ([]byte, string, http.Header, domain.OutboundOperation, error) {
	var body map[string]any
	op := domain.OpEmbeddings
	var err error
	model = p.OutboundProfile.DeploymentModel(model)
	switch {
	case p.OutboundProfile.CloudProvider == domain.CloudVertex:
		op = domain.OpVertexPredict
		body, err = vertexEmbeddingBody(req.Embedding.items[0])
	case p.ProtocolType == domain.ProtocolOpenAIChat || p.ProtocolType == domain.ProtocolOpenAIResponses:
		body, err = openAIEmbeddingBody(req, model)
		if p.OutboundProfile.AzureDeploymentMode() {
			delete(body, "model")
		}
	case p.ProtocolType == domain.ProtocolGemini:
		body, op, err = geminiEmbeddingBody(req.Embedding, model)
	default:
		err = fmt.Errorf("%w: upstream protocol does not support embeddings", domain.ErrUnsupportedProtocol)
	}
	if err != nil {
		return nil, "", nil, op, err
	}
	target, headers, err := buildOutboundEndpoint(p, model, op)
	if err != nil {
		return nil, "", nil, op, err
	}
	data, err := json.Marshal(body)
	return data, target, headers, op, err
}

func openAIEmbeddingBody(req CanonicalRequest, model string) (map[string]any, error) {
	if req.Embedding.Operation == domain.OpEmbeddings {
		m := cloneMap(req.RawBodyMap)
		m["model"] = model
		return m, nil
	}
	items := req.Embedding.items
	dims := items[0].dimensions
	input := make([]string, 0, len(items))
	for _, item := range items {
		if len(item.text) != 1 || item.dimensions != dims {
			return nil, fmt.Errorf("%w: Gemini embedding configuration cannot be represented by this route", domain.ErrUnsupportedProtocol)
		}
		for key := range item.native {
			switch key {
			case "model", "content", "outputDimensionality", "output_dimensionality":
			default:
				return nil, fmt.Errorf("%w: Gemini embedding configuration cannot be represented by this route", domain.ErrUnsupportedProtocol)
			}
		}
		input = append(input, item.text[0])
	}
	m := map[string]any{"model": model, "input": input}
	if dims != 0 {
		m["dimensions"] = dims
	}
	return m, nil
}

func geminiEmbeddingBody(req *EmbeddingRequest, model string) (map[string]any, domain.OutboundOperation, error) {
	model = "models/" + strings.TrimPrefix(model, "models/")
	items := make([]map[string]any, 0, len(req.items))
	for _, item := range req.items {
		if item.tokens != 0 {
			return nil, "", fmt.Errorf("%w: Gemini embeddings do not accept OpenAI token IDs", domain.ErrUnsupportedProtocol)
		}
		m := cloneMap(item.native)
		if item.native == nil {
			m["content"] = map[string]any{"parts": []map[string]string{{"text": item.text[0]}}}
			if item.dimensions != 0 {
				m["outputDimensionality"] = item.dimensions
			}
		}
		m["model"] = model
		items = append(items, m)
	}
	if len(items) == 1 && req.Operation != domain.OpBatchEmbed {
		return items[0], domain.OpEmbedContent, nil
	}
	return map[string]any{"model": model, "requests": items}, domain.OpBatchEmbed, nil
}

func cloneMap(m map[string]any) map[string]any {
	copy := make(map[string]any, len(m)+1)
	for k, v := range m {
		copy[k] = v
	}
	return copy
}

type embeddingVector struct {
	values []float64
	base64 string
}

// RewriteEmbeddingResponse validates cardinality, indexes, dimensions and
// metering before projecting only client-facing fields.
func RewriteEmbeddingResponse(req CanonicalRequest, op domain.OutboundOperation, raw []byte, callsOnly bool) ([]byte, Usage, error) {
	e := req.Embedding
	vectors := make([]embeddingVector, len(e.items))
	count, err := readEmbeddingResponse(op, raw, vectors)
	if err != nil {
		return nil, Usage{}, err
	}
	if !count.present && (e.Operation == domain.OpEmbeddings || !callsOnly) {
		return nil, Usage{}, fmt.Errorf("missing embedding token usage")
	}
	defaultDimension := 0
	for i, vector := range vectors {
		expected := e.items[i].dimensions
		if expected == 0 {
			if defaultDimension == 0 {
				defaultDimension = len(vector.values)
			}
			expected = defaultDimension
		}
		if len(vector.values) != expected {
			return nil, Usage{}, fmt.Errorf("embedding dimension mismatch")
		}
	}
	var out any
	if e.Operation == domain.OpEmbeddings {
		data := make([]map[string]any, 0, len(vectors))
		for i, vec := range vectors {
			value, err := vec.encode(e.format)
			if err != nil {
				return nil, Usage{}, err
			}
			data = append(data, map[string]any{"object": "embedding", "index": i, "embedding": value})
		}
		out = map[string]any{"object": "list", "model": req.Model, "data": data,
			"usage": map[string]int64{"prompt_tokens": count.value, "total_tokens": count.value}}
	} else {
		embeddings := make([]map[string][]float64, 0, len(vectors))
		for _, vec := range vectors {
			embeddings = append(embeddings, map[string][]float64{"values": vec.values})
		}
		projection := map[string]any{}
		if e.Operation == domain.OpBatchEmbed {
			projection["embeddings"] = embeddings
		} else {
			projection["embedding"] = embeddings[0]
			if count.present {
				projection["usageMetadata"] = map[string]int64{"promptTokenCount": count.value}
			}
		}
		out = projection
	}
	body, err := json.Marshal(out)
	return body, Usage{InputTokens: count.value, Observed: count.present, EstimatedInput: !count.present}, err
}

func readEmbeddingResponse(op domain.OutboundOperation, raw []byte, vectors []embeddingVector) (count, error) {
	if op == domain.OpVertexPredict {
		return readVertexEmbeddings(raw, vectors)
	}
	if op == domain.OpEmbeddings {
		var response struct {
			Data []struct {
				Index *int            `json:"index"`
				Value json.RawMessage `json:"embedding"`
			} `json:"data"`
			Usage struct {
				Prompt *int64 `json:"prompt_tokens"`
				Total  *int64 `json:"total_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal(raw, &response); err != nil || len(response.Data) != len(vectors) {
			return count{}, fmt.Errorf("invalid embedding response cardinality")
		}
		for _, row := range response.Data {
			if row.Index == nil || *row.Index < 0 || *row.Index >= len(vectors) || vectors[*row.Index].values != nil {
				return count{}, fmt.Errorf("invalid embedding response index")
			}
			vector, err := decodeEmbeddingVector(row.Value)
			if err != nil {
				return count{}, err
			}
			vectors[*row.Index] = vector
		}
		if response.Usage.Prompt == nil || *response.Usage.Prompt < 0 ||
			(response.Usage.Total != nil && *response.Usage.Total != *response.Usage.Prompt) {
			return count{}, fmt.Errorf("missing or invalid embedding token usage")
		}
		return tokenCount(*response.Usage.Prompt), nil
	}
	type nativeVector struct {
		Values json.RawMessage `json:"values"`
	}
	var response struct {
		Embedding nativeVector   `json:"embedding"`
		Batch     []nativeVector `json:"embeddings"`
		Usage     struct {
			Prompt *int64 `json:"promptTokenCount"`
		} `json:"usageMetadata"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return count{}, fmt.Errorf("invalid embedding response")
	}
	rows := response.Batch
	if op == domain.OpEmbedContent {
		rows = []nativeVector{response.Embedding}
	}
	if len(rows) != len(vectors) {
		return count{}, fmt.Errorf("invalid embedding response cardinality")
	}
	for i, row := range rows {
		vector, err := decodeEmbeddingVector(row.Values)
		if err != nil {
			return count{}, err
		}
		vectors[i] = vector
	}
	if response.Usage.Prompt == nil {
		return count{}, nil
	}
	if *response.Usage.Prompt < 0 {
		return count{}, fmt.Errorf("invalid embedding token usage")
	}
	return tokenCount(*response.Usage.Prompt), nil
}

func decodeEmbeddingVector(raw json.RawMessage) (embeddingVector, error) {
	v := embeddingVector{}
	if len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &v.base64); err != nil {
			return v, fmt.Errorf("invalid embedding vector")
		}
		buf, err := base64.StdEncoding.Strict().DecodeString(v.base64)
		if err != nil || len(buf) == 0 || len(buf)%4 != 0 {
			return v, fmt.Errorf("invalid embedding vector")
		}
		v.values = make([]float64, len(buf)/4)
		for i := range v.values {
			v.values[i] = float64(math.Float32frombits(binary.LittleEndian.Uint32(buf[i*4:])))
			if math.IsInf(v.values[i], 0) || math.IsNaN(v.values[i]) {
				return v, fmt.Errorf("invalid embedding vector")
			}
		}
		return v, nil
	}
	var values []*float64
	if err := json.Unmarshal(raw, &values); err != nil || len(values) == 0 {
		return v, fmt.Errorf("invalid embedding vector")
	}
	v.values = make([]float64, len(values))
	for i, value := range values {
		if value == nil {
			return v, fmt.Errorf("invalid embedding vector")
		}
		v.values[i] = *value
	}
	return v, nil
}

func (v embeddingVector) encode(format string) (any, error) {
	if format != "base64" {
		return v.values, nil
	}
	if v.base64 != "" {
		return v.base64, nil
	}
	buf := make([]byte, len(v.values)*4)
	for i, value := range v.values {
		f := float32(value)
		if math.IsInf(float64(f), 0) {
			return nil, fmt.Errorf("embedding cannot be represented in float32")
		}
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(f))
	}
	return base64.StdEncoding.EncodeToString(buf), nil
}
