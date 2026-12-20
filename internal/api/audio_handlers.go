package api

import (
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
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
