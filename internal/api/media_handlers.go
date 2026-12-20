package api

import (
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/media"
)

func (s *Server) handleGetMedia(w http.ResponseWriter, r *http.Request) {
	assetID := r.PathValue("id")
	exp, err := media.ParseExpiry(r.URL.Query().Get("exp"))
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	sig := r.URL.Query().Get("sig")
	opened, err := s.media.VerifyAndOpen(r.Context(), assetID, exp, sig)
	if err != nil {
		writeDomainError(w, "", err, "")
		return
	}
	writeMediaStream(w, r, opened)
}

func (s *Server) writeOwnedMedia(w http.ResponseWriter, r *http.Request, reqID, assetID, userID, taskID, typePrefix string) {
	opened, err := s.media.OpenAssetForUser(r.Context(), assetID, userID)
	if err != nil {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	if opened.Asset.TaskID == nil || *opened.Asset.TaskID != taskID || !strings.HasPrefix(opened.ContentType, typePrefix) {
		_ = opened.Stream.Body.Close()
		writeDomainError(w, domain.ProtocolOpenAIChat, domain.ErrNotFound, reqID)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	writeMediaStream(w, r, opened)
}

func writeMediaStream(w http.ResponseWriter, r *http.Request, opened *media.OpenedAsset) {
	assetID := opened.Asset.ID
	defer func() { _ = opened.Stream.Body.Close() }()

	w.Header().Set("Content-Type", opened.ContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", fmt.Sprintf("private, max-age=%d", opened.CacheMaxAgeSec))
	if opened.ForceAttachment {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, assetID))
	}
	if opened.Stream.ContentLength > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(opened.Stream.ContentLength, 10))
	} else if opened.Asset.SizeBytes > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(opened.Asset.SizeBytes, 10))
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, opened.Stream.Body)
	}
}
