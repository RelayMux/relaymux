package compute

import (
	"encoding/json"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
)

func TestM92GraphAndAdmission(t *testing.T) {
	a := starter()
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	b := starter()
	b.Graph["5"].Inputs["steps"] = float64(2)
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*domain.Workflow){
		func(w *domain.Workflow) { delete(w.Graph, "2") },
		func(w *domain.Workflow) { n := w.Graph["2"]; n.Class = "Exec"; w.Graph["2"] = n },
		func(w *domain.Workflow) { w.Graph["5"].Inputs["latent_image"] = []any{"5", float64(0)} },
		func(w *domain.Workflow) { w.Graph["6"].Inputs["vae"] = []any{"1", float64(1)} },
		func(w *domain.Workflow) { w.Graph["1"].Inputs["ckpt_name"] = "../../evil" },
		func(w *domain.Workflow) { w.Graph["7"].Inputs["filename_prefix"] = "../bad" },
		func(w *domain.Workflow) { w.Output = "5" },
		func(w *domain.Workflow) { f := w.Fields["width"]; f.Max = 9999; w.Fields["width"] = f },
		func(w *domain.Workflow) { w.Fields["extra"] = w.Fields["seed"] },
	} {
		w := starter()
		change(&w)
		if w.Validate() == nil {
			t.Fatal("accepted bad graph")
		}
	}
	for _, body := range []string{`{"prompt":"ok","graph":{}}`, `{"command":"whoami"}`, `{"prompt":"ok","width":8192}`, `{"prompt":"ok","seed":2.3}`, `{"prompt":"ok","resource":"x"}`, `{"prompt":"file:///etc/passwd"}`} {
		var p map[string]any
		json.Unmarshal([]byte(body), &p)
		if a.CheckInputs(p) == nil {
			t.Fatal(body)
		}
	}
	if err := a.CheckInputs(map[string]any{"prompt": "lake"}); err != nil {
		t.Fatal(err)
	}
}

func TestM92PortableOwnershipAndWeightPins(t *testing.T) {
	a := domain.ComputeDeployment{AppName: "existing", ID: "a", ArtifactID: "build-1"}
	b := a
	b.ID = "b"
	if modalRemoteName(a) == a.AppName || modalRemoteName(a) == modalRemoteName(b) {
		t.Fatal("ambiguous remote ownership")
	}
	a.ArtifactID = "legacy"
	if modalRemoteName(a) != a.AppName {
		t.Fatal("renamed legacy app")
	}
	for _, raw := range []string{`{"../model.safetensors":"e869ac7d6942cb327d68d5ed83a40447aadf20e0c3358d98b2cc9e270db0da26"}`, `{"model.safetensors":"bad"}`} {
		if _, err := WithCheckpoints(raw); err == nil {
			t.Fatal("invalid inventory accepted")
		}
	}
	opt, err := WithCheckpoints(`{"approved.safetensors":"e869ac7d6942cb327d68d5ed83a40447aadf20e0c3358d98b2cc9e270db0da26"}`)
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{}
	opt(svc)
	if len(svc.approvedWeights()) != 2 {
		t.Fatal("lost approved checkpoint")
	}
}
