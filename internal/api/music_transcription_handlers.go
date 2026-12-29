package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/RelayMux/relaymux/internal/auth"
	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/multimodal"
	"github.com/RelayMux/relaymux/internal/router"
	"github.com/RelayMux/relaymux/internal/store"
)

const (
	maxTranscriptionFormFieldBytes = 64 << 10 // 64 KiB for non-file fields / JSON body
	transcriptionTransientTTL      = 2 * time.Hour
)

type preparedTranscriptionSubmit struct {
	Model         domain.Model
	OutputFormats []string
	Payload       map[string]any
	Claim         store.RequestClaim
	WebhookURL    string
	WebhookSecret string
	Cleanup       func()
}

func (s *Server) handleCreateMusicTranscription(w http.ResponseWriter, r *http.Request) {
	reqID := newRequestID()

	// 1. Keyless 401 probe guard executes BEFORE parsing body or streaming any upload.
	ac, err := s.auth.AuthenticateAPIKey(r.Context(), r)
	if err != nil {
		s.recordDataPlaneDomainErr(r.Context(), err, false)
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}

	// 2. Transcription requires private S3/R2 custody (fail fast before accepting 128 MiB upload).
	s3Cfg, err := s.media.CheckAvailable(r.Context())
	if err != nil {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusServiceUnavailable, "media_storage_unavailable", "private media storage is not configured", reqID)
		return
	}

	ctRaw := strings.TrimSpace(r.Header.Get("Content-Type"))
	mediaType, _, parseErr := mime.ParseMediaType(ctRaw)
	if parseErr != nil {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "Content-Type must be multipart/form-data or application/json", reqID)
		return
	}

	var (
		prep   *preparedTranscriptionSubmit
		replay *domain.AsyncTask
	)
	switch strings.ToLower(mediaType) {
	case "application/json":
		prep, replay = s.prepareAssetTranscription(w, r, reqID, ac, s3Cfg)
	case "multipart/form-data":
		prep, replay = s.prepareUploadTranscription(w, r, reqID, ac)
	default:
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "Content-Type must be multipart/form-data or application/json", reqID)
		return
	}
	if replay != nil {
		s.writeProjectedTranscription(w, r, http.StatusAccepted, replay.RequestID, ac.User.ID, *replay)
		return
	}
	if prep == nil {
		return
	}
	committed := false
	defer func() {
		if !committed && prep.Cleanup != nil {
			prep.Cleanup()
		}
	}()

	lease, _, _, err := s.acquireModelRateLimit(r.Context(), ac, prep.Model, 0)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	defer lease.Release()

	sessionHash := router.ExtractSessionHash(r.Header, "", "", ac.Key.ID)
	zone := strings.TrimSpace(r.Header.Get("X-RelayMux-Zone"))

	res, err := s.multimodal.Submit(r.Context(), multimodal.SubmitRequest{
		Claim:         prep.Claim,
		RequestID:     reqID,
		Auth:          ac,
		Model:         prep.Model,
		Endpoint:      multimodal.MusicTranscriptionEndpoint,
		Zone:          zone,
		SessionHash:   sessionHash,
		Payload:       prep.Payload,
		WebhookURL:    prep.WebhookURL,
		WebhookSecret: prep.WebhookSecret,
		PreferAsync:   true,
	})
	if errors.Is(err, domain.ErrConflict) && prep.Claim.Key != "" {
		prev, prevErr := s.fullStore.PreviousTask(r.Context(), prep.Claim)
		if prevErr == nil {
			s.writeProjectedTranscription(w, r, http.StatusAccepted, prev.RequestID, ac.User.ID, prev)
			return
		}
		if errors.Is(prevErr, domain.ErrConflict) {
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusConflict, "idempotency_conflict", "Idempotency-Key was already used with a different request payload", reqID)
			return
		}
	}
	if err != nil {
		s.recordEarlyStatusFailure(r.Context(), prep.Model, reqID, err)
		s.recordDataPlaneDomainErr(r.Context(), err, true)
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	s.runtimeOps.RecordRequestOutcome(http.StatusOK, 0)
	committed = true

	if res.FundingSource != "" {
		w.Header().Set("X-RelayMux-Funding-Source", res.FundingSource)
	}
	if res.WalletFallbackNotice {
		w.Header().Set("X-RelayMux-Billing-Notice", "subscription_overage_wallet")
	}
	task, err := s.fullStore.GetAsyncTask(r.Context(), res.Task.ID, false)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	s.writeProjectedTranscription(w, r, http.StatusAccepted, reqID, ac.User.ID, task)
}

