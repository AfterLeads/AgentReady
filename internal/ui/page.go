package ui

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"html/template"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/platform"
)

//go:embed web/settings.html web/settings.css web/settings.js
var web embed.FS

var (
	pageTmpl   = template.Must(template.New("settings").Parse(mustRead("web/settings.html")))
	pageStyle  = mustRead("web/settings.css")
	pageScript = mustRead("web/settings.js")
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

// CSP is the page's Content-Security-Policy: its own style and script, requests to its own address only, no frame,
// no form, no other site.
func CSP() string {
	return "default-src 'none'; style-src 'sha256-" + cspHash(pageStyle) + "'; script-src 'sha256-" + cspHash(pageScript) +
		"'; connect-src 'self'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
}

// boot is what the page needs before its first request: the token of this run, its language and the settings it
// shows.
type boot struct {
	Token        string    `json:"token"`
	Lang         string    `json:"lang"`
	Sections     []Section `json:"sections"`
	GateFields   []Field   `json:"gate_fields"`
	GateProfiles []Choice  `json:"gate_profiles"`
	ChatUses     []ChatUse `json:"chat_uses"`
}

func (s *Server) page() platform.LocalResponse {
	dir := "ltr"
	if s.lang == "ar" {
		dir = "rtl"
	}
	var b bytes.Buffer
	err := pageTmpl.Execute(&b, map[string]any{
		"Lang": s.lang, "Dir": dir, "Product": brand.Product, "Version": brand.Version, "CSP": CSP(),
		"Style": template.CSS(pageStyle), "Script": template.JS(pageScript), // #nosec G203 -- embedded at build time
		"Boot": boot{Token: s.token, Lang: s.lang, Sections: Schema(), GateFields: GateFields(), GateProfiles: GateProfileNames(), ChatUses: ChatUses()},
	})
	if err != nil {
		return fail(core.Internal(err))
	}
	return platform.LocalResponse{Status: 200, ContentType: "text/html; charset=utf-8", Body: b.Bytes(),
		Headers: map[string]string{"Content-Security-Policy": CSP(), "X-Frame-Options": "DENY"}}
}
