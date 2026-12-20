package compute

import (
	"bytes"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

//go:embed workloads/files.json workloads/*.lock
var recipes embed.FS

func recipe(engine string) (string, int64, map[string]string) {
	var sets map[string]map[string][2]json.RawMessage
	raw, _ := recipes.ReadFile("workloads/files.json")
	lock, err := recipes.ReadFile("workloads/" + engine + ".lock")
	if err != nil || json.Unmarshal(raw, &sets) != nil || sets[engine] == nil {
		return "", 0, nil
	}
	rev := ""
	if engine == "comfyui" {
		rev = "51696e3fdcdfad657cb15854345fbcbbe70eef8d"
	}
	digest, _ := domain.ContentDigest([]any{sets[engine], sourceHash(bytes.ReplaceAll(lock, []byte("\r\n"), []byte("\n"))), rev})
	var total int64
	weights := map[string]string{}
	for name, file := range sets[engine] {
		var size int64
		var hash string
		if json.Unmarshal(file[1], &size) != nil || size <= 0 || json.Unmarshal(file[0], &hash) != nil || !checkpointHash.MatchString(hash) {
			return "", 0, nil
		}
		total += size
		if strings.HasSuffix(name, ".safetensors") {
			weights[name] = hash
		}
	}
	return digest, total, weights
}

// WithPreparedDir selects the mandatory preparation receipts. Only the trusted preparation CLI may write this directory. No
// admin/customer request can supply a receipt, mount path or command.
func WithPreparedDir(path string) Option {
	return func(s *Service) { s.preparedDir = path }
}

type preparationReceipt struct {
	domain.PreparedAssets
	Platform     domain.ComputeDriverType `json:"platform"`
	Region       string                   `json:"region"`
	ConnectionID string                   `json:"connection_id"`
	Image        string                   `json:"image"`
	Weights      map[string]string        `json:"weights"`
	VerifiedAt   int64                    `json:"verified_at"`
}

var receiptID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)

func (s *Service) verifiedAssets(b domain.WorkloadBuild) (*domain.PreparedAssets, error) {
	errBad := fmt.Errorf("%w: require fresh CPU verification of volume, runtime and weights", domain.ErrInvalidConfig)
	id, engine := b.Target.ConnectionID, b.Runtime.Engine
	if !filepath.IsAbs(s.preparedDir) || !receiptID.MatchString(id) || !receiptID.MatchString(engine) {
		return nil, errBad
	}
	base := filepath.Join(s.preparedDir, id+"-"+engine)
	limit := int64(16384)
	if _, ok := portableCatalog.Models[engine]; ok {
		limit = 128 << 10
	}
	if _, err := os.Lstat(base + ".running"); !os.IsNotExist(err) {
		return nil, errBad
	}
	path := base + ".json"
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errBad
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, errBad
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) > limit || !json.Valid(raw) {
		return nil, errBad
	}
	var r preparationReceipt
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	now := time.Now().Unix()
	if decoder.Decode(&r) != nil || r.ConnectionID != id || r.Engine != engine || r.Image != b.Target.Image || r.VerifiedAt > now || r.VerifiedAt < now-900 || len(r.Weights) == 0 {
		return nil, errBad
	}
	manifest, size, weights := recipe(engine)
	if _, ok := portableCatalog.Models[engine]; ok {
		manifest, size, weights = s.portable[engine].recipe(engine)
		if r.ImageRuntime == "" {
			return nil, errBad
		}
	}
	if manifest == "" || r.Manifest != manifest || r.WeightBytes != size || !reflect.DeepEqual(r.Weights, weights) ||
		!reflect.DeepEqual(b.Blueprint.Weights, weights) || r.Platform != b.Target.Driver || r.Region != b.Target.Region {
		return nil, errBad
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
	if err != nil {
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

// Credentials are only compared locally. Rotation requires independent CPU
// verification, even if the replacement account uses the same volume name.
func accountDigest(connection, identity string) string {
	return sourceHash([]byte(connection + "\n" + identity))
}
