package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/store"
)

func TestAdapterCLIVerifyAllBuiltinPlugins(t *testing.T) {
	pluginsRoot := filepath.Join("..", "..", "plugins")
	if err := runVerify([]string{pluginsRoot}); err != nil {
		t.Fatalf("adapter-cli verify plugins/ failed: %v", err)
	}
}

func TestAdapterCLIGenerateVerifyAndHotLoad(t *testing.T) {
	tmp := t.TempDir()
	specPath := filepath.Join(tmp, "luma-video.md")
	spec := `# Luma Dream Video API
Base URL: https://api.lumalabs-vendor.test
Authorization: Bearer <token>
POST /v1/dream/video
GET /v1/dream/video/{id}
Async video generation endpoint returning mp4 outputs.
`
	if err := os.WriteFile(specPath, []byte(spec), 0o644); err != nil {
		t.Fatalf("write spec: %v", err)
	}
	outDir := filepath.Join(tmp, "luma-video")
	if err := runGenerate([]string{"--spec", specPath, "--out", outDir}); err != nil {
		t.Fatalf("runGenerate: %v", err)
	}

	// Newly generated plugin must pass real Goja sandbox verification cleanly.
	report, err := VerifyPluginDir(context.Background(), outDir)
	if err != nil || !report.Passed {
		t.Fatalf("VerifyPluginDir failed: report=%+v err=%v", report, err)
	}

	// Verify it hot-loads cleanly into Store without errors.
	st, err := store.Open(context.Background(), store.Config{Driver: store.DriverSQLite, DSN: ":memory:", SecretKey: "cli-test"})
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = st.Close() }()

	srcBytes, _ := os.ReadFile(filepath.Join(outDir, "plugin.js"))
	manBytes, _ := json.Marshal(report.Manifest)
	saved, err := st.UpsertPlugin(context.Background(), domain.Actor{UserID: "admin"}, domain.PluginBundle{
		ID:           report.Manifest.ID,
		Version:      report.Manifest.Version,
		Modality:     report.Manifest.Modality,
		ManifestJSON: string(manBytes),
		SourceJS:     string(srcBytes),
		Enabled:      true,
	})
	if err != nil || saved.ID != "luma-video" || saved.Modality != domain.ModalityVideo {
		t.Fatalf("hot-load generated plugin failed: saved=%+v err=%v", saved, err)
	}
}
