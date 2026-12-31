package dubbing

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"sync"
)

// returning an editable DubScript for optional human-in-the-loop review.
func (o *Orchestrator) PrepareScript(ctx context.Context, req PrepareRequest) (*DubScript, error) {
	if o == nil || o.Media == nil {
		return nil, fmt.Errorf("dubbing orchestrator requires MediaClient")
	}
	srcURI := strings.TrimSpace(req.SourceVideoURI)
	if srcURI == "" {
		if len(req.SourceVideoBytes) == 0 {
			return nil, fmt.Errorf("PrepareScript requires SourceVideoBytes or SourceVideoURI")
		}
		filename := strings.TrimSpace(req.SourceFilename)
		if filename == "" {
			filename = "source.mp4"
		}
		ct := strings.TrimSpace(req.SourceContentType)
		if ct == "" {
			ct = "video/mp4"
		}
		var err error
		srcURI, err = o.Media.UploadInput(ctx, filename, ct, req.SourceVideoBytes)
		if err != nil {
			return nil, fmt.Errorf("stage 1 input upload failed: %w", err)
		}
	}

	prepRes, err := o.Media.Prep(ctx, PrepRequest{
		SourceVideoURI: srcURI,
		SourceLanguage: req.SourceLanguage,
		MaxSpeakers:    req.MaxSpeakers,
	})
	if err != nil {
		return nil, fmt.Errorf("stage 1 prep failed: %w", err)
	}

	srcLang := normalizeLangCode(req.SourceLanguage)
	if srcLang == "" || srcLang == "auto" {
		srcLang = normalizeLangCode(prepRes.DetectedLanguage)
	}
	targetLang := normalizeLangCode(req.TargetLanguage)
	if targetLang == "" {
		targetLang = srcLang
	}

	lines := make([]DubLine, 0, len(prepRes.Segments))
	retried := false
	if o.Translator != nil && len(prepRes.Segments) > 0 {
		trRes, err := o.Translator.Translate(ctx, TranslateRequest{
			SourceLanguage: srcLang,
			TargetLanguage: targetLang,
			StyleHint:      req.StyleHint,
			Glossary:       req.Glossary,
			Segments:       prepRes.Segments,
		})
		if err != nil {
			return nil, fmt.Errorf("stage 2 equal-length translation failed: %w", err)
		}
		retried = trRes.RetriedForBudget
		segAssetByIdx := make(map[int]string, len(prepRes.Segments))
		for _, s := range prepRes.Segments {
			segAssetByIdx[s.Idx] = s.SegAsset
		}
		for _, ts := range trRes.Segments {
			lines = append(lines, DubLine{
				Idx:             ts.Idx,
				SpeakerID:       ts.SpeakerID,
				StartS:          ts.StartS,
				EndS:            ts.EndS,
				SlotMS:          ts.SlotMS,
				SourceText:      ts.SourceText,
				FixedSourceText: ts.FixedSourceText,
				TargetText:      ts.TargetText,
				EmotionHint:     ts.EmotionHint,
				SegAsset:        segAssetByIdx[ts.Idx],
				TargetBudget:    ts.TargetBudget,
				BudgetUnit:      ts.BudgetUnit,
				EstimatedUnits:  ts.EstimatedUnits,
				WithinBudget:    ts.WithinBudget,
			})
		}
	} else {
		for _, s := range prepRes.Segments {
			b, u := ComputeSlotBudget(s.SlotMS, targetLang)
			est := CountSpeakingUnits(s.Text, targetLang)
			lines = append(lines, DubLine{
				Idx:             s.Idx,
				SpeakerID:       s.SpeakerID,
				StartS:          s.StartS,
				EndS:            s.EndS,
				SlotMS:          s.SlotMS,
				SourceText:      s.Text,
				FixedSourceText: s.Text,
				TargetText:      s.Text,
				SegAsset:        s.SegAsset,
				TargetBudget:    b,
				BudgetUnit:      u,
				EstimatedUnits:  est,
				WithinBudget:    IsWithinSlotBudget(est, b),
			})
		}
	}

	return &DubScript{
		PrepJobID:        prepRes.PrepJobID,
		SourceLanguage:   srcLang,
		TargetLanguage:   targetLang,
		DurationMS:       prepRes.DurationMS,
		Separator:        prepRes.Separator,
		RetriedForBudget: retried,
		Speakers:         prepRes.Speakers,
		Lines:            lines,
	}, nil
}