func (s *Server) validateTranscriptionModel(ctx context.Context, ac auth.AuthContext, modelID string) (domain.Model, *domain.MusicTranscriptionCapabilities, int, string, string) {
	modelID = strings.TrimSpace(modelID)
	if modelID == "" {
		return domain.Model{}, nil, http.StatusBadRequest, "invalid_request", "model is required"
	}
	model, err := s.fullStore.GetModel(ctx, modelID)
	if err != nil || !model.Enabled || model.Modality != domain.ModalityAudio {
		return domain.Model{}, nil, http.StatusBadRequest, "invalid_model", "requested model is not available for music transcription"
	}
	caps, err := domain.ParseMusicTranscriptionCapabilities(model.CapabilitiesJSON)
	if err != nil || caps == nil {
		return domain.Model{}, nil, http.StatusBadRequest, "invalid_model", "requested model does not declare music_transcription capability"
	}
	if !auth.CheckModelAccess(model, ac.Limits.AllowedModels, ac.Key.AllowedModels) {
		return domain.Model{}, nil, http.StatusForbidden, "model_not_allowed", "key or access tier is not permitted to invoke this model"
	}
	return model, caps, 0, "", ""
}

func buildTranscriptionClaim(apiKeyID, idemKey, modelID string, outputFormats []string, inputType, inputDigest string) (store.RequestClaim, error) {
	sorted := slices.Clone(outputFormats)
	slices.Sort(sorted)
	return store.NewRequestClaim(apiKeyID, multimodal.MusicTranscriptionEndpoint, idemKey, map[string]any{
		"model":                 modelID,
		"sorted_output_formats": sorted,
		"input_type":            inputType,
		"input_digest":          inputDigest,
	})
}

