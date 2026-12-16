package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "adapter-cli error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: adapter-cli <generate|verify> [flags]")
	}
	switch args[0] {
	case "generate":
		return runGenerate(args[1:])
	case "verify":
		return runVerify(args[1:])
	default:
		return fmt.Errorf("unknown subcommand %q (expected generate or verify)", args[0])
	}
}

func runGenerate(args []string) error {
	fs := flag.NewFlagSet("generate", flag.ContinueOnError)
	specPath := fs.String("spec", "", "path to public vendor API spec markdown/text file")
	outDir := fs.String("out", "", "output directory for plugin.js, manifest.json, and contract_test.json")
	pluginID := fs.String("id", "", "optional explicit plugin ID (defaults to output directory name)")
	modality := fs.String("modality", "", "optional modality override: image, video, or audio")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*specPath) == "" || strings.TrimSpace(*outDir) == "" {
		return fmt.Errorf("generate requires --spec <vendor-doc.md> and --out <plugins/name/>")
	}
	rawSpec, err := os.ReadFile(*specPath)
	if err != nil {
		return fmt.Errorf("read spec %q: %w", *specPath, err)
	}
	id := strings.TrimSpace(*pluginID)
	if id == "" {
		id = filepath.Base(filepath.Clean(*outDir))
	}
	gen, err := GenerateFromSpec(GenerateOptions{
		ID:       id,
		Modality: strings.TrimSpace(*modality),
		SpecText: string(rawSpec),
	})
	if err != nil {
		return err
	}
	if err := WriteGeneratedPlugin(*outDir, gen); err != nil {
		return err
	}
	fmt.Printf("generated plugin %q (%s) in %s\n", gen.Manifest.ID, gen.Manifest.Modality, *outDir)
	return nil
}

func runVerify(args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: adapter-cli verify <plugin-dir>")
	}
	target := filepath.Clean(args[0])
	dirs, err := discoverPluginDirs(target)
	if err != nil {
		return err
	}
	if len(dirs) == 0 {
		return fmt.Errorf("no plugin.js bundles found under %s", target)
	}

	ctx := context.Background()
	failed := 0
	for _, dir := range dirs {
		report, err := VerifyPluginDir(ctx, dir)
		out, _ := json.MarshalIndent(report, "", "  ")
		if err != nil || !report.Passed {
			failed++
			fmt.Fprintf(os.Stderr, "[FAIL] %s\n%s\n", dir, string(out))
			if err != nil {
				fmt.Fprintf(os.Stderr, "error: %v\n", err)
			}
		} else {
			fmt.Printf("[PASS] %s (%s v%s) checks=%v staged=%d\n", dir, report.Manifest.ID, report.Manifest.Version, report.Checks, report.StagedAssets)
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d plugin(s) failed contract verification", failed)
	}
	return nil
}

func discoverPluginDirs(target string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(target, "plugin.js")); err == nil {
		return []string{target}, nil
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		cand := filepath.Join(target, ent.Name())
		if _, err := os.Stat(filepath.Join(cand, "plugin.js")); err == nil {
			dirs = append(dirs, cand)
		}
	}
	return dirs, nil
}
