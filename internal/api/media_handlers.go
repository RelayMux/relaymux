package api

import (
	"errors"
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
	opened, err := s.media.VerifyAndOpenRange(r.Context(), assetID, exp, sig, mediaRangeHeader(r))
	if err != nil {
		writeMediaOpenError(w, r, opened, "", err, "")
		return
	}
	writeMediaStream(w, r, opened)
}

func (s *Server) writeOwnedMedia(w http.ResponseWriter, r *http.Request, reqID, assetID, userID, taskID, typePrefix string) {
	opened, err := s.media.OpenAssetForUserRange(r.Context(), assetID, userID, mediaRangeHeader(r))
	if err != nil && !errors.Is(err, domain.ErrRangeNotSatisfiable) {
		writeDomainError(w, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	if opened.Asset.TaskID == nil || *opened.Asset.TaskID != taskID || !strings.HasPrefix(opened.ContentType, typePrefix) {
		if opened.Stream != nil && opened.Stream.Body != nil {
			_ = opened.Stream.Body.Close()
		}
		writeDomainError(w, domain.ProtocolOpenAIChat, domain.ErrNotFound, reqID)
		return
	}
	w.Header().Set("X-RelayMux-Request-Id", reqID)
	if err != nil {
		writeMediaOpenError(w, r, opened, domain.ProtocolOpenAIChat, err, reqID)
		return
	}
	writeMediaStream(w, r, opened)
}

func mediaRangeHeader(r *http.Request) string {
	values := r.Header.Values("Range")
	if len(values) == 1 && values[0] == "" {
		return "bytes="
	}
	return strings.Join(values, ",")
}

func writeMediaOpenError(w http.ResponseWriter, r *http.Request, opened *media.OpenedAsset, proto domain.ProtocolType, err error, reqID string) {
	if errors.Is(err, domain.ErrRangeNotSatisfiable) {
		w.Header().Set("Accept-Ranges", "bytes")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		if opened != nil {
			if opened.Stream != nil && opened.Stream.ContentRange != "" {
				w.Header().Set("Content-Range", opened.Stream.ContentRange)
			} else if opened.Asset.SizeBytes > 0 || opened.Asset.SHA256 != "" {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", opened.Asset.SizeBytes))
			}
		}
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
	}
	writeDomainError(w, proto, err, reqID)
}

func writeMediaStream(w http.ResponseWriter, r *http.Request, opened *media.OpenedAsset) {
	assetID := opened.Asset.ID
	defer func() { _ = opened.Stream.Body.Close() }()

	w.Header().Set("Content-Type", opened.ContentType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", fmt.Sprintf("private, max-age=%d", opened.CacheMaxAgeSec))
	w.Header().Set("Accept-Ranges", opened.Stream.AcceptRanges)
	if opened.ForceAttachment {
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, assetID))
	}
	if opened.Stream.ContentRange != "" {
		w.Header().Set("Content-Range", opened.Stream.ContentRange)
	}
	if opened.Stream.ContentLength >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(opened.Stream.ContentLength, 10))
	} else if opened.Asset.SizeBytes > 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(opened.Asset.SizeBytes, 10))
	}
	w.WriteHeader(opened.Stream.StatusCode)
	if r.Method != http.MethodHead {
		body := io.Reader(opened.Stream.Body)
		if opened.Stream.StatusCode == http.StatusPartialContent {
			body = io.LimitReader(body, opened.Stream.ContentLength)
		}
		_, _ = io.Copy(w, body)
	}
}
