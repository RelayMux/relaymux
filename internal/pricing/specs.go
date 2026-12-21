package pricing

import (
	"fmt"
	"sort"
	"strings"
)

const (
	maxSpecCount = 64
	maxWhenKeys  = 8
	maxWhenLen   = 64
)

var requestOptionKeys = []string{
	"service_tier",
	"size",
	"image_size",
	"quality",
	"resolution",
	"aspect_ratio",
	"mode",
}

// ExtractRequestOptions lifts safe string request parameters used by spec-matched price books.
func ExtractRequestOptions(body map[string]any) Options {
	if len(body) == 0 {
		return nil
	}
	var opts Options
	for _, k := range requestOptionKeys {
		raw, ok := body[k]
		if !ok {
			continue
		}
		s, ok := raw.(string)
		if !ok {
			continue
		}
		s = strings.TrimSpace(s)
		if s == "" || len(s) > maxWhenLen {
			continue
		}
		if opts == nil {
			opts = make(Options)
		}
		opts[k] = s
	}
	return opts
}

func validateOptionMap(m Options, requireNonEmpty bool) error {
	if requireNonEmpty && len(m) == 0 {
		return invalid("specification map cannot be empty")
	}
	if len(m) > maxWhenKeys {
		return invalid("too many specification keys")
	}
	for k, v := range m {
		if k == "" || v == "" || strings.TrimSpace(k) != k || strings.TrimSpace(v) != v || len(k) > maxWhenLen || len(v) > maxWhenLen {
			return invalid("invalid specification key or value")
		}
	}
	return nil
}

func canonicalOptionKey(m Options) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for i, k := range keys {
		if i > 0 {
			sb.WriteByte('\x00')
		}
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(m[k])
	}
	return sb.String()
}

func optionsMatch(when, opts Options) bool {
	for k, want := range when {
		if got, ok := opts[k]; !ok || got != want {
			return false
		}
	}
	return true
}

func selectorsDisjoint(a, b Options) bool {
	for k, av := range a {
		if bv, ok := b[k]; ok && av != bv {
			return true
		}
	}
	return false
}

func (b Book) hasSpecs() bool {
	if len(b.Specs) > 0 {
		return true
	}
	for _, i := range b.Items {
		if len(i.When) > 0 {
			return true
		}
	}
	return false
}

func (b Book) validateSpecs() error {
	if len(b.Specs) > maxSpecCount {
		return invalid("too many permitted specifications")
	}
	knownKeys := map[string]bool{}
	seenSpecs := map[string]bool{}
	for _, spec := range b.Specs {
		if err := validateOptionMap(spec, true); err != nil {
			return err
		}
		sig := canonicalOptionKey(spec)
		if seenSpecs[sig] {
			return invalid("duplicate permitted specification")
		}
		seenSpecs[sig] = true
		for k := range spec {
			knownKeys[k] = true
		}
	}

	byMeter := map[Meter][]Item{}
	for _, item := range b.Items {
		if len(item.When) > 0 {
			if err := validateOptionMap(item.When, true); err != nil {
				return err
			}
			if len(b.Specs) > 0 {
				for k := range item.When {
					if !knownKeys[k] {
						return invalid(fmt.Sprintf("unavailable specification field %q", k))
					}
				}
			}
		}
		byMeter[item.Meter] = append(byMeter[item.Meter], item)
	}

	for meter, group := range byMeter {
		// Pairwise disjointness forbids ambiguous overlaps on the same meter.
		for i := 0; i < len(group); i++ {
			for j := i + 1; j < len(group); j++ {
				if !selectorsDisjoint(group[i].When, group[j].When) {
					return invalid(fmt.Sprintf("overlapping specifications for %s", meter))
				}
			}
		}
		hasConditional := false
		for _, item := range group {
			if len(item.When) > 0 {
				hasConditional = true
				break
			}
		}
		if hasConditional && len(b.Specs) > 0 {
			for _, spec := range b.Specs {
				matches := 0
				for _, item := range group {
					if optionsMatch(item.When, spec) {
						matches++
					}
				}
				if matches == 0 {
					return invalid(fmt.Sprintf("specification gap for %s", meter))
				}
				if matches > 1 {
					return invalid(fmt.Sprintf("overlapping specifications for %s", meter))
				}
			}
		}
	}
	return nil
}

// Select resolves spec-qualified items into a flat Book with at most one item per meter.
func (b Book) Select(opts Options) (Book, error) {
	if err := b.Validate(); err != nil {
		return Book{}, err
	}
	if !b.hasSpecs() {
		return b, nil
	}
	if len(b.Specs) > 0 {
		matchedSpec := false
		for _, spec := range b.Specs {
			if optionsMatch(spec, opts) {
				matchedSpec = true
				break
			}
		}
		if !matchedSpec {
			return Book{}, invalid("request options do not match any permitted specification")
		}
	}
	byMeter := map[Meter][]Item{}
	order := []Meter{}
	for _, item := range b.Items {
		if _, ok := byMeter[item.Meter]; !ok {
			order = append(order, item.Meter)
		}
		byMeter[item.Meter] = append(byMeter[item.Meter], item)
	}
	selected := make([]Item, 0, len(order))
	for _, meter := range order {
		group := byMeter[meter]
		var picked *Item
		for idx := range group {
			if optionsMatch(group[idx].When, opts) {
				if picked != nil {
					return Book{}, invalid("ambiguous specification for " + string(meter))
				}
				cp := group[idx]
				cp.When = nil
				picked = &cp
			}
		}
		if picked == nil {
			return Book{}, invalid("no matching specification for " + string(meter))
		}
		selected = append(selected, *picked)
	}
	return Book{Version: b.Version, Items: selected}, nil
}

// GuardSpecs returns all option combinations that must be checked when comparing retail and cost books.
// Returns nil when neither book defines conditional specifications.
func GuardSpecs(retail, cost Book) ([]Options, error) {
	return collectGuardSpecs(retail, cost)
}

func collectGuardSpecs(retail, cost Book) ([]Options, error) {
	if len(retail.Specs) > 0 {
		return retail.Specs, nil
	}
	if len(cost.Specs) > 0 {
		return cost.Specs, nil
	}
	if !retail.hasSpecs() && !cost.hasSpecs() {
		return nil, nil
	}
	// If either side defines conditional `when` items without an explicit `specs` catalog,
	// collect every distinct selector so all configured branches are verified; reject partial
	// selectors that cannot uniquely resolve the opposite book.
	seen := map[string]bool{}
	var out []Options
	add := func(m Options) {
		if len(m) == 0 {
			return
		}
		sig := canonicalOptionKey(m)
		if !seen[sig] {
			seen[sig] = true
			out = append(out, m)
		}
	}
	for _, i := range retail.Items {
		add(i.When)
	}
	for _, i := range cost.Items {
		add(i.When)
	}
	if len(out) == 0 {
		return nil, invalid("specifications required for conditional pricing")
	}
	return out, nil
}
