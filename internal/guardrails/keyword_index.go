package guardrails

import (
	"context"
	"fmt"
	"slices"
	"time"
	"unicode"

	"github.com/RelayMux/relaymux/internal/domain"
)

type keywordMatches struct {
	enforce int
	shadow  int
}

type keywordNode struct {
	next    map[rune]int
	failure int
	matches [2]keywordMatches
}

type compiledKeywordIndex struct {
	nodes    []keywordNode
	verdicts []Verdict
	rules    []domain.GuardrailRule
	err      error
}

func compileKeywords(rules []domain.GuardrailRule) *compiledKeywordIndex {
	index := &compiledKeywordIndex{nodes: []keywordNode{{}}, verdicts: []Verdict{{Allowed: true}}, rules: rules}
	for _, rule := range rules {
		if !rule.Enabled || rule.Kind != "keyword" || rule.Pattern == "" {
			continue
		}
		node := 0
		for _, letter := range rule.Pattern {
			letter = unicode.ToLower(letter)
			if next, ok := index.nodes[node].next[letter]; ok {
				node = next
				continue
			}
			next := len(index.nodes)
			if index.nodes[node].next == nil {
				index.nodes[node].next = make(map[rune]int)
			}
			index.nodes[node].next[letter] = next
			index.nodes = append(index.nodes, keywordNode{})
			node = next
		}
		id := len(index.verdicts)
		verdict := Verdict{Category: rule.Category, Reason: "matched rule: " + rule.Name, Shadow: rule.Action == "shadow", Source: "keyword"}
		index.verdicts = append(index.verdicts, verdict)
		for i, stage := range []string{"pre", "post"} {
			if rule.Scope == "both" || rule.Scope == stage {
				output := &index.nodes[node].matches[i]
				if verdict.Shadow {
					output.shadow = firstRule(output.shadow, id)
				} else {
					output.enforce = firstRule(output.enforce, id)
				}
			}
		}
	}
	// Breadth-first failure links reuse suffix matches without rescanning prior input.
	queue := make([]int, 0, len(index.nodes))
	for _, node := range index.nodes[0].next {
		queue = append(queue, node)
	}
	for cursor := 0; cursor < len(queue); cursor++ {
		parent := queue[cursor]
		for letter, child := range index.nodes[parent].next {
			failure := index.advance(index.nodes[parent].failure, letter)
			index.nodes[child].failure = failure
			for stage, match := range index.nodes[failure].matches {
				output := &index.nodes[child].matches[stage]
				output.enforce = firstRule(output.enforce, match.enforce)
				output.shadow = firstRule(output.shadow, match.shadow)
			}
			queue = append(queue, child)
		}
	}
	return index
}

func firstRule(a, b int) int {
	if a == 0 || (b != 0 && b < a) {
		return b
	}
	return a
}

func (index *compiledKeywordIndex) advance(node int, letter rune) int {
	for {
		next := index.nodes[node].next[letter]
		if next != 0 || node == 0 {
			return next
		}
		node = index.nodes[node].failure
	}
}

func (index *compiledKeywordIndex) match(stage int, text string, state *int) (Verdict, error) {
	if index.err != nil {
		return Verdict{}, index.err
	}
	hit := keywordMatches{}
	if len(index.nodes) > 1 {
		for _, letter := range text {
			*state = index.advance(*state, unicode.ToLower(letter))
			current := index.nodes[*state].matches[stage]
			hit.enforce = firstRule(hit.enforce, current.enforce)
			hit.shadow = firstRule(hit.shadow, current.shadow)
		}
	}
	if hit.enforce != 0 {
		return index.verdicts[hit.enforce], nil
	}
	return index.verdicts[hit.shadow], nil
}

// InvalidateRules publishes a replacement after a committed admin write.
func (e *Engine) InvalidateRules(ctx context.Context) {
	e.refreshRules(context.WithoutCancel(ctx), true)
}

func (e *Engine) refreshRules(ctx context.Context, changed bool) {
	e.refreshMu.Lock()
	defer e.refreshMu.Unlock()
	var rules []domain.GuardrailRule
	if e.store != nil {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		var err error
		rules, err = e.store.ListGuardrailRules(ctx, true)
		if err != nil {
			e.logger.Warn("guardrails keyword snapshot refresh failed", "error", err)
			if changed || e.index.Load() == nil {
				e.index.Store(&compiledKeywordIndex{err: fmt.Errorf("load guardrail rules: %w", err)})
			}
			return
		}
	}
	if current := e.index.Load(); current != nil && current.err == nil && slices.Equal(current.rules, rules) {
		return
	}
	e.index.Store(compileKeywords(rules))
}

// Run refreshes rules changed by another process and owns the audit workers' lifetime.
func (e *Engine) Run(ctx context.Context) {
	defer e.Close()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			e.refreshRules(ctx, false)
		}
	}
}
