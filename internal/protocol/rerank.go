package protocol

import (
	"encoding/json"
	"math"
	"net/http"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

type RerankRequest struct {
	Model           string            `json:"model"`
	Query           string            `json:"query"`
	Documents       []json.RawMessage `json:"documents"`
	TopN            int               `json:"top_n,omitempty"`
	ReturnDocuments bool              `json:"return_documents,omitempty"`
	MaxTokensPerDoc int               `json:"max_tokens_per_doc,omitempty"`
}

func DecodeRerank(raw []byte) (RerankRequest, error) {
	var r RerankRequest
	if json.Unmarshal(raw, &r) != nil || strings.TrimSpace(r.Model) == "" || strings.TrimSpace(r.Query) == "" ||
		len(r.Documents) == 0 || len(r.Documents) > 1000 || r.TopN < 0 || r.TopN > len(r.Documents) || r.MaxTokensPerDoc < 0 {
		return r, domain.ErrInvalidConfig
	}
	for _, doc := range r.Documents {
		if _, ok := rerankText(doc); !ok {
			return r, domain.ErrInvalidConfig
		}
	}
	return r, nil
}

func rerankText(doc json.RawMessage) (string, bool) {
	var text string
	if json.Unmarshal(doc, &text) == nil && strings.TrimSpace(text) != "" {
		return text, true
	}
	var obj struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(doc, &obj) == nil && strings.TrimSpace(obj.Text) != "" {
		return obj.Text, true
	}
	return "", false
}

func EncodeRerank(p domain.Provider, r RerankRequest, model string) ([]byte, string, http.Header, error) {
	if p.OutboundProfile.CloudProvider != "" {
		return nil, "", nil, domain.ErrUnsupportedProtocol
	}
	profile := p.OutboundProfile
	if profile.RerankFormat == domain.RerankDashScope && profile.OperationPaths[domain.OpRerank] == "" {
		profile.OperationPaths = map[domain.OutboundOperation]string{domain.OpRerank: "/services/rerank/text-rerank/text-rerank"}
	}
	p.OutboundProfile = profile
	target, headers, err := buildOutboundEndpoint(p, model, domain.OpRerank)
	if err != nil {
		return nil, "", nil, err
	}
	docs := make([]string, len(r.Documents))
	for i, doc := range r.Documents {
		docs[i], _ = rerankText(doc)
	}
	body := map[string]any{"model": model, "query": r.Query, "documents": docs}
	if r.TopN > 0 {
		body["top_n"] = r.TopN
	}
	if profile.RerankFormat == domain.RerankDashScope {
		parameters := map[string]any{"return_documents": r.ReturnDocuments}
		if r.TopN > 0 {
			parameters["top_n"] = r.TopN
		}
		body = map[string]any{"model": model, "input": map[string]any{"query": r.Query, "documents": docs}, "parameters": parameters}
	} else {
		if profile.RerankFormat != domain.RerankCohere {
			body["return_documents"] = r.ReturnDocuments
		}
		if r.MaxTokensPerDoc > 0 {
			body["max_tokens_per_doc"] = r.MaxTokensPerDoc
		}
	}
	out, err := json.Marshal(body)
	return out, target, headers, err
}

type rerankScore struct {
	Index *int     `json:"index"`
	Score *float64 `json:"relevance_score"`
}

type RerankUsage struct{ InputTokens, Searches int64 }

func RewriteRerank(raw []byte, r RerankRequest) ([]byte, RerankUsage, error) {
	var data struct {
		Results []rerankScore `json:"results"`
		Output  struct {
			Results []rerankScore `json:"results"`
		} `json:"output"`
		Usage struct {
			InputTokens  int64 `json:"input_tokens"`
			PromptTokens int64 `json:"prompt_tokens"`
			TotalTokens  int64 `json:"total_tokens"`
			SearchUnits  int64 `json:"search_units"`
		} `json:"usage"`
		Meta struct {
			BilledUnits struct {
				InputTokens int64 `json:"input_tokens"`
				SearchUnits int64 `json:"search_units"`
			} `json:"billed_units"`
		} `json:"meta"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return nil, RerankUsage{}, domain.ErrUpstreamUnavailable
	}
	results := data.Results
	if results == nil {
		results = data.Output.Results
	}
	n := r.TopN
	if n == 0 {
		n = len(r.Documents)
	}
	if len(results) == 0 || len(results) > n {
		return nil, RerankUsage{}, domain.ErrUpstreamUnavailable
	}
	seen := make(map[int]bool, len(results))
	out := make([]map[string]any, 0, len(results))
	for _, v := range results {
		if v.Index == nil || v.Score == nil || *v.Index < 0 || *v.Index >= len(r.Documents) || seen[*v.Index] || math.IsNaN(*v.Score) || math.IsInf(*v.Score, 0) {
			return nil, RerankUsage{}, domain.ErrUpstreamUnavailable
		}
		idx := *v.Index
		seen[idx] = true
		row := map[string]any{"index": idx, "relevance_score": *v.Score}
		if r.ReturnDocuments {
			var text string
			if json.Unmarshal(r.Documents[idx], &text) == nil {
				row["document"] = map[string]string{"text": text}
			} else {
				row["document"] = r.Documents[idx]
			}
		}
		out = append(out, row)
	}
	u := RerankUsage{Searches: data.Meta.BilledUnits.SearchUnits, InputTokens: data.Meta.BilledUnits.InputTokens}
	if u.Searches == 0 {
		u.Searches = data.Usage.SearchUnits
	}
	for _, tokens := range []int64{data.Usage.InputTokens, data.Usage.PromptTokens, data.Usage.TotalTokens} {
		if u.InputTokens == 0 {
			u.InputTokens = tokens
		}
	}
	if u.InputTokens < 0 || u.Searches < 0 {
		return nil, RerankUsage{}, domain.ErrUpstreamUnavailable
	}
	body, err := json.Marshal(map[string]any{"model": r.Model, "results": out})
	return body, u, err
}
