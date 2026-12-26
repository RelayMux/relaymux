package protocol

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"path"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
	"github.com/RelayMux/relaymux/internal/egress"
)

func invalidImage() error {
	return fmt.Errorf("%w: invalid image input", domain.ErrInvalidConfig)
}

func unsupportedImage() error {
	return fmt.Errorf("%w: image form cannot be represented by the target protocol", domain.ErrUnsupportedProtocol)
}

func decodeOpenAIContent(raw any, proto domain.ProtocolType) ([]CanonicalPart, error) {
	if txt, ok := raw.(string); ok && txt != "" {
		return []CanonicalPart{{Type: "text", Text: txt}}, nil
	}
	items, _ := raw.([]any)
	var parts []CanonicalPart
	for _, item := range items {
		blk, _ := item.(map[string]any)
		switch strField(blk["type"]) {
		case "text", "input_text", "output_text":
			parts = append(parts, CanonicalPart{Type: "text", Text: strField(blk["text"])})
		case "image_url", "input_image":
			if strField(blk["type"]) == "image_url" && proto == domain.ProtocolOpenAIChat {
				blk, _ = blk["image_url"].(map[string]any)
				part, err := imageFromURL(strField(blk["url"]), "", strField(blk["detail"]))
				if err != nil {
					return nil, err
				}
				parts = append(parts, part)
			} else if proto == domain.ProtocolOpenAIResponses {
				rawURL, fileID := strField(blk["image_url"]), strField(blk["file_id"])
				if fileID != "" && rawURL == "" {
					parts = append(parts, CanonicalPart{Type: "image", ImageFileID: fileID})
					continue
				}
				if fileID != "" {
					return nil, invalidImage()
				}
				part, err := imageFromURL(rawURL, "", strField(blk["detail"]))
				if err != nil {
					return nil, err
				}
				parts = append(parts, part)
			} else {
				return nil, invalidImage()
			}
		}
	}
	return parts, nil
}

