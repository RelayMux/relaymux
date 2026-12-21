package api

import (
	"encoding/base64"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/pluginrt"
)

func (s *Server) handleAudioSpeech(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityAudio, "/v1/audio/speech", false)
}

func (s *Server) handleAudioGenerations(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityAudio, "/v1/audio/generations", true)
}

func wantsSpeechJSON(r *http.Request) bool {
	var jsonQuality, audioQuality float64
	for _, header := range r.Header.Values("Accept") {
		for _, item := range strings.Split(header, ",") {
			kind, params, err := mime.ParseMediaType(strings.TrimSpace(item))
			if err != nil {
				continue
			}
			quality := float64(1)
			if raw := params["q"]; raw != "" {
				quality, err = strconv.ParseFloat(raw, 64)
				if err != nil || quality < 0 || quality > 1 {
					continue
				}
			}
			if kind == "application/json" {
				jsonQuality = max(jsonQuality, quality)
			} else if strings.HasPrefix(kind, "audio/") || kind == "application/octet-stream" {
				audioQuality = max(audioQuality, quality)
			}
		}
	}
	return jsonQuality > 0 && jsonQuality >= audioQuality
}

func (s *Server) handleAudioTranslations(w http.ResponseWriter, r *http.Request) {
	s.handleMultimodalSubmit(w, r, domain.ModalityAudio, "/v1/audio/translations", false)
}

func isTranscription(path string) bool {
	return path == "/v1/audio/transcriptions" || path == "/v1/audio/translations"
}

func writeTranscription(w http.ResponseWriter, request, result map[string]any) {
	format, _ := request["response_format"].(string)
	output, _ := result["text"].(string)
	switch format {
	case "text":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = io.WriteString(w, output)
	case "verbose_json":
		writeJSON(w, http.StatusOK, result)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"text": output})
	}
}

func parseMediaMultipart(r *http.Request) (map[string]any, error) {
	parts, err := r.MultipartReader()
	if err != nil {
		return nil, domain.ErrInvalidConfig
	}
	form := pluginrt.MultipartInput{Fields: map[string][]string{}}
	out := map[string]any{}
	var images []string
	seenValues := map[string]bool{}
	for count := 0; ; count++ {
		p, err := parts.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil || count >= 256 || p.FormName() == "" || strings.HasPrefix(p.FormName(), "_") {
			return nil, domain.ErrInvalidConfig
		}
		name, filename := p.FormName(), p.FileName()
		limit := int64(maxMultimodalBodyBytes)
		if filename == "" {
			limit = 1 << 20
		}
		raw, err := io.ReadAll(io.LimitReader(p, limit+1))
		_ = p.Close()
		if err != nil || int64(len(raw)) > limit {
			return nil, domain.ErrInvalidConfig
		}
		if filename == "" {
			if !seenValues[name] {
				out[name] = string(raw)
				seenValues[name] = true
			}
			switch name {
			case "async", "webhook_url", "webhook_secret":
			default:
				form.Fields[name] = append(form.Fields[name], string(raw))
			}
			continue
		}
		kind := p.Header.Get("Content-Type")
		detected := http.DetectContentType(raw)
		if kind == "" {
			kind = detected
		}
		data := base64.StdEncoding.EncodeToString(raw)
		switch name {
		case "file":
			if out["file_base64"] != nil {
				return nil, domain.ErrInvalidConfig
			}
			out["file_base64"] = data
		case "image", "image[]", "mask", "input_reference":
			switch detected {
			case "image/png", "image/jpeg", "image/gif", "image/webp":
			default:
				return nil, domain.ErrInvalidConfig
			}
			kind = detected
			uri := "data:" + detected + ";base64," + data
			if name == "image" || name == "image[]" {
				images = append(images, uri)
			} else {
				if out[name] != nil {
					return nil, domain.ErrInvalidConfig
				}
				out[name] = uri
			}
		default:
			return nil, domain.ErrInvalidConfig
		}
		form.Files = append(form.Files, pluginrt.MultipartFile{FieldName: name, Filename: filename, ContentType: kind, DataBase64: data})
	}
	if len(images) > 14 {
		return nil, domain.ErrInvalidConfig
	}
	if len(images) > 0 {
		out["image"] = images
	}
	if err := pluginrt.ValidateMultipart(&form); err != nil {
		return nil, err
	}
	if value, exists := out["async"]; exists {
		async, err := strconv.ParseBool(value.(string))
		if err != nil {
			return nil, domain.ErrInvalidConfig
		}
		out["async"] = async
	}
	out["_multipart"] = form
	return out, nil
}
