package protocol

import (
	"fmt"
	"net/http"

	"github.com/RelayMux/relaymux/internal/domain"
)

// AzureMediaRequest resolves an allowlisted Azure operation from the public media route.
func AzureMediaRequest(p domain.Provider, endpoint, deployment string) (string, http.Header, error) {
	if p.OutboundProfile.CloudProvider != domain.CloudAzure {
		return "", nil, domain.ErrUnsupportedProtocol
	}
	var op domain.OutboundOperation
	switch endpoint {
	case "/v1/images/generations":
		op = domain.OpImageGenerate
	case "/v1/images/edits":
		op = domain.OpImageEdit
	case "/v1/audio/speech":
		op = domain.OpSpeech
	case "/v1/audio/transcriptions":
		op = domain.OpTranscribe
	case "/v1/audio/translations":
		op = domain.OpTranslate
	default:
		return "", nil, fmt.Errorf("%w: Azure media operation unavailable", domain.ErrUnsupportedProtocol)
	}
	return buildOutboundEndpoint(p, deployment, op)
}
