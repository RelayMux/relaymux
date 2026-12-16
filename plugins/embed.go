package plugins

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"sort"

	"github.com/RelayMux/relaymux/internal/domain"
)

//go:embed */plugin.js */manifest.json */contract_test.json
var FS embed.FS

// BuiltinPlugin holds an embedded first-wave multimodal plugin bundle and its Golden fixture.
type BuiltinPlugin struct {
	ID           string
	Version      string
	Modality     domain.Modality
	ManifestJSON string
	SourceJS     string
	FixtureJSON  string
}

// ListBuiltin loads all embedded first-wave plugins sorted by ID.
func ListBuiltin() ([]BuiltinPlugin, error) {
	entries, err := FS.ReadDir(".")
	if err != nil {
		return nil, err
	}
	var out []BuiltinPlugin
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := ent.Name()
		srcBytes, err := FS.ReadFile(path.Join(dir, "plugin.js"))
		if err != nil {
			return nil, fmt.Errorf("read %s/plugin.js: %w", dir, err)
		}
		manBytes, err := FS.ReadFile(path.Join(dir, "manifest.json"))
		if err != nil {
			return nil, fmt.Errorf("read %s/manifest.json: %w", dir, err)
		}
		fixBytes, err := FS.ReadFile(path.Join(dir, "contract_test.json"))
		if err != nil {
			return nil, fmt.Errorf("read %s/contract_test.json: %w", dir, err)
		}
		var meta struct {
			ID       string          `json:"id"`
			Version  string          `json:"version"`
			Modality domain.Modality `json:"modality"`
		}
		if err := json.Unmarshal(manBytes, &meta); err != nil {
			return nil, fmt.Errorf("parse %s/manifest.json: %w", dir, err)
		}
		out = append(out, BuiltinPlugin{
			ID:           meta.ID,
			Version:      meta.Version,
			Modality:     meta.Modality,
			ManifestJSON: string(manBytes),
			SourceJS:     string(srcBytes),
			FixtureJSON:  string(fixBytes),
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
