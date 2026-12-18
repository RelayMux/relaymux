package compute

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"testing"
)

// Independent release pins taken from ca5fdb4. The runtime hash covers the
// exact compact JSON stored by M8, including each H3 profile's environment.
func TestM9PreserveM8Release(t *testing.T) {
	var pins map[string]struct{ Modality, Plugin, Version, SHA256, Runtime string }
	data, err := os.ReadFile("testdata/m8_artifacts.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(data, &pins); err != nil {
		t.Fatal(err)
	}
	if len(pins) != 13 {
		t.Fatal("incomplete baseline")
	}
	for _, a := range BuiltinArtifacts() {
		p, ok := pins[a.ID]
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(a.RuntimeSpecJSON)))
		if !ok || p.SHA256 != a.ArtifactSHA256 || sum != p.Runtime || a.Version != p.Version || string(a.Modality) != p.Modality || a.ProtocolPluginID != p.Plugin || !a.Enabled {
			t.Errorf("M8 release drift: %s", a.ID)
		}
		delete(pins, a.ID)
	}
	if len(pins) != 0 {
		t.Fatal("missing M8 artifacts", pins)
	}
}
