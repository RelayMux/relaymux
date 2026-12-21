package brand

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/RelayMux/relaymux/internal/domain"
)

const fallbackIndexHTML = `<!doctype html>
<html lang="en" data-theme="dark">
  <head>
    <meta charset="UTF-8" />
    <meta name="viewport" content="width=device-width, initial-scale=1.0" />
    <title>RelayMux</title>
    <meta name="description" content="Model-First AI Gateway" />
  </head>
  <body>
    <div id="root"></div>
  </body>
</html>
`

var (
	headTagRe        = regexp.MustCompile(`(?is)<head(?:\s[^>]*)?>`)
	charsetTagRe     = regexp.MustCompile(`(?is)^\s*<meta\s+charset=[^>]+>`)
	titleTagRe       = regexp.MustCompile(`(?is)<title>.*?</title>`)
	descriptionTagRe = regexp.MustCompile(`(?is)<meta\s+name=["']description["'][^>]*>`)
)

// RenderHTML injects host-resolved white-label tokens, metadata, and window.__BRAND__
// into index.html before the first byte is written to prevent FOUC.
func RenderHTML(rawHTML []byte, rawBrand domain.BrandConfig) ([]byte, error) {
	cfg := rawBrand.Normalized()

	var doc string
	if len(bytes.TrimSpace(rawHTML)) == 0 {
		doc = fallbackIndexHTML
	} else {
		doc = string(rawHTML)
	}

	var jsonBuf bytes.Buffer
	enc := json.NewEncoder(&jsonBuf)
	enc.SetEscapeHTML(true)
	if err := enc.Encode(cfg); err != nil {
		return nil, fmt.Errorf("encode brand payload: %w", err)
	}
	brandJSON := strings.TrimSpace(jsonBuf.String())

	escapedTitle := html.EscapeString(cfg.BrandName)
	if cfg.Subtitle != "" {
		escapedTitle = html.EscapeString(cfg.BrandName + " — " + cfg.Subtitle)
	}
	escapedDesc := html.EscapeString(cfg.Description)

	titleTag := "<title>" + escapedTitle + "</title>"
	if titleTagRe.MatchString(doc) {
		doc = titleTagRe.ReplaceAllString(doc, titleTag)
	}

	descTag := `<meta name="description" content="` + escapedDesc + `" />`
	if descriptionTagRe.MatchString(doc) {
		doc = descriptionTagRe.ReplaceAllString(doc, descTag)
	}

	var headExtra strings.Builder
	headExtra.WriteString("\n    ")
	if !titleTagRe.MatchString(doc) {
		headExtra.WriteString(titleTag)
		headExtra.WriteString("\n    ")
	}
	if !descriptionTagRe.MatchString(doc) {
		headExtra.WriteString(descTag)
		headExtra.WriteString("\n    ")
	}
	if cfg.FaviconURL != "" {
		headExtra.WriteString(`<link rel="icon" href="` + html.EscapeString(cfg.FaviconURL) + `" />` + "\n    ")
	}
	// Emit custom primary tokens whenever a named host configures branding or the
	// default host overrides the built-in palette. Untouched fallback defaults keep
	// this style absent so the built-in CSS palette applies directly.
	if cfg.Host != domain.DefaultBrandHost || cfg.HasCustomAccents() {
		headExtra.WriteString(primaryStyle(cfg))
		headExtra.WriteString("\n    ")
	}
	headExtra.WriteString(`<script id="relaymux-brand-bootstrap">window.__BRAND__=` + brandJSON + `;(function(){var b=window.__BRAND__;var q=new URLSearchParams(window.location.search).get("theme");var s;try{s=window.localStorage.getItem("relaymux-theme");}catch(e){}var t=(q==="light"||q==="dark")?q:((s==="light"||s==="dark")?s:b.defaultTheme);document.documentElement.setAttribute("data-theme",t);})();</script>`)
	headExtra.WriteString("\n  ")

	if head := headTagRe.FindStringIndex(doc); head != nil {
		insertAt := head[1]
		if charset := charsetTagRe.FindStringIndex(doc[insertAt:]); charset != nil {
			insertAt += charset[1]
		}
		doc = doc[:insertAt] + headExtra.String() + doc[insertAt:]
	} else {
		doc = headExtra.String() + doc
	}
	return []byte(doc), nil
}

// primaryStyle receives only normalized, validated hex colors from RenderHTML.
func primaryStyle(cfg domain.BrandConfig) string {
	return fmt.Sprintf(
		`<style id="brand-tokens">html[data-theme="dark"]{--primary:%s;--primary-fg:%s;}html[data-theme="light"]{--primary:%s;--primary-fg:%s;}</style>`,
		cfg.AccentDark, contrastForeground(cfg.AccentDark),
		cfg.AccentLight, contrastForeground(cfg.AccentLight),
	)
}

func contrastForeground(hex string) string {
	const ink, cloud = "#03080A", "#FCFCFE"
	luminance := relativeLuminance(hex) + 0.05
	if luminance/(relativeLuminance(ink)+0.05) >= (relativeLuminance(cloud)+0.05)/luminance {
		return ink
	}
	return cloud
}

func relativeLuminance(hex string) float64 {
	var luminance float64
	for i, weight := range [...]float64{0.2126, 0.7152, 0.0722} {
		value, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		channel := float64(value) / 255
		if channel <= 0.04045 {
			channel /= 12.92
		} else {
			channel = math.Pow((channel+0.055)/1.055, 2.4)
		}
		luminance += weight * channel
	}
	return luminance
}
