package compute

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pluginrt"
	"github.com/RelayMux/relaymux/plugins"
)

func TestModalCatalogContracts(t *testing.T) {
	adapters, err := plugins.ListBuiltin()
	if err != nil {
		t.Fatal(err)
	}
	expectedV1 := strings.Fields("ace-step-1-5 lokarts-cv-onnx yue2 sheetsage2 voxcpm2 indextts25 video-dub-media video-lipsync-tbdub minimax-music-3 flashvsr-video minimax-h3-lite minimax-h3-highspeed minimax-h3 seedvr2-upscale ming-image-design-layer qwen-image-layered comfyui-workflow-starter vllm-serverless-llm")
	expectedIDs := make([]string, 0, len(expectedV1)+2)
	for _, slug := range expectedV1 {
		expectedIDs = append(expectedIDs, "art-modal-"+slug+"-v1")
	}
	expectedIDs = append(expectedIDs, "art-modal-comfyui-workflow-starter-v2", "art-modal-vllm-serverless-llm-v2")
	arts := BuiltinArtifacts()
	if len(arts) != len(expectedIDs) {
		t.Fatalf("got %d artifacts, want %d", len(arts), len(expectedIDs))
	}
	for _, id := range expectedIDs {
		i := slices.IndexFunc(arts, func(a domain.ComputeArtifact) bool { return a.ID == id })
		if i < 0 {
			t.Fatalf("missing %s", id)
		}
		a := arts[i]
		bundle, err := trustedModalBundle(a)
		if err != nil {
			t.Fatal(err)
		}
		if id == "art-modal-ace-step-1-5-v1" && a.ArtifactSHA256 != "f084e37e6fe02e04c157fa473a515e7553b20c578d3e176a3356dbe830f76252" {
			t.Errorf("unexpected ACE-Step digest %s", a.ArtifactSHA256)
		}
		if id == "art-modal-lokarts-cv-onnx-v1" {
			source := string(bundle.source)
			for _, alias := range []string{"ben2", "sam2", "depth", "ocr", "{ben2,sam2,depth,ocr}"} {
				path := "/v1/cv/" + alias
				if strings.Contains(source, path) {
					t.Errorf("%s source still advertises unregistered route %q", id, path)
				}
			}
		}
		if a.Modality == domain.ModalityLLM {
			if a.ProtocolPluginID != "" || bundle.spec.Endpoint != "/v1/chat/completions" {
				t.Errorf("invalid chat endpoint for %s", id)
			}
		} else {
			index := slices.IndexFunc(adapters, func(p plugins.BuiltinPlugin) bool { return p.ID == a.ProtocolPluginID })
			if index < 0 {
				t.Fatalf("missing adapter for %s", id)
			}
			var manifest pluginrt.Manifest
			if err := json.Unmarshal([]byte(adapters[index].ManifestJSON), &manifest); err != nil {
				t.Fatal(err)
			}
			if manifest.Modality != a.Modality || !slices.Contains(manifest.Endpoints, bundle.spec.Endpoint) {
				t.Errorf("adapter mismatch for %s", id)
			}
		}
		a.RuntimeSpecJSON = strings.Replace(a.RuntimeSpecJSON, bundle.spec.ArtifactFile, "../external.py", 1)
		if _, err := trustedModalBundle(a); !errors.Is(err, domain.ErrInvalidConfig) {
			t.Errorf("accepted modified runtime for %s", id)
		}
	}
	lite := arts[slices.IndexFunc(arts, func(a domain.ComputeArtifact) bool { return a.ID == "art-modal-minimax-h3-lite-v1" })]
	lite.ID = "art-modal-minimax-h3-v1"
	if _, err := trustedModalBundle(lite); !errors.Is(err, domain.ErrInvalidConfig) {
		t.Error("accepted another tier with the same script digest")
	}
}

func TestModalCatalogPublish(t *testing.T) {
	ctx := context.Background()
	st, _, svc, conn, _ := setupComputeTestEnv(t, NewFakeDriver("https://worker.test", ""))
	actor := domain.Actor{UserID: "admin-test", IP: "127.0.0.1"}
	for _, bundle := range modalBundles {
		a, spec := bundle.artifact, bundle.spec
		t.Run(a.ID, func(t *testing.T) {
			if _, err := st.UpsertComputeArtifact(ctx, a); err != nil {
				t.Fatal(err)
			}
			dep, err := st.CreateComputeDeployment(ctx, actor, domain.ComputeDeployment{
				Slug: a.ID, ConnectionID: conn.ID, ArtifactID: a.ID, Driver: a.Driver, AppName: "rm-" + a.ID,
				BaseURL: "https://worker.test", HealthStatus: "healthy", LifecycleState: domain.ComputeStateHealthy,
			})
			if err != nil {
				t.Fatal(err)
			}
			req := PublishRequest{ModelID: spec.ModelID, FixedMicro: 1000000,
				CostSpecJSON: `{"v":1,"currency":"USD","items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":150000}]}]}`}
			if spec.AccessMode == domain.AccessWhitelistOnly {
				req.AccessMode = domain.AccessPublic
				if _, err := svc.Publish(ctx, actor, dep.ID, req); !errors.Is(err, domain.ErrInvalidConfig) {
					t.Fatalf("expected public rejection, got %v", err)
				}
				req.AccessMode = domain.AccessWhitelistOnly
			}
			if spec.CommercialUseAllowed != nil && !*spec.CommercialUseAllowed {
				if _, err := svc.Publish(ctx, actor, dep.ID, req); !errors.Is(err, domain.ErrInvalidConfig) {
					t.Fatalf("expected paid rejection, got %v", err)
				}
				req.BillingMode = domain.BillingItems
				req.FixedMicro = 0
				req.RetailSpecJSON = `{"v":1,"items":[{"meter":"calls","basis":1,"tiers":[{"price_micro":0}]}]}`
				req.AllowLossyFailover = true
			}
			pub, err := svc.Publish(ctx, actor, dep.ID, req)
			if err != nil {
				t.Fatal(err)
			}
			if pub.Route.PluginID != a.ProtocolPluginID || pub.Route.UpstreamModel != spec.ModelID {
				t.Fatal("incorrect adapter or upstream model")
			}
			if a.Modality == domain.ModalityImage && !strings.Contains(pub.Route.PluginConfigJSON, spec.Endpoint) {
				t.Error("image endpoint not bound")
			}
			if spec.Endpoint == "/v1/audio/music/transcriptions" {
				caps, err := domain.ParseMusicTranscriptionCapabilities(pub.Model.CapabilitiesJSON)
				if err != nil || caps == nil || caps.MaxUploadBytes != domain.DefaultTranscriptionMaxUploadBytes || len(caps.OutputFormats) != 8 {
					t.Fatalf("sheetsage2 publish missing default music_transcription capabilities: %q err=%v", pub.Model.CapabilitiesJSON, err)
				}
			}
		})
	}
}
