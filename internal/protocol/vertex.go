package protocol

import (
	"encoding/json"
	"fmt"
	"math"
	"math/big"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

// VertexPredictionRequests uses one input per predict call so routes remain
// compatible with Gemini embedding models that require single-instance requests.
func VertexPredictionRequests(req CanonicalRequest) ([][]byte, error) {
	bodies := make([][]byte, 0, len(req.Embedding.items))
	for _, item := range req.Embedding.items {
		body, err := vertexEmbeddingBody(item)
		if err != nil {
			return nil, err
		}
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		bodies = append(bodies, raw)
	}
	return bodies, nil
}

func vertexEmbeddingBody(item embeddingInput) (map[string]any, error) {
	if item.tokens != 0 || len(item.text) != 1 {
		return nil, fmt.Errorf("%w: Vertex requires a text instance", domain.ErrUnsupportedProtocol)
	}
	instance := map[string]any{"content": item.text[0]}
	copyVertexTaskOptions(instance, item.native)
	params := map[string]any{"autoTruncate": false}
	if item.dimensions > 0 {
		params["outputDimensionality"] = item.dimensions
	}
	return map[string]any{"instances": []map[string]any{instance}, "parameters": params}, nil
}

func copyVertexTaskOptions(dst, native map[string]any) {
	config, _ := native["embedContentConfig"].(map[string]any)
	if config == nil {
		config, _ = native["embed_content_config"].(map[string]any)
	}
	if task := firstString(native, "taskType", "task_type"); task != "" {
		dst["task_type"] = task
	} else if task := firstString(config, "taskType", "task_type"); task != "" {
		dst["task_type"] = task
	}
	if title := strField(native["title"]); title != "" {
		dst["title"] = title
	} else if title := strField(config["title"]); title != "" {
		dst["title"] = title
	}
}

func readVertexEmbeddings(raw []byte, vectors []embeddingVector) (count, error) {
	var wire struct {
		Predictions []struct {
			Embeddings struct {
				Values     json.RawMessage `json:"values"`
				Statistics struct {
					Tokens    json.Number `json:"token_count"`
					Camel     json.Number `json:"tokenCount"`
					Truncated bool        `json:"truncated"`
				} `json:"statistics"`
			} `json:"embeddings"`
		} `json:"predictions"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil || len(wire.Predictions) != len(vectors) {
		return count{}, fmt.Errorf("invalid Vertex prediction cardinality")
	}
	total := int64(0)
	for i, pred := range wire.Predictions {
		vector, err := decodeEmbeddingVector(pred.Embeddings.Values)
		if err != nil {
			return count{}, err
		}
		stats := pred.Embeddings.Statistics
		n := stats.Tokens
		if n == "" {
			n = stats.Camel
		}
		value, err := n.Int64()
		if err != nil && len(n) <= 32 && !strings.ContainsAny(string(n), "eE") {
			if exact, ok := new(big.Rat).SetString(string(n)); ok && exact.IsInt() && exact.Num().IsInt64() {
				value, err = exact.Num().Int64(), nil
			}
		}
		if err != nil || value < 0 || stats.Truncated || value > math.MaxInt64-total {
			return count{}, fmt.Errorf("missing or invalid Vertex embedding statistics")
		}
		total += value
		vectors[i] = vector
	}
	return tokenCount(total), nil
}
