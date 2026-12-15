package engine

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"html/template"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/platform"
)

//go:embed web/progress.html web/progress.css web/progress.js
var web embed.FS

// ProgressPage is the file of the interactive progress page, beside views/PROGRESS.md.
const ProgressPage = "views/PROGRESS.html"

// PageLanguages are the languages of the progress page; the reader switches between them on the page.
var PageLanguages = []string{"en", "ar"}

var (
	pageTmpl   = template.Must(template.New("page").Parse(mustRead("web/progress.html")))
	pageStyle  = mustRead("web/progress.css")
	pageScript = mustRead("web/progress.js")
)

func mustRead(name string) string {
	b, err := web.ReadFile(name)
	if err != nil {
		panic(err) // invariant: the files are embedded at build time
	}
	return string(b)
}

// cspHash is the Content-Security-Policy hash of an inline style or script, so that the page runs only its own code.
func cspHash(s string) string {
	h := sha256.Sum256([]byte(s))
	return base64.StdEncoding.EncodeToString(h[:])
}

// RenderProgressPage renders the progress as one self-contained HTML file: no network, no external file, its own
// code pinned by a Content-Security-Policy. lang is the language it opens in ("en" or "ar"); a reader's own choice,
// made with the switch on the page, is remembered by their browser and wins.
func RenderProgressPage(p *Progress, lang string) ([]byte, error) {
	if lang != "ar" {
		lang = "en"
	}
	dir := "ltr"
	if lang == "ar" {
		dir = "rtl"
	}
	var b bytes.Buffer
	err := pageTmpl.Execute(&b, map[string]any{
		"Lang": lang, "Dir": dir, "Product": brand.Product, "Version": brand.Version,
		"Style": template.CSS(pageStyle), "Script": template.JS(pageScript), // #nosec G203 -- embedded at build time
		"StyleHash": cspHash(pageStyle), "ScriptHash": cspHash(pageScript),
		"Data": p,
	})
	if err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// PageLanguage is the language the progress page was last written in, so that a regeneration keeps the one a person
// chose with 'report view --lang'; English when there is no page yet.
func (e *Engine) PageLanguage() string {
	b, err := platform.ReadFile(e.V.Path("views", "PROGRESS.html"), 64<<20)
	if err == nil && bytes.Contains(b, []byte(`<html lang="ar"`)) {
		return "ar"
	}
	return "en"
}
