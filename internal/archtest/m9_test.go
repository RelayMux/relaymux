package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestM9ComputeBoundary(t *testing.T) {
	root := repoRoot(t)
	dir := filepath.Join(root, "internal", "compute")
	files, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range files {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "artifacts.go" || strings.HasSuffix(name, "_driver.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.Ident:
				if strings.Contains(strings.ToLower(x.Name), "modal") && !strings.Contains(strings.ToLower(x.Name), "modality") || strings.Contains(strings.ToLower(x.Name), "runpod") {
					t.Errorf("%s: platform symbol %s outside adapter", name, x.Name)
				}
			case *ast.BasicLit:
				if x.Value == `"modal"` || x.Value == `"runpod"` {
					t.Errorf("%s: hard-coded supplier", name)
				}
			}
			return true
		})
	}
	// AST parsing catches aliased Python imports and function-local imports.
	var python string
	for _, bin := range []string{"python3", "python"} {
		if path, err := exec.LookPath(bin); err == nil {
			if err = exec.CommandContext(t.Context(), path, "-V").Run(); err == nil {
				python = path
				break
			}
		}
	}
	if python == "" {
		t.Fatal("Python required for workload boundary checks")
	}
	cmd := exec.CommandContext(t.Context(), python, "-B", "-I", filepath.Join(root, "scripts", "compute", "check-workloads.py"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("workload contracts: %v %s", err, out)
	}
}
