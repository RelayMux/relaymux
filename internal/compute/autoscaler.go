package compute

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/domain"
)

type scaledownWorker struct{ class, method string }

var scaledownWorkers = map[string]scaledownWorker{
	"minimax_h3.py":              {"MiniMaxH3Worker", "generate"},
	"ace_step_15.py":             {"AceStep15Worker", "generate_music_job"},
	"yue2_music.py":              {"YuE2MusicWorker", "generate_music_job"},
	"sheetsage2.py":              {"SheetSage2Worker", "transcribe_job"},
	"tts_voxcpm2.py":             {"VoxCPM2Worker", "synthesize_speech_job"},
	"tts_indextts25.py":          {"IndexTTS25Worker", "synthesize_speech_job"},
	"video_dub_media.py":         {"DubPrepWorker", "prep_video_job"},
	"video_lipsync_tbdub.py":     {"TBDubLipSyncWorker", "lipsync_video_job"},
	"minimax_music3.py":          {"MiniMaxMusic3Worker", "generate_music_job"},
	"flashvsr_video_upscale.py":  {"FlashVSRVideoWorker", "upscale_video"},
	"lokarts_cv_onnx.py":         {"LokartsCvOnnxWorker", "run_ben2"},
	"ming_image_design_layer.py": {"MingDesignLayerWorker", "split_layers"},
	"qwen_image_layered.py":      {"QwenImageLayeredWorker", "split_layers"},
	"seedvr2_upscale.py":         {"SeedVR2Worker", "upscale"},
	"comfyui_workflow.py":        {"ComfyUiWorker", "run_workflow"},
	"comfyui_workflow_v2.py":     {"ComfyUiWorker", "run_workflow"},
	"vllm_serverless.py":         {"VllmWorker", "chat"},
	"vllm_serverless_v2.py":      {"VllmWorker", "chat"},
	"relaymux_asgi.py":           {"Worker", "run_job"},
}

type scaledownTarget struct {
	scaledownWorker
	defaultWindow    int
	applyAfterDeploy bool
}

type scaledownDriver interface {
	scaledownTarget(domain.ComputeArtifact, *domain.WorkloadBuild) (scaledownTarget, error)
	readOrUpdateScaledown(context.Context, DriverContext, domain.ComputeDeployment, scaledownWorker, *int) (int, error)
}

type ScaledownView struct {
	ArtifactDefaultScaledownWindow *int   `json:"artifact_default_scaledown_window,omitempty"`
	EffectiveScaledownWindow       *int   `json:"effective_scaledown_window,omitempty"`
	ScaledownSource                string `json:"scaledown_source,omitempty"`
	ScaledownSupportsHotUpdate     bool   `json:"scaledown_supports_hot_update"`
}

func (s *Service) deploymentScaledownTarget(ctx context.Context, d domain.ComputeDeployment) (scaledownTarget, error) {
	if s == nil {
		return scaledownTarget{}, domain.ErrUnsupportedAction
	}
	driver, ok := s.registry.Get(d.Driver)
	scaler, supported := driver.(scaledownDriver)
	if !ok || !supported {
		return scaledownTarget{}, domain.ErrUnsupportedAction
	}
	a, err := s.store.GetComputeArtifact(ctx, d.ArtifactID)
	if err != nil {
		return scaledownTarget{}, err
	}
	if strings.HasPrefix(a.ID, "build-") {
		b, err := s.store.WorkloadBuild(ctx, a)
		if err != nil {
			return scaledownTarget{}, err
		}
		return scaler.scaledownTarget(a, &b)
	}
	return scaler.scaledownTarget(a, nil)
}

func (s *Service) DeploymentScaledownView(ctx context.Context, d domain.ComputeDeployment) ScaledownView {
	target, err := s.deploymentScaledownTarget(ctx, d)
	if err != nil {
		return ScaledownView{}
	}
	desired, source := target.defaultWindow, "inherited"
	if d.ScaledownWindowOverride != nil {
		desired, source = *d.ScaledownWindowOverride, "override"
	}
	return ScaledownView{&target.defaultWindow, &desired, source, true}
}

type scaledownAction int

const (
	saveScaledown scaledownAction = iota
	applyScaledown
	readScaledown
	confirmDeploymentScaledown
)

func (s *Service) UpdateScaledownWindow(ctx context.Context, actor domain.Actor, id string, override *int) (domain.ComputeDeployment, error) {
	if override != nil && !domain.ValidScaledownWindow(*override) {
		return domain.ComputeDeployment{}, fmt.Errorf("%w: scaledown window must be between 2 and 3600 seconds", domain.ErrInvalidConfig)
	}
	return s.changeScaledown(ctx, actor, id, saveScaledown, override)
}

