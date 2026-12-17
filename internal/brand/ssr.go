package brand

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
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
	// Only named hosts customize the primary palette. The fallback host keeps
	// this style absent so Arco's stock --arcoblue-6 applies without override.
	if cfg.Host != domain.DefaultBrandHost {
		headExtra.WriteString(arcoPrimaryStyle(cfg))
		headExtra.WriteString("\n    ")
	}
	headExtra.WriteString(`<script id="relaymux-brand-bootstrap">window.__BRAND__=` + brandJSON + `;(function(){try{var b=window.__BRAND__;var p=new URLSearchParams(window.location.search);var q=p.get("theme");var s=window.localStorage.getItem("relaymux-theme");var path=window.location.pathname||"/";var def=(path==="/"||path.indexOf("/docs")===0)?"light":(b&&b.defaultTheme==="light"?"light":"dark");var t=(q==="light"||q==="dark")?q:((s==="light"||s==="dark")?s:def);document.documentElement.setAttribute("data-theme",t);}catch(e){}})();</script>`)
	headExtra.WriteString("\n  ")

	if idx := strings.Index(strings.ToLower(doc), "</head>"); idx >= 0 {
		doc = doc[:idx] + headExtra.String() + doc[idx:]
	} else {
		doc = headExtra.String() + doc
	}
	return []byte(doc), nil
}

// arcoPrimaryStyle emits validated native Arco --arcoblue-6 RGB channel values on
// body under html[data-theme] so named-host accents apply before first paint.
func arcoPrimaryStyle(cfg domain.BrandConfig) string {
	darkRGB := hexToArcoRGB(cfg.AccentDark, domain.DefaultAccentDark)
	lightRGB := hexToArcoRGB(cfg.AccentLight, domain.DefaultAccentLight)
	return fmt.Sprintf(
		`<style id="brand-tokens">html[data-theme="dark"] body{--arcoblue-6:%s;}html[data-theme="light"] body{--arcoblue-6:%s;}</style>`,
		darkRGB,
		lightRGB,
	)
}

func hexToArcoRGB(hex, fallback string) string {
	if rgb, ok := parseHexRGB(hex); ok {
		return rgb
	}
	rgb, ok := parseHexRGB(fallback)
	if !ok {
		return "0,0,0"
	}
	return rgb
}

func parseHexRGB(hex string) (string, bool) {
	if len(hex) != 7 || hex[0] != '#' {
		return "", false
	}
	r, err := strconv.ParseUint(hex[1:3], 16, 8)
	if err != nil {
		return "", false
	}
	g, err := strconv.ParseUint(hex[3:5], 16, 8)
	if err != nil {
		return "", false
	}
	b, err := strconv.ParseUint(hex[5:7], 16, 8)
	if err != nil {
		return "", false
	}
	return fmt.Sprintf("%d,%d,%d", r, g, b), true
}
