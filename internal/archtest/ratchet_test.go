package archtest

import (
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const (
	modulePrefix     = "github.com/RelayMux/relaymux/"
	internalPrefix   = modulePrefix + "internal/"
	adapterCLIPrefix = modulePrefix + "cmd/adapter-cli"
	gojaPkgPrefix    = "github.com/dop251/goja"
	maxProdLOC       = 600
)

type archLayer int

const (
	layerL0 archLayer = iota
	layerL1
	layerL2
	layerL3
	layerL4
	layerL5
)

func (l archLayer) String() string {
	return fmt.Sprintf("L%d", int(l))
}

// Authoritative L0-L5 package ownership map (mirrored in docs/ARCHITECTURE.md & docs/code-standards.md).
var packageLayers = map[string]archLayer{
	// L0: foundation
	"domain": layerL0,
	"store":  layerL0,
	"egress": layerL0,
	"ops":    layerL0,

	// L1: identity
	"auth":      layerL1,
	"brand":     layerL1,
	"ratelimit": layerL1,

	// L2: catalog
	"catalog":     layerL2,
	"router":      layerL2,
	"pricingsync": layerL2,

	// L3: commerce
	"ledger":       layerL3,
	"pricing":      layerL3,
	"subscription": layerL3,
	"payment":      layerL3,

	// L4: runtime & safety
	"protocol":   layerL4,
	"multimodal": layerL4,
	"dubbing":    layerL4,
	"media":      layerL4,
	"pluginrt":   layerL4,
	"guardrails": layerL4,
	"compute":    layerL4,

	// L5: composition & edge
	"api": layerL5,
}

// Explicit allowlist for temporary >600 LOC production files (must stay empty unless justified).
var locAllowlist = map[string]int{}

var generatedHeaderRe = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)

func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("resolve repo root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("expected go.mod at repo root %s: %v", root, err)
	}
	return root
}

func countLines(content []byte) int {
	if len(content) == 0 {
		return 0
	}
	normalized := strings.ReplaceAll(string(content), "\r\n", "\n")
	trimmed := strings.TrimSuffix(normalized, "\n")
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "\n") + 1
}

func isGeneratedGoFile(content []byte) bool {
	head := content
	if len(head) > 512 {
		head = head[:512]
	}
	return generatedHeaderRe.Match(head)
}

