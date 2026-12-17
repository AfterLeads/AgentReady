package deps

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// SBOMFormats are the formats 'deps sbom' writes.
var SBOMFormats = []string{"spdx", "cyclonedx"}

// PURL is the package URL (https://github.com/package-url/purl-spec) of a locked package version.
func PURL(p Package) string {
	typ := map[string]string{EcoGo: "golang", EcoNpm: "npm", EcoCrates: "cargo", EcoPyPI: "pypi", EcoPackagist: "composer", EcoRubyGems: "gem"}[p.Ecosystem]
	if typ == "" {
		return ""
	}
	name := p.Name
	if p.Ecosystem == EcoPyPI {
		name = PackageName(EcoPyPI, name)
	}
	parts := strings.Split(name, "/")
	for i, s := range parts {
		parts[i] = purlEscape(s)
	}
	return "pkg:" + typ + "/" + strings.Join(parts, "/") + "@" + purlEscape(p.Version)
}

// purlEscape percent-encodes all but the unreserved characters, as the purl spec asks of each segment.
func purlEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-._~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

var hexSum = regexp.MustCompile(`^[0-9a-f]{64}$`)

// checksum turns the hash a lockfile records into an algorithm and hex digest: npm's sha512-/sha384-/sha256-/sha1-
// integrity strings and Cargo's SHA-256 hex. Other hashes (go.sum's dirhash, yarn Berry's cache key) give nothing.
func checksum(h string) (alg, hexd string, ok bool) {
	for _, a := range []struct{ prefix, alg string }{{"sha512-", "SHA512"}, {"sha384-", "SHA384"}, {"sha256-", "SHA256"}, {"sha1-", "SHA1"}} {
		if rest, found := strings.CutPrefix(h, a.prefix); found {
			b, err := base64.StdEncoding.DecodeString(rest)
			if err != nil {
				return "", "", false
			}
			return a.alg, hex.EncodeToString(b), true
		}
	}
	if hexSum.MatchString(h) {
		return "SHA256", h, true
	}
	return "", "", false
}

// SBOM writes the packages as an SPDX 2.3 or CycloneDX 1.6 JSON document for the named project. The output depends
// only on the packages, the project name and the time given, so the same lockfiles give the same document.
func SBOM(format, project string, pkgs []Package, at time.Time) ([]byte, error) {
	pkgs = append([]Package{}, pkgs...)
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].Key() < pkgs[j].Key() })
	sum := sha256.New()
	for _, p := range pkgs {
		fmt.Fprintln(sum, p.Key(), p.Hash)
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	stamp := at.UTC().Format(time.RFC3339)
	var doc any
	switch format {
	case "spdx":
		type ref struct {
			Category string `json:"referenceCategory"`
			Type     string `json:"referenceType"`
			Locator  string `json:"referenceLocator"`
		}
		type cks struct {
			Algorithm string `json:"algorithm"`
			Value     string `json:"checksumValue"`
		}
		type pkg struct {
			ID           string `json:"SPDXID"`
			Name         string `json:"name"`
			Version      string `json:"versionInfo"`
			Download     string `json:"downloadLocation"`
			Analyzed     bool   `json:"filesAnalyzed"`
			Checksums    []cks  `json:"checksums,omitempty"`
			ExternalRefs []ref  `json:"externalRefs,omitempty"`
		}
		type rel struct {
			Element string `json:"spdxElementId"`
			Type    string `json:"relationshipType"`
			Related string `json:"relatedSpdxElement"`
		}
		var ps []pkg
		var rels []rel
		for i, p := range pkgs {
			id := fmt.Sprintf("SPDXRef-Package-%d", i+1)
			x := pkg{ID: id, Name: p.Name, Version: p.Version, Download: "NOASSERTION"}
			if strings.HasPrefix(p.Source, "https://") {
				x.Download = p.Source
			}
			if alg, h, ok := checksum(p.Hash); ok {
				x.Checksums = []cks{{alg, h}}
			}
			if u := PURL(p); u != "" {
				x.ExternalRefs = []ref{{"PACKAGE-MANAGER", "purl", u}}
			}
			ps = append(ps, x)
			rels = append(rels, rel{"SPDXRef-DOCUMENT", "DESCRIBES", id})
		}
		doc = map[string]any{
			"spdxVersion": "SPDX-2.3", "dataLicense": "CC0-1.0", "SPDXID": "SPDXRef-DOCUMENT", "name": project,
			"documentNamespace": "https://spdx.org/spdxdocs/" + url.PathEscape(project) + "-" + digest[:32],
			"creationInfo":      map[string]any{"created": stamp, "creators": []string{"Tool: agentready"}},
			"packages":          nonNil(ps), "relationships": nonNil(rels),
		}
	case "cyclonedx":
		type hash struct {
			Alg     string `json:"alg"`
			Content string `json:"content"`
		}
		type comp struct {
			Type    string `json:"type"`
			BOMRef  string `json:"bom-ref"`
			Name    string `json:"name"`
			Version string `json:"version"`
			PURL    string `json:"purl,omitempty"`
			Hashes  []hash `json:"hashes,omitempty"`
		}
		var cs []comp
		for _, p := range pkgs {
			c := comp{Type: "library", BOMRef: p.Key(), Name: p.Name, Version: p.Version, PURL: PURL(p)}
			if alg, h, ok := checksum(p.Hash); ok {
				c.Hashes = []hash{{strings.Replace(alg, "SHA", "SHA-", 1), h}}
			}
			cs = append(cs, c)
		}
		u := digest[:32]
		doc = map[string]any{
			"bomFormat": "CycloneDX", "specVersion": "1.6", "version": 1,
			"serialNumber": "urn:uuid:" + u[0:8] + "-" + u[8:12] + "-4" + u[13:16] + "-a" + u[17:20] + "-" + u[20:32],
			"metadata":     map[string]any{"timestamp": stamp, "component": map[string]any{"type": "application", "name": project, "bom-ref": project}},
			"components":   nonNil(cs),
		}
	default:
		return nil, fmt.Errorf("unknown SBOM format %q", format)
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func nonNil[T any](xs []T) []T {
	if xs == nil {
		return []T{}
	}
	return xs
}
