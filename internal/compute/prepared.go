package compute

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

// WithPreparedDir opts the operator into cloud preparation for new portable
// workloads. Only the trusted preparation CLI may write this directory. No
// admin/customer request can supply a receipt, mount path or command.
func WithPreparedDir(path string) Option {
	return func(s *Service) { s.preparedDir = path }
}

type preparationReceipt struct {
	domain.PreparedAssets
	ConnectionID string            `json:"connection_id"`
	Image        string            `json:"image"`
	Weights      map[string]string `json:"weights"`
	VerifiedAt   int64             `json:"verified_at"`
}

var receiptID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)

func (s *Service) verifiedAssets(b domain.WorkloadBuild) (*domain.PreparedAssets, error) {
	if s.preparedDir == "" {
		return nil, nil
	}
	errBad := fmt.Errorf("%w: require fresh CPU verification of volume, runtime and weights", domain.ErrInvalidConfig)
	id, engine := b.Target.ConnectionID, b.Runtime.Engine
	if !filepath.IsAbs(s.preparedDir) || !receiptID.MatchString(id) || !receiptID.MatchString(engine) {
		return nil, errBad
	}
	base := filepath.Join(s.preparedDir, id+"-"+engine)
	if _, err := os.Lstat(base + ".running"); !os.IsNotExist(err) {
		return nil, errBad
	}
	path := base + ".json"
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
		return nil, errBad
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errBad
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 16385))
	if err != nil || len(raw) > 16384 || !json.Valid(raw) {
		return nil, errBad
	}
	var r preparationReceipt
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	now := time.Now().Unix()
	if decoder.Decode(&r) != nil || r.ConnectionID != id || r.Engine != engine || r.Image != b.Target.Image || r.VerifiedAt > now || r.VerifiedAt < now-900 || len(r.Weights) == 0 {
		return nil, errBad
	}
	for k, d := range b.Blueprint.Weights {
		if r.Weights[k] != d {
			return nil, errBad
		}
	}
	for k, d := range r.Weights {
		if !checkpointHash.MatchString(d) || (engine == "comfyui" && s.approvedWeights()[k] != d) || (engine != "comfyui" && b.Blueprint.Weights[k] != d) {
			return nil, errBad
		}
	}
	t := b.Target
	t.Prepared = &r.PreparedAssets
	if t.Validate() != nil || strings.Contains(r.Volume, "..") {
		return nil, errBad
	}
	return t.Prepared, nil
}

func (s *Service) attachPrepared(b *domain.WorkloadBuild) error {
	p, err := s.verifiedAssets(*b)
	if err != nil || p == nil {
		return err
	}
	b.Target.Prepared = p
	_, _, digest, err := b.Digests()
	if err != nil {
		return err
	}
	b.Artifact.ID = "build-" + digest
	return nil
}