func imageFromURL(raw, mediaType, detail string) (CanonicalPart, error) {
	part := CanonicalPart{Type: "image", Detail: detail, MediaType: mediaType}
	switch detail {
	case "", "auto", "low", "high", "original":
	default:
		return CanonicalPart{}, invalidImage()
	}
	if strings.HasPrefix(raw, "data:") {
		header, payload, ok := strings.Cut(strings.TrimPrefix(raw, "data:"), ",")
		mimeType, encoded := strings.CutSuffix(header, ";base64")
		if !ok || !encoded {
			return CanonicalPart{}, invalidImage()
		}
		inline, err := inlineImage(mimeType, payload)
		inline.Detail = detail
		return inline, err
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" ||
		(u.Scheme != "http" && u.Scheme != "https") || strings.ContainsAny(raw, "\\ \t\n\r") {
		return CanonicalPart{}, invalidImage()
	}
	// Never fetch image URLs in the gateway. Reject local literals before
	// handing a URL to an upstream that may resolve it in another network.
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if addr, err := netip.ParseAddr(host); err == nil {
		if addr.Zone() != "" || (egress.SSRFPolicy{}).CheckAddr(addr) != nil {
			return CanonicalPart{}, invalidImage()
		}
	} else {
		_, suffix, dotted := strings.Cut(host, ".")
		last := host[strings.LastIndex(host, ".")+1:]
		if !dotted || suffix == "" || last == "" || last == "local" || last == "localhost" || last == "internal" ||
			last[0] < 'a' || last[0] > 'z' || strings.ContainsAny(host, "%:") {
			return CanonicalPart{}, invalidImage()
		}
	}
	part.ImageURL = raw
	return part, nil
}

func hasImage(parts []CanonicalPart) bool {
	for _, part := range parts {
		if part.Type == "image" {
			return true
		}
	}
	return false
}

func hasToolResult(parts []CanonicalPart) bool {
	for _, part := range parts {
		if part.Type == "tool_result" {
			return true
		}
	}
	return false
}

func hasToolCall(parts []CanonicalPart) bool {
	for _, part := range parts {
		if part.Type == "tool_call" {
			return true
		}
	}
	return false
}

func joinTextParts(parts []CanonicalPart) string {
	var texts []string
	for _, p := range parts {
		if p.Type == "text" && p.Text != "" {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func decodeOpenAIToolOutput(raw any, proto domain.ProtocolType) (text string, images []CanonicalPart, hasNativeMedia bool, err error) {
	switch out := raw.(type) {
	case string:
		return out, nil, false, nil
	case []any:
		var texts []string
		for _, item := range out {
			switch blk := item.(type) {
			case string:
				if blk != "" {
					texts = append(texts, blk)
				}
			case map[string]any:
				switch strField(blk["type"]) {
				case "text", "input_text", "output_text":
					if txt := strField(blk["text"]); txt != "" {
						texts = append(texts, txt)
					}
				case "image_url", "input_image":
					parts, err := decodeOpenAIContent([]any{blk}, proto)
					if err != nil {
						return "", nil, false, err
					}
					images = append(images, parts...)
				case "input_file", "file":
					hasNativeMedia = true
				}
			}
		}
		return strings.Join(texts, "\n"), images, hasNativeMedia, nil
	default:
		return "", nil, false, nil
	}
}

func toolResultText(p CanonicalPart) string {
	if p.Text == "" && hasImage(p.ToolImages) {
		return "[image]"
	}
	return p.Text
}

func toolImageHoistParts(p CanonicalPart) []CanonicalPart {
	if !hasImage(p.ToolImages) {
		return nil
	}
	label := "Tool output image:"
	if p.ToolCallID != "" {
		label = fmt.Sprintf("Tool output image (call_id: %s):", p.ToolCallID)
	}
	parts := make([]CanonicalPart, 0, len(p.ToolImages)+1)
	parts = append(parts, CanonicalPart{Type: "text", Text: label})
	for _, img := range p.ToolImages {
		if img.Type == "image" {
			parts = append(parts, img)
		}
	}
	return parts
}

func collectDeferredToolUserParts(parts []CanonicalPart) []CanonicalPart {
	var out []CanonicalPart
	for _, p := range parts {
		switch p.Type {
		case "text":
			if p.Text != "" {
				out = append(out, p)
			}
		case "image":
			out = append(out, p)
		case "tool_result":
			out = append(out, toolImageHoistParts(p)...)
		}
	}
	return out
}

func appendMergedUserParts(dst, src []CanonicalPart) []CanonicalPart {
	for _, p := range src {
		if (p.Type == "text" && p.Text != "") || p.Type == "image" {
			dst = append(dst, p)
		}
	}
	return dst
}

func encodeOpenAIVisionContent(target domain.ProtocolType, m CanonicalMessage, text string) (any, error) {
	if target == domain.ProtocolOpenAIResponses && m.Role == "assistant" && !hasImage(m.Parts) {
		return []map[string]any{{"type": "output_text", "text": text}}, nil
	}
	if !hasImage(m.Parts) {
		return text, nil
	}
	kind := "text"
	if target == domain.ProtocolOpenAIResponses {
		if m.Role == "assistant" {
			kind = "output_text"
		} else {
			kind = "input_text"
		}
	}
	blocks := make([]map[string]any, 0, len(m.Parts))
	for _, part := range m.Parts {
		switch part.Type {
		case "text":
			if part.Text == "" {
				continue
			}
			blocks = append(blocks, map[string]any{"type": kind, "text": part.Text})
		case "image":
			image, err := encodeImage(target, part)
			if err != nil {
				return nil, err
			}
			blocks = append(blocks, image)
		}
	}
	return blocks, nil
}

func inlineImage(mediaType, data string) (CanonicalPart, error) {
	mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	if mediaType == "image/jpg" {
		mediaType = "image/jpeg"
	}
	if !isImageMediaType(mediaType) || data == "" || strings.ContainsAny(data, " \t\r\n") {
		return CanonicalPart{}, invalidImage()
	}
	n, err := io.Copy(io.Discard, base64.NewDecoder(base64.StdEncoding.Strict(), strings.NewReader(data)))
	if err != nil || n == 0 {
		return CanonicalPart{}, invalidImage()
	}
	return CanonicalPart{Type: "image", MediaType: mediaType, ImageBase64: data}, nil
}

func isImageMediaType(media string) bool {
	switch media {
	case "image/png", "image/jpeg", "image/jpg", "image/webp", "image/gif", "image/heic", "image/heif", "image/avif":
		return true
	default:
		return false
	}
}

func anthropicImage(blk map[string]any) (CanonicalPart, error) {
	source, _ := blk["source"].(map[string]any)
	switch strField(source["type"]) {
	case "base64":
		return inlineImage(strField(source["media_type"]), strField(source["data"]))
	case "url":
		return imageFromURL(strField(source["url"]), "", "")
	case "file":
		if id := strField(source["file_id"]); id != "" {
			return CanonicalPart{Type: "image", ImageFileID: id}, nil
		}
	}
	return CanonicalPart{}, invalidImage()
}

func geminiMedia(blk map[string]any) (CanonicalPart, bool, error) {
	for _, field := range []string{"inlineData", "inline_data", "fileData", "file_data"} {
		wire, ok := blk[field]
		if !ok {
			continue
		}
		source, ok := wire.(map[string]any)
		if !ok {
			return CanonicalPart{}, true, invalidImage()
		}
		media := strings.ToLower(strings.TrimSpace(firstString(source, "mimeType", "mime_type")))
		if media == "image/jpg" {
			media = "image/jpeg"
		}
		if strings.HasPrefix(media, "image/") && !isImageMediaType(media) {
			return CanonicalPart{}, true, invalidImage()
		}
		if strings.HasPrefix(field, "inline") {
			if !isImageMediaType(media) {
				return CanonicalPart{Type: "native_media"}, true, nil
			}
			part, err := inlineImage(media, strField(source["data"]))
			return part, true, err
		}
		raw := firstString(source, "fileUri", "file_uri")
		if strings.HasPrefix(raw, "gs://") {
			u, err := url.Parse(raw)
			if err != nil || u.Hostname() == "" || u.User != nil || u.Path == "" || u.RawQuery != "" || u.Fragment != "" {
				return CanonicalPart{}, true, invalidImage()
			}
			return CanonicalPart{Type: "native_media"}, true, nil
		}
		part, err := imageFromURL(raw, media, "")
		if err == nil && !isImageMediaType(media) {
			part.Type = "native_media"
		}
		return part, true, err
	}
	return CanonicalPart{}, false, nil
}

func firstString(m map[string]any, keys ...string) string {
	for _, key := range keys {
		if s := strField(m[key]); s != "" {
			return s
		}
	}
	return ""
}

func encodeImage(target domain.ProtocolType, p CanonicalPart) (map[string]any, error) {
	if p.ImageFileID != "" {
		return nil, unsupportedImage()
	}
	raw := p.ImageURL
	if p.ImageBase64 != "" {
		raw = "data:" + p.MediaType + ";base64," + p.ImageBase64
	}
	if p.Detail != "" && p.Detail != "auto" &&
		(target == domain.ProtocolAnthropic || target == domain.ProtocolGemini ||
			(target == domain.ProtocolOpenAIChat && p.Detail == "original")) {
		return nil, unsupportedImage()
	}
	switch target {
	case domain.ProtocolOpenAIChat, domain.ProtocolOpenAIResponses:
		if p.ImageBase64 != "" && !supportsCommonInlineImage(p.MediaType) {
			return nil, unsupportedImage()
		}
		field := "url"
		if target == domain.ProtocolOpenAIResponses {
			field = "image_url"
		}
		image := map[string]any{field: raw}
		if p.Detail != "" {
			image["detail"] = p.Detail
		} else if target == domain.ProtocolOpenAIResponses {
			image["detail"] = "auto"
		}
		if target == domain.ProtocolOpenAIResponses {
			image["type"] = "input_image"
			return image, nil
		}
		return map[string]any{"type": "image_url", "image_url": image}, nil
	case domain.ProtocolAnthropic:
		source := map[string]any{"type": "url", "url": p.ImageURL}
		if p.ImageBase64 != "" {
			if !supportsCommonInlineImage(p.MediaType) {
				return nil, unsupportedImage()
			}
			source = map[string]any{"type": "base64", "media_type": p.MediaType, "data": p.ImageBase64}
		}
		return map[string]any{"type": "image", "source": source}, nil
	case domain.ProtocolGemini:
		if p.ImageBase64 != "" {
			return map[string]any{"inlineData": map[string]any{"mimeType": p.MediaType, "data": p.ImageBase64}}, nil
		}
		media := p.MediaType
		if media == "" {
			u, err := url.Parse(p.ImageURL)
			if err != nil {
				return nil, invalidImage()
			}
			ext := strings.ToLower(path.Ext(u.Path))
			switch ext {
			case ".jpg", ".jpeg":
				media = "image/jpeg"
			case ".png", ".webp", ".gif", ".heic", ".heif", ".avif":
				media = "image/" + ext[1:]
			default:
				return nil, unsupportedImage()
			}
		}
		return map[string]any{"fileData": map[string]any{"mimeType": media, "fileUri": p.ImageURL}}, nil
	default:
		return nil, unsupportedImage()
	}
}

func supportsCommonInlineImage(media string) bool {
	switch media {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return true
	default:
		return false
	}
}