func TestProductionFileLOCLimit(t *testing.T) {
	root := repoRoot(t)
	scanDirs := []string{"internal", "cmd", "scripts/compute"}
	checked := 0
	var violations []string

	for _, dir := range scanDirs {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if d.IsDir() {
				return nil
			}
			name := d.Name()
			if !strings.HasSuffix(name, ".py") && (!strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go")) {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if strings.HasSuffix(name, ".go") && isGeneratedGoFile(raw) {
				return nil
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			relSlash := filepath.ToSlash(rel)
			limit := maxProdLOC
			if allowed, ok := locAllowlist[relSlash]; ok {
				limit = allowed
			}
			loc := countLines(raw)
			checked++
			if loc > limit {
				violations = append(violations, fmt.Sprintf("%s: %d LOC (limit %d)", relSlash, loc, limit))
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}

	if checked == 0 {
		t.Fatal("expected at least one production file to check")
	}
	if len(violations) > 0 {
		sort.Strings(violations)
		t.Fatalf("Production file LOC ceiling exceeded:\n  %s", strings.Join(violations, "\n  "))
	}
}

func validateInternalEdge(srcTop, dstTop string) error {
	if dstTop == "archtest" {
		return fmt.Errorf("production package internal/%s must not import internal/archtest", srcTop)
	}
	if srcTop == dstTop {
		return nil
	}
	srcLayer, ok := packageLayers[srcTop]
	if !ok {
		return fmt.Errorf("unregistered internal package %q (add it to docs/ARCHITECTURE.md and internal/archtest/ratchet_test.go)", srcTop)
	}
	dstLayer, ok := packageLayers[dstTop]
	if !ok {
		return fmt.Errorf("unregistered target internal package %q imported by internal/%s", dstTop, srcTop)
	}

	if srcTop == "domain" {
		return fmt.Errorf("internal/domain (L0) must remain framework-free and cannot import internal/%s", dstTop)
	}

	switch srcLayer {
	case layerL0:
		if dstLayer != layerL0 {
			return fmt.Errorf("DAG violation: internal/%s (%s) cannot import internal/%s (%s)", srcTop, srcLayer, dstTop, dstLayer)
		}
	case layerL1:
		if dstLayer != layerL0 && dstLayer != layerL1 {
			return fmt.Errorf("DAG violation: internal/%s (%s) cannot import internal/%s (%s)", srcTop, srcLayer, dstTop, dstLayer)
		}
	case layerL2:
		if dstLayer != layerL0 && dstLayer != layerL2 {
			return fmt.Errorf("DAG violation: internal/%s (%s) cannot import internal/%s (%s)", srcTop, srcLayer, dstTop, dstLayer)
		}
	case layerL3:
		if dstLayer > layerL3 {
			return fmt.Errorf("DAG violation: internal/%s (%s) cannot import internal/%s (%s)", srcTop, srcLayer, dstTop, dstLayer)
		}
	case layerL4:
		if dstLayer > layerL4 {
			return fmt.Errorf("DAG violation: internal/%s (%s) cannot import internal/%s (%s)", srcTop, srcLayer, dstTop, dstLayer)
		}
	case layerL5:
		// Composition root may import L0-L5.
	}
	return nil
}

func TestDAGRuleMatrixSelfCheck(t *testing.T) {
	forbidden := [][2]string{
		{"domain", "store"},
		{"domain", "egress"},
		{"store", "auth"},
		{"store", "router"},
		{"egress", "router"},
		{"egress", "api"},
		{"auth", "router"},
		{"auth", "protocol"},
		{"auth", "api"},
		{"router", "auth"},
		{"router", "protocol"},
		{"router", "api"},
		{"ledger", "protocol"},
		{"ledger", "compute"},
		{"ledger", "api"},
		{"protocol", "api"},
		{"compute", "api"},
		{"api", "archtest"},
	}
	for _, pair := range forbidden {
		if err := validateInternalEdge(pair[0], pair[1]); err == nil {
			t.Errorf("expected forbidden edge internal/%s -> internal/%s to be rejected", pair[0], pair[1])
		}
	}

	allowed := [][2]string{
		{"store", "domain"},
		{"egress", "domain"},
		{"auth", "domain"},
		{"auth", "store"},
		{"router", "domain"},
		{"router", "egress"},
		{"ledger", "store"},
		{"ledger", "auth"},
		{"ledger", "router"},
		{"protocol", "ledger"},
		{"protocol", "egress"},
		{"compute", "store"},
		{"compute", "egress"},
		{"compute", "pricing"},
		{"compute", "catalog"},
		{"compute", "router"},
		{"api", "protocol"},
		{"api", "compute"},
		{"api", "ledger"},
		{"api", "auth"},
	}
	for _, pair := range allowed {
		if err := validateInternalEdge(pair[0], pair[1]); err != nil {
			t.Errorf("expected allowed edge internal/%s -> internal/%s to pass, got: %v", pair[0], pair[1], err)
		}
	}
}

func TestInternalPackageDAG(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()

	graph := map[string]map[string]struct{}{}
	var violations []string

	err := filepath.WalkDir(filepath.Join(root, "internal"), func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			return nil
		}

		relDir, err := filepath.Rel(filepath.Join(root, "internal"), filepath.Dir(path))
		if err != nil {
			return err
		}
		relDirSlash := filepath.ToSlash(relDir)
		srcTop := strings.Split(relDirSlash, "/")[0]
		if srcTop == "archtest" {
			violations = append(violations, fmt.Sprintf("%s: internal/archtest must contain _test.go files only", filepath.ToSlash(path)))
			return nil
		}
		if _, ok := packageLayers[srcTop]; !ok {
			violations = append(violations, fmt.Sprintf("internal/%s: unregistered package layer", srcTop))
			return nil
		}

		srcPkg := "internal/" + relDirSlash
		if graph[srcPkg] == nil {
			graph[srcPkg] = map[string]struct{}{}
		}

		file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		for _, imp := range file.Imports {
			impPath := strings.Trim(imp.Path.Value, `"`)
			if !strings.HasPrefix(impPath, internalPrefix) {
				continue
			}
			dstRel := strings.TrimPrefix(impPath, internalPrefix)
			dstTop := strings.Split(dstRel, "/")[0]
			dstPkg := "internal/" + dstRel
			graph[srcPkg][dstPkg] = struct{}{}

			if err := validateInternalEdge(srcTop, dstTop); err != nil {
				relFile, _ := filepath.Rel(root, path)
				violations = append(violations, fmt.Sprintf("%s: %v", filepath.ToSlash(relFile), err))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk internal/: %v", err)
	}

	// Ensure cmd/* never imports internal/archtest.
	cmdDir := filepath.Join(root, "cmd")
	if _, err := os.Stat(cmdDir); err == nil {
		err = filepath.WalkDir(cmdDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return walkErr
			}
			file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, imp := range file.Imports {
				if strings.Trim(imp.Path.Value, `"`) == internalPrefix+"archtest" {
					relFile, _ := filepath.Rel(root, path)
					violations = append(violations, fmt.Sprintf("%s: cmd must not import internal/archtest", filepath.ToSlash(relFile)))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk cmd/: %v", err)
		}
	}

	// DFS cycle check across full internal package graph.
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := map[string]int{}
	var stack []string
	var dfs func(node string)
	dfs = func(node string) {
		state[node] = visiting
		stack = append(stack, node)
		neighbors := make([]string, 0, len(graph[node]))
		for next := range graph[node] {
			neighbors = append(neighbors, next)
		}
		sort.Strings(neighbors)
		for _, next := range neighbors {
			if state[next] == visiting {
				violations = append(violations, fmt.Sprintf("import cycle detected: %s -> %s", strings.Join(stack, " -> "), next))
				continue
			}
			if state[next] == unvisited {
				dfs(next)
			}
		}
		stack = stack[:len(stack)-1]
		state[node] = visited
	}

	nodes := make([]string, 0, len(graph))
	for n := range graph {
		nodes = append(nodes, n)
	}
	sort.Strings(nodes)
	for _, n := range nodes {
		if state[n] == unvisited {
			dfs(n)
		}
	}

	if len(violations) > 0 {
		sort.Strings(violations)
		t.Fatalf("Go unidirectional DAG violation(s):\n  %s", strings.Join(violations, "\n  "))
	}
}

func validateM3ImportBoundary(srcRelPkg, impPath string) error {
	isGoja := impPath == gojaPkgPrefix || strings.HasPrefix(impPath, gojaPkgPrefix+"/")
	if isGoja {
		if srcRelPkg != "internal/pluginrt" && !strings.HasPrefix(srcRelPkg, "internal/pluginrt/") {
			return fmt.Errorf("%s must not import %s (goja is strictly confined to internal/pluginrt)", srcRelPkg, impPath)
		}
	}
	isAdapterCLI := impPath == adapterCLIPrefix || strings.HasPrefix(impPath, adapterCLIPrefix+"/")
	if isAdapterCLI {
		if strings.HasPrefix(srcRelPkg, "internal/") || srcRelPkg == "cmd/server" || strings.HasPrefix(srcRelPkg, "cmd/server/") {
			return fmt.Errorf("%s must not import %s (build-time adapter-cli is isolated from runtime)", srcRelPkg, impPath)
		}
	}
	return nil
}

func TestM3ImportBoundarySelfCheck(t *testing.T) {
	forbidden := [][2]string{
		{"internal/api", "github.com/dop251/goja"},
		{"internal/multimodal", "github.com/dop251/goja/parser"},
		{"cmd/server", "github.com/dop251/goja"},
		{"cmd/adapter-cli", "github.com/dop251/goja"},
		{"internal/api", "github.com/RelayMux/relaymux/cmd/adapter-cli"},
		{"internal/pluginrt", "github.com/RelayMux/relaymux/cmd/adapter-cli/gen"},
		{"cmd/server", "github.com/RelayMux/relaymux/cmd/adapter-cli"},
	}
	for _, pair := range forbidden {
		if err := validateM3ImportBoundary(pair[0], pair[1]); err == nil {
			t.Errorf("expected forbidden import %s -> %s to fail", pair[0], pair[1])
		}
	}

	allowed := [][2]string{
		{"internal/pluginrt", "github.com/dop251/goja"},
		{"internal/pluginrt/sandbox", "github.com/dop251/goja/parser"},
		{"cmd/adapter-cli", "github.com/RelayMux/relaymux/internal/pluginrt"},
		{"cmd/adapter-cli", "github.com/RelayMux/relaymux/cmd/adapter-cli/templates"},
	}
	for _, pair := range allowed {
		if err := validateM3ImportBoundary(pair[0], pair[1]); err != nil {
			t.Errorf("expected allowed import %s -> %s to pass, got: %v", pair[0], pair[1], err)
		}
	}
}

func TestM3ImportBoundaries(t *testing.T) {
	root := repoRoot(t)
	fset := token.NewFileSet()
	var violations []string

	for _, dir := range []string{"internal", "cmd"} {
		base := filepath.Join(root, dir)
		if _, err := os.Stat(base); os.IsNotExist(err) {
			continue
		}
		err := filepath.WalkDir(base, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
				return walkErr
			}
			relDir, err := filepath.Rel(root, filepath.Dir(path))
			if err != nil {
				return err
			}
			srcRelPkg := filepath.ToSlash(relDir)
			file, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
			if err != nil {
				return fmt.Errorf("parse %s: %w", path, err)
			}
			for _, imp := range file.Imports {
				impPath := strings.Trim(imp.Path.Value, `"`)
				if err := validateM3ImportBoundary(srcRelPkg, impPath); err != nil {
					relFile, _ := filepath.Rel(root, path)
					violations = append(violations, fmt.Sprintf("%s: %v", filepath.ToSlash(relFile), err))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if len(violations) > 0 {
		sort.Strings(violations)
		t.Fatalf("M3 import boundary violation(s):\n  %s", strings.Join(violations, "\n  "))
	}
}
