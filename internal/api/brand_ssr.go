package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"regexp"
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

// RenderBrandedHTML injects host-resolved white-label tokens, metadata, and window.__BRAND__
// into index.html before the first byte is written to prevent FOUC.
func RenderBrandedHTML(rawHTML []byte, rawBrand domain.BrandConfig) ([]byte, error) {
	brand := rawBrand.Normalized()

	var doc string
	if len(bytes.TrimSpace(rawHTML)) == 0 {
		doc = fallbackIndexHTML
	} else {
		doc = string(rawHTML)
	}

	var jsonBuf bytes.Buffer
	enc := json.NewEncoder(&jsonBuf)
	enc.SetEscapeHTML(true)
	if err := enc.Encode(brand); err != nil {
		return nil, fmt.Errorf("encode brand payload: %w", err)
	}
	brandJSON := strings.TrimSpace(jsonBuf.String())

	escapedTitle := html.EscapeString(brand.BrandName)
	if brand.Subtitle != "" {
		escapedTitle = html.EscapeString(brand.BrandName + " — " + brand.Subtitle)
	}
	escapedDesc := html.EscapeString(brand.Description)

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
	if brand.FaviconURL != "" {
		headExtra.WriteString(`<link rel="icon" href="` + html.EscapeString(brand.FaviconURL) + `" />` + "\n    ")
	}

	headExtra.WriteString(fmt.Sprintf(
		`<style id="brand-tokens">:root,[data-theme="dark"]{--brand-accent:%s;}[data-theme="light"]{--brand-accent:%s;}</style>`,
		brand.AccentDark,
		brand.AccentLight,
	))
	headExtra.WriteString("\n    ")
	headExtra.WriteString(`<script id="relaymux-brand-bootstrap">window.__BRAND__=` + brandJSON + `;(function(){try{var b=window.__BRAND__;var p=new URLSearchParams(window.location.search);var q=p.get("theme");var s=window.localStorage.getItem("relaymux-theme");var path=window.location.pathname||"/";var def=(path==="/"||path.indexOf("/docs")===0)?"light":(b&&b.defaultTheme==="light"?"light":"dark");var t=(q==="light"||q==="dark")?q:((s==="light"||s==="dark")?s:def);document.documentElement.setAttribute("data-theme",t);}catch(e){}})();</script>`)
	headExtra.WriteString("\n  ")

	if idx := strings.Index(strings.ToLower(doc), "</head>"); idx >= 0 {
		doc = doc[:idx] + headExtra.String() + doc[idx:]
	} else {
		doc = headExtra.String() + doc
	}
	return []byte(doc), nil
}
