package compute

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"

	"github.com/RelayMux/relaymux/internal/domain"
)

//go:embed artifacts/modal/ace_step_15/*.py
var embeddedArtifactsFS embed.FS

// Modal imports a single module. Join the numbered sections in lexical order,
// preserving the same source and digest on Windows and Unix checkouts.
func aceStepSource() []byte {
	const dir = "artifacts/modal/ace_step_15"
	files, err := embeddedArtifactsFS.ReadDir(dir)
	if err != nil {
		panic(err)
	}
	var parts [][]byte
	for _, file := range files {
		raw, err := embeddedArtifactsFS.ReadFile(dir + "/" + file.Name())
		if err != nil {
			panic(err)
		}
		parts = append(parts, bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n")))
	}
	return bytes.Join(parts, []byte("\n\n"))
}

// BuiltinArtifacts returns the trusted, versioned deployment artifacts embedded in this release.
// Their SHA-256 digests are derived directly from the versioned artifact files to prevent drift.
func BuiltinArtifacts() []domain.ComputeArtifact {
	sum := sha256.Sum256(aceStepSource())
	shaHex := hex.EncodeToString(sum[:])

	return []domain.ComputeArtifact{
		{
			ID:               "art-modal-ace-step-1-5-v1",
			Name:             "ACE-Step 1.5 Text-to-Music",
			Version:          "1.5.0",
			Driver:           domain.ComputeDriverModal,
			Modality:         domain.ModalityAudio,
			ProtocolPluginID: "ace-step-music",
			RuntimeSpecJSON:  `{"artifact_file":"ace_step_15.py","gpu":"L4","cpu":4,"memory_mib":20480,"timeout_sec":240,"weights_repo":"ACE-Music/Ace-Step1.5","endpoint_protocol":"/v1/audio/music","prewarm_weights":true}`,
			ArtifactSHA256:   shaHex,
			Enabled:          true,
		},
	}
}