func (s *Server) prepareUploadTranscription(
	w http.ResponseWriter,
	r *http.Request,
	reqID string,
	ac auth.AuthContext,
) (*preparedTranscriptionSubmit, *domain.AsyncTask) {
	mr, err := r.MultipartReader()
	if err != nil {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "invalid multipart/form-data payload", reqID)
		return nil, nil
	}

	var (
		modelID        string
		seenModel      bool
		model          domain.Model
		caps           *domain.MusicTranscriptionCapabilities
		modelValidated bool
		rawFormats     string
		seenFormats    bool
		webhookURL     string
		webhookSecret  string
		nonFileBytes   int64
		seenFile       bool
		tmpFile        *os.File
		tmpPath        string
		fileSize       int64
		fileSHA        string
	)
	cleanupTmp := func() {
		if tmpFile != nil {
			_ = tmpFile.Close()
			tmpFile = nil
		}
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
			tmpPath = ""
		}
	}
	defer cleanupTmp()

	readTextPart := func(p io.Reader) (string, bool) {
		rem := maxTranscriptionFormFieldBytes - nonFileBytes
		if rem < 0 {
			rem = 0
		}
		b, readErr := io.ReadAll(io.LimitReader(p, rem+1))
		if readErr != nil || int64(len(b)) > rem {
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "form fields exceed 64 KiB limit", reqID)
			return "", false
		}
		nonFileBytes += int64(len(b))
		return string(b), true
	}

	for {
		part, nextErr := mr.NextPart()
		if nextErr == io.EOF {
			break
		}
		if nextErr != nil {
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "malformed multipart stream", reqID)
			return nil, nil
		}
		name := part.FormName()
		switch name {
		case "model":
			if seenModel || part.FileName() != "" {
				_ = part.Close()
				writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "duplicate or invalid model field", reqID)
				return nil, nil
			}
			val, ok := readTextPart(part)
			_ = part.Close()
			if !ok {
				return nil, nil
			}
			seenModel = true
			modelID = strings.TrimSpace(val)
			m, c, status, code, msg := s.validateTranscriptionModel(r.Context(), ac, modelID)
			if status != 0 {
				writeProtocolError(w, domain.ProtocolOpenAIChat, status, code, msg, reqID)
				return nil, nil
			}
			if !c.SupportsInputType("upload") {
				writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "model does not support upload input", reqID)
				return nil, nil
			}
			model, caps, modelValidated = m, c, true

		case "output_formats":
			if seenFormats || part.FileName() != "" {
				_ = part.Close()
				writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "duplicate or invalid output_formats field", reqID)
				return nil, nil
			}
			val, ok := readTextPart(part)
			_ = part.Close()
			if !ok {
				return nil, nil
			}
			seenFormats = true
			rawFormats = strings.TrimSpace(val)

		case "webhook_url":
			val, ok := readTextPart(part)
			_ = part.Close()
			if !ok {
				return nil, nil
			}
			webhookURL = strings.TrimSpace(val)

		case "webhook_secret":
			val, ok := readTextPart(part)
			_ = part.Close()
			if !ok {
				return nil, nil
			}
			webhookSecret = strings.TrimSpace(val)

		case "file":
			if seenFile {
				_ = part.Close()
				writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "only a single file field is allowed", reqID)
				return nil, nil
			}
			seenFile = true
			maxBytes := domain.DefaultTranscriptionMaxUploadBytes
			if modelValidated && caps.MaxUploadBytes > 0 {
				maxBytes = caps.MaxUploadBytes
			}
			// If output_formats was already supplied before file, validate it before spooling 128 MiB.
			if modelValidated && seenFormats {
				if _, code, msg := parseAndValidateFormOutputFormats(caps, rawFormats); code != "" {
					_ = part.Close()
					writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, code, msg, reqID)
					return nil, nil
				}
			}

			f, tmpErr := os.CreateTemp("", "rm-tx-in-*")
			if tmpErr != nil {
				_ = part.Close()
				writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusInternalServerError, "internal_error", "failed to allocate upload buffer", reqID)
				return nil, nil
			}
			tmpFile, tmpPath = f, f.Name()

			hasher := sha256.New()
			var (
				buf       [32 << 10]byte
				head      []byte
				checked   bool
				totalRead int64
			)
			for {
				nr, rErr := part.Read(buf[:])
				if nr > 0 {
					totalRead += int64(nr)
					if totalRead > maxBytes {
						_ = part.Close()
						writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusRequestEntityTooLarge, "file_too_large", fmt.Sprintf("audio file exceeds %d byte limit", maxBytes), reqID)
						return nil, nil
					}
					chunk := buf[:nr]
					if !checked {
						need := 4096 - len(head)
						if need > 0 {
							head = append(head, chunk[:min(len(chunk), need)]...)
						}
						if len(head) >= 4096 || rErr == io.EOF {
							checked = true
							if _, reject := sniffAudioMagicEarly(head); reject {
								_ = part.Close()
								writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusUnsupportedMediaType, "unsupported_audio_format", "unsupported audio format; expected wav, flac, or mp3", reqID)
								return nil, nil
							}
						}
					}
					if _, wErr := tmpFile.Write(chunk); wErr != nil {
						_ = part.Close()
						writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusInternalServerError, "internal_error", "failed to buffer uploaded audio", reqID)
						return nil, nil
					}
					_, _ = hasher.Write(chunk)
				}
				if rErr == io.EOF {
					break
				}
				if rErr != nil {
					_ = part.Close()
					writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "interrupted file upload", reqID)
					return nil, nil
				}
			}
			_ = part.Close()
			fileSize = totalRead
			fileSHA = hex.EncodeToString(hasher.Sum(nil))

		default:
			_ = part.Close()
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "unsupported multipart field "+name, reqID)
			return nil, nil
		}
	}

	if !seenModel || !modelValidated {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "model is required", reqID)
		return nil, nil
	}
	if !seenFile || tmpFile == nil {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, "invalid_request", "file is required", reqID)
		return nil, nil
	}
	if fileSize > caps.MaxUploadBytes {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusRequestEntityTooLarge, "file_too_large", fmt.Sprintf("audio file exceeds %d byte limit", caps.MaxUploadBytes), reqID)
		return nil, nil
	}

	var outputFormats []string
	if seenFormats {
		var code, msg string
		outputFormats, code, msg = parseAndValidateFormOutputFormats(caps, rawFormats)
		if code != "" {
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusBadRequest, code, msg, reqID)
			return nil, nil
		}
	} else {
		outputFormats = caps.EffectiveDefaultOutputFormats()
	}

	probed, probeErr := probeUploadedAudioFile(tmpFile, fileSize)
	if probeErr != nil {
		writeProtocolError(w, domain.ProtocolOpenAIChat, probeErr.Status, probeErr.Code, probeErr.Message, reqID)
		return nil, nil
	}
	if !caps.SupportsAudioFormat(probed.Format) {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusUnsupportedMediaType, "unsupported_audio_format", "model does not support "+probed.Format+" audio", reqID)
		return nil, nil
	}
	if probed.DurationMs > 0 && (probed.DurationMs < caps.MinDurationMs || probed.DurationMs > caps.MaxDurationMs) {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusUnprocessableEntity, "duration_out_of_range", fmt.Sprintf("audio duration %dms outside [%d, %d]ms", probed.DurationMs, caps.MinDurationMs, caps.MaxDurationMs), reqID)
		return nil, nil
	}

	claim, err := buildTranscriptionClaim(ac.Key.ID, r.Header.Get("Idempotency-Key"), model.ID, outputFormats, "upload", fileSHA)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return nil, nil
	}
	if prev, found, err := s.fullStore.LookupIdempotencyTask(r.Context(), claim); err != nil {
		if errors.Is(err, domain.ErrConflict) {
			writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusConflict, "idempotency_conflict", "Idempotency-Key was already used with a different request payload", reqID)
			return nil, nil
		}
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return nil, nil
	} else if found {
		return nil, &prev
	}

	if _, err := tmpFile.Seek(0, io.SeekStart); err != nil {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusInternalServerError, "internal_error", "failed to rewind audio upload", reqID)
		return nil, nil
	}
	staged, err := s.media.StageTransientInput(r.Context(), reqID, probed.Ext, probed.ContentType, tmpFile, fileSize, fileSHA, transcriptionTransientTTL)
	if err != nil {
		writeProtocolError(w, domain.ProtocolOpenAIChat, http.StatusServiceUnavailable, "media_storage_unavailable", "failed to stage upload to private media storage", reqID)
		return nil, nil
	}

	payload := map[string]any{
		"input_type":         "upload",
		"input_storage_key":  staged.StorageKey,
		"input_sha256":       fileSHA,
		"input_content_type": probed.ContentType,
		"input_size_bytes":   fileSize,
		"output_formats":     outputFormats,
	}
	if probed.DurationMs > 0 {
		payload["duration_ms"] = probed.DurationMs
	}

	storageKey := staged.StorageKey
	return &preparedTranscriptionSubmit{
		Model:         model,
		OutputFormats: outputFormats,
		Claim:         claim,
		WebhookURL:    webhookURL,
		WebhookSecret: webhookSecret,
		Payload:       payload,
		Cleanup: func() {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = s.media.DeleteTransientInput(cleanCtx, storageKey)
		},
	}, nil
}

func parseAndValidateFormOutputFormats(caps *domain.MusicTranscriptionCapabilities, raw string) ([]string, string, string) {
	if raw == "" {
		return nil, "invalid_request", "output_formats must be a non-empty JSON string array"
	}
	var parsed []string
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return nil, "invalid_request", "output_formats must be a valid JSON string array"
	}
	out, code, err := caps.ValidateRequestedOutputFormats(parsed, true)
	if err != nil {
		return nil, code, err.Error()
	}
	return out, "", ""
}