// RenderFromScript runs Stage 3 (bounded-concurrent TTS with per-speaker voice clones +
// optional direct emo_audio & target_duration_ms slot locking) and Stage 4 (pure-CPU Mix).
func (o *Orchestrator) RenderFromScript(ctx context.Context, script *DubScript, opts RenderOptions) (*DubResult, error) {
	if o == nil || o.Media == nil {
		return nil, fmt.Errorf("dubbing orchestrator requires MediaClient")
	}
	if script == nil || strings.TrimSpace(script.PrepJobID) == "" {
		return nil, fmt.Errorf("RenderFromScript requires a prepared DubScript with PrepJobID")
	}
	if len(script.Lines) == 0 {
		return nil, fmt.Errorf("DubScript contains no dialogue lines")
	}

	defaultEngine, err := o.resolveEngine(opts.TTSEngine)
	if err != nil {
		return nil, err
	}

	useEmoAudio := true
	if opts.UseSourceEmoAudio != nil {
		useEmoAudio = *opts.UseSourceEmoAudio
	}
	defaultEmoAlpha := opts.DefaultEmoAlpha
	if defaultEmoAlpha <= 0 || defaultEmoAlpha > 1.0 {
		defaultEmoAlpha = 0.85
	}

	// Fetch each unique speaker's reference WAV once so multi-line scenes never re-download speaker refs.
	speakerAssetByID := make(map[string]string, len(script.Speakers))
	for _, sp := range script.Speakers {
		speakerAssetByID[sp.SpeakerID] = sp.RefAsset
	}
	speakerRefB64 := make(map[string]string, len(script.Speakers))
	activeIndices := make([]int, 0, len(script.Lines))
	for i, line := range script.Lines {
		if line.Skip || strings.TrimSpace(line.TargetText) == "" {
			continue
		}
		activeIndices = append(activeIndices, i)
		if _, cached := speakerRefB64[line.SpeakerID]; !cached {
			assetName := speakerAssetByID[line.SpeakerID]
			if assetName != "" {
				wavBytes, fetchErr := o.Media.FetchAsset(ctx, script.PrepJobID, assetName)
				if fetchErr != nil {
					return nil, fmt.Errorf("fetch speaker ref %s (%s): %w", line.SpeakerID, assetName, fetchErr)
				}
				speakerRefB64[line.SpeakerID] = "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wavBytes)
			}
		}
	}
	if len(activeIndices) == 0 {
		return nil, fmt.Errorf("all dialogue lines were skipped or empty")
	}

	maxConc := o.MaxTTSConcurrency
	if maxConc <= 0 {
		maxConc = 3
	}
	if maxConc > len(activeIndices) {
		maxConc = len(activeIndices)
	}

	type lineOutcome struct {
		mixSeg     MixSegmentInput
		slotLocked bool
		err        error
	}
	outcomes := make([]lineOutcome, len(activeIndices))
	sem := make(chan struct{}, maxConc)
	var wg sync.WaitGroup
	renderCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	ttsLang := strings.ToUpper(normalizeLangCode(script.TargetLanguage))
	if ttsLang == "" {
		ttsLang = "AUTO"
	}

	for pos, lineIdx := range activeIndices {
		wg.Add(1)
		go func(slotPos int, idxInScript int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-renderCtx.Done():
				outcomes[slotPos].err = renderCtx.Err()
				return
			}

			line := script.Lines[idxInScript]
			engine := defaultEngine
			if line.OverrideEngine != "" && line.OverrideEngine != TTSEngineAuto {
				resolved, rErr := o.resolveEngine(line.OverrideEngine)
				if rErr != nil {
					outcomes[slotPos].err = rErr
					cancel()
					return
				}
				engine = resolved
			}
			client := o.speechClientFor(engine)
			refDataURI := speakerRefB64[line.SpeakerID]
			normLoud := false

			synthReq := SpeechSynthRequest{
				Model:             string(engine),
				Input:             strings.TrimSpace(line.TargetText),
				Language:          ttsLang,
				ReferenceAudio:    refDataURI,
				ResponseFormat:    "wav",
				NormalizeLoudness: &normLoud,
			}

			if engine == TTSEngineIndexTTS25 {
				if line.SlotMS >= 500 {
					td := line.SlotMS
					synthReq.TargetDurationMS = &td
				}
				if line.DurationFactor != nil {
					df := *line.DurationFactor
					synthReq.DurationFactor = &df
				}
				if useEmoAudio && strings.TrimSpace(line.SegAsset) != "" {
					segWav, fErr := o.Media.FetchAsset(renderCtx, script.PrepJobID, line.SegAsset)
					if fErr != nil {
						outcomes[slotPos].err = fmt.Errorf("fetch segment emo_audio idx=%d (%s): %w", line.Idx, line.SegAsset, fErr)
						cancel()
						return
					}
					synthReq.EmoAudio = "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(segWav)
					alpha := defaultEmoAlpha
					if line.EmoAlpha != nil {
						alpha = *line.EmoAlpha
					}
					synthReq.EmoAlpha = &alpha
				} else if strings.TrimSpace(line.EmotionHint) != "" {
					synthReq.Instructions = strings.TrimSpace(line.EmotionHint)
				}
			} else {
				// VoxCPM2: controllable clone via instructions + reference_audio
				if strings.TrimSpace(line.EmotionHint) != "" {
					synthReq.Instructions = strings.TrimSpace(line.EmotionHint)
				}
			}

			synthRes, sErr := client.Synthesize(renderCtx, synthReq)
			if sErr != nil {
				outcomes[slotPos].err = fmt.Errorf("stage 3 TTS (%s) failed on line %d: %w", engine, line.Idx, sErr)
				cancel()
				return
			}
			outcomes[slotPos] = lineOutcome{
				mixSeg: MixSegmentInput{
					Idx:      line.Idx,
					StartS:   line.StartS,
					EndS:     line.EndS,
					Text:     strings.TrimSpace(line.TargetText),
					AudioB64: base64.StdEncoding.EncodeToString(synthRes.AudioBytes),
				},
				slotLocked: synthRes.SlotLocked,
			}
		}(pos, lineIdx)
	}
	wg.Wait()

	mixSegments := make([]MixSegmentInput, 0, len(outcomes))
	slotLockedCount := 0
	for _, out := range outcomes {
		if out.err != nil {
			return nil, out.err
		}
		if out.slotLocked {
			slotLockedCount++
		}
		mixSegments = append(mixSegments, out.mixSeg)
	}

	ducking := opts.DuckingDB
	if ducking == 0 {
		ducking = -3.5
	}
	targetLUFS := opts.TargetLUFS
	if targetLUFS == 0 {
		targetLUFS = -14.0
	}
	maxAtempo := opts.MaxAtempo
	if maxAtempo == 0 {
		maxAtempo = 1.15
	}

	mixRes, err := o.Media.Mix(ctx, MixRequest{
		PrepJobID:      script.PrepJobID,
		DubbedSegments: mixSegments,
		DuckingDB:      ducking,
		TargetLUFS:     targetLUFS,
		MaxAtempo:      maxAtempo,
		EmitSRT:        opts.EmitSRT,
	})
	if err != nil {
		return nil, fmt.Errorf("stage 4 mix failed: %w", err)
	}

	result := &DubResult{
		PrepJobID:       script.PrepJobID,
		MixJobID:        mixRes.MixJobID,
		TTSEngine:       defaultEngine,
		DurationMS:      mixRes.DurationMS,
		MaxAbsDriftMS:   mixRes.MaxAbsDriftMS,
		AllFitSlot:      mixRes.AllFitSlot,
		Slots:           mixRes.Slots,
		TotalTTSCalls:   len(mixSegments),
		SlotLockedCount: slotLockedCount,
		ContentPath:     mixRes.ContentPath,
		SubtitlesPath:   mixRes.SubtitlesPath,
		Script:          script,
	}

	if opts.EnableLipSync {
		if o.LipSync == nil {
			return nil, fmt.Errorf("stage 5 lip-sync requested but LipSyncClient is not configured")
		}
		lsReq := opts.LipSync
		if strings.TrimSpace(lsReq.SourceVideoURI) == "" && strings.TrimSpace(lsReq.SourceVideoB64) == "" {
			if strings.TrimSpace(mixRes.OutputVideoURI) != "" {
				lsReq.SourceVideoURI = strings.TrimSpace(mixRes.OutputVideoURI)
			} else {
				mixedMP4, err := o.Media.FetchOutputVideo(ctx, mixRes.MixJobID)
				if err != nil {
					return nil, fmt.Errorf("fetch stage 4 mixed video for stage 5 lip-sync: %w", err)
				}
				uploadedURI, err := o.LipSync.UploadInput(ctx, mixRes.MixJobID+".mp4", "video/mp4", mixedMP4)
				if err != nil {
					return nil, fmt.Errorf("upload stage 4 mixed video to lip-sync worker: %w", err)
				}
				lsReq.SourceVideoURI = uploadedURI
			}
		}
		lsRes, err := o.LipSync.LipSync(ctx, lsReq)
		if err != nil {
			return nil, fmt.Errorf("stage 5 TBDub lip-sync failed: %w", err)
		}
		result.LipSyncJobID = lsRes.LipSyncJobID
		result.LipSync = &lsRes
		result.ContentPath = lsRes.ContentPath
		if lsRes.DurationMS > 0 {
			result.DurationMS = lsRes.DurationMS
		}
	}

	if opts.FetchArtifacts {
		var mp4 []byte
		if result.LipSyncJobID != "" && o.LipSync != nil {
			mp4, err = o.LipSync.FetchOutputVideo(ctx, result.LipSyncJobID)
		} else {
			mp4, err = o.Media.FetchOutputVideo(ctx, mixRes.MixJobID)
		}
		if err != nil {
			return nil, fmt.Errorf("fetch final dubbed video: %w", err)
		}
		result.VideoBytes = mp4
		if opts.EmitSRT {
			srt, err := o.Media.FetchSubtitles(ctx, mixRes.MixJobID)
			if err != nil {
				return nil, fmt.Errorf("fetch final SRT subtitles: %w", err)
			}
			result.SubtitlesSRT = srt
		}
	}

	return result, nil
}