func (s *Service) SyncScaledownWindow(ctx context.Context, actor domain.Actor, id string) (domain.ComputeDeployment, error) {
	return s.changeScaledown(ctx, actor, id, applyScaledown, nil)
}

func (s *Service) ReadScaledownWindow(ctx context.Context, actor domain.Actor, id string) (domain.ComputeDeployment, error) {
	return s.changeScaledown(ctx, actor, id, readScaledown, nil)
}

func (s *Service) changeScaledown(ctx context.Context, actor domain.Actor, id string, action scaledownAction, override *int) (d domain.ComputeDeployment, err error) {
	if !s.Enabled() {
		return d, domain.ErrComputeDisabled
	}
	d, err = s.store.GetComputeDeployment(ctx, id, false)
	if err != nil {
		return d, err
	}
	target, err := s.deploymentScaledownTarget(ctx, d)
	if err != nil {
		return d, err
	}
	release, err := s.store.ClaimDeploymentScaledown(ctx, d.ID)
	if err != nil {
		return d, err
	}
	defer func() { err = errors.Join(err, release()) }()
	d, err = s.store.GetComputeDeployment(ctx, d.ID, false)
	if err != nil {
		return d, err
	}
	active := d.RemoteAppID != "" && (d.LifecycleState == domain.ComputeStateDeployed ||
		d.LifecycleState == domain.ComputeStateHealthy || d.LifecycleState == domain.ComputeStatePublished)
	if !active && (action != saveScaledown || d.LifecycleState == domain.ComputeStateDeploying || d.LifecycleState == domain.ComputeStateDraining) {
		return d, domain.ErrConflict
	}
	if action == saveScaledown || action == applyScaledown {
		if action == saveScaledown {
			d.ScaledownWindowOverride = override
		}
		d.ScaledownSyncStatus, d.ScaledownSyncError = domain.ScaledownPending, ""
		if !active && d.ScaledownWindowOverride == nil {
			d.ScaledownSyncStatus = domain.ScaledownInherited
		}
		d, err = s.store.UpdateDeploymentScaledown(ctx, actor, d)
		if err != nil || !active {
			return d, err
		}
	}
	desired := target.defaultWindow
	if d.ScaledownWindowOverride != nil {
		desired = *d.ScaledownWindowOverride
	}
	var apply *int
	if action == saveScaledown || action == applyScaledown ||
		action == confirmDeploymentScaledown && target.applyAfterDeploy && d.ScaledownWindowOverride != nil {
		apply = &desired
	}
	observation, remoteErr := s.observeScaledown(ctx, d, target.scaledownWorker, apply)
	if remoteErr != nil {
		d.ScaledownSyncStatus, d.ScaledownSyncError = domain.ScaledownFailed, remoteErr.Error()
	} else {
		now := s.nowFn()
		d.ScaledownWindowObserved, d.ScaledownSyncedAt = &observation, &now
		switch {
		case observation != desired:
			d.ScaledownSyncStatus, d.ScaledownSyncError = domain.ScaledownMismatch, "GPU worker readback differs from the desired window"
		case action != readScaledown || d.ScaledownSyncStatus == domain.ScaledownSynced:
			d.ScaledownSyncStatus, d.ScaledownSyncError = domain.ScaledownSynced, ""
		}
	}
	saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.store.UpdateDeploymentScaledown(saveCtx, actor, d)
}

func (s *Service) observeScaledown(ctx context.Context, d domain.ComputeDeployment, worker scaledownWorker, apply *int) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	conn, dc, driver, err := s.resolveDriverContext(ctx, d.ConnectionID)
	if err != nil {
		return 0, errors.New("The bound connection or its configured egress is unavailable")
	}
	scaler, ok := driver.(scaledownDriver)
	if !ok || conn.ID != d.ConnectionID || driver.Type() != d.Driver {
		return 0, errors.New("The bound connection does not support GPU autoscaler settings")
	}
	return scaler.readOrUpdateScaledown(ctx, dc, d, worker, apply)
}

func (s *Service) confirmScaledownAfterDeploy(ctx context.Context, actor domain.Actor, d domain.ComputeDeployment) domain.ComputeDeployment {
	fresh, err := s.changeScaledown(ctx, actor, d.ID, confirmDeploymentScaledown, nil)
	if err == nil {
		return fresh
	}
	if !errors.Is(err, domain.ErrUnsupportedAction) {
		s.logger.Warn("could not record GPU autoscaler readback", "deployment_id", d.ID)
	}
	return d
}