// Execute runs all 4 stages end-to-end without manual script edits.
func (o *Orchestrator) Execute(ctx context.Context, req ExecuteRequest) (*DubResult, error) {
	script, err := o.PrepareScript(ctx, req.Prepare)
	if err != nil {
		return nil, err
	}
	return o.RenderFromScript(ctx, script, req.Render)
}

func (o *Orchestrator) resolveEngine(requested TTSEngine) (TTSEngine, error) {
	switch requested {
	case "", TTSEngineAuto:
		if o.IndexTTS != nil {
			return TTSEngineIndexTTS25, nil
		}
		if o.VoxCPM != nil {
			return TTSEngineVoxCPM2, nil
		}
		return "", fmt.Errorf("no TTS SpeechClient configured on dubbing orchestrator")
	case TTSEngineIndexTTS25:
		if o.IndexTTS == nil {
			return "", fmt.Errorf("IndexTTS-2.5 SpeechClient is not configured")
		}
		return TTSEngineIndexTTS25, nil
	case TTSEngineVoxCPM2:
		if o.VoxCPM == nil {
			return "", fmt.Errorf("VoxCPM2 SpeechClient is not configured")
		}
		return TTSEngineVoxCPM2, nil
	default:
		return "", fmt.Errorf("unsupported TTS engine %q", requested)
	}
}

func (o *Orchestrator) speechClientFor(engine TTSEngine) SpeechClient {
	if engine == TTSEngineVoxCPM2 {
		return o.VoxCPM
	}
	return o.IndexTTS
}
