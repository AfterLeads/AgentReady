package deps

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestAR_AC_01344_LockfilesKeepChecksumsSourcesAndScripts: the lockfiles keep each version's checksum, its source
// and whether it runs install scripts (npm, Yarn classic and Berry, pnpm, Cargo, uv's inline sources, go.sum), and
// an SBOM of them in SPDX or CycloneDX names every package by purl with its decoded checksum, the same each time.
func TestAR_AC_01344_LockfilesKeepChecksumsSourcesAndScripts(t *testing.T) {
	parse := func(name, body string) Package {
		t.Helper()
		ps, err := ParseLock(name, []byte(body))
		if err != nil || len(ps) == 0 {
			t.Fatalf("%s: %v %v", name, ps, err)
		}
		return ps[0]
	}
	npm := parse("package-lock.json", `{"lockfileVersion":3,"packages":{"":{},"node_modules/esbuild":{"version":"0.21.5",
		"resolved":"https://registry.npmjs.org/esbuild/-/esbuild-0.21.5.tgz","integrity":"sha512-AAAA","hasInstallScript":true}}}`)
	if npm.Hash != "sha512-AAAA" || !strings.HasPrefix(npm.Source, "https://registry.npmjs.org/") || !npm.Scripts {
		t.Fatalf("npm %+v", npm)
	}
	yc := parse("yarn.lock", "# yarn lockfile v1\n\nleft-pad@^1.3.0:\n  version \"1.3.0\"\n  resolved \"https://registry.yarnpkg.com/left-pad/-/left-pad-1.3.0.tgz#abc\"\n  integrity sha512-BBBB\n")
	if yc.Version != "1.3.0" || yc.Hash != "sha512-BBBB" || yc.Source != "https://registry.yarnpkg.com/left-pad/-/left-pad-1.3.0.tgz" {
		t.Fatalf("yarn classic %+v", yc)
	}
	yb := parse("yarn.lock", "__metadata:\n  version: 8\n\n\"lodash@npm:^4.17.0\":\n  version: 4.17.21\n  resolution: \"lodash@npm:4.17.21\"\n  checksum: 10c0/abcd\n")
	if yb.Name != "lodash" || yb.Hash != "10c0/abcd" {
		t.Fatalf("yarn berry %+v", yb)
	}
	pn := parse("pnpm-lock.yaml", "lockfileVersion: '6.0'\npackages:\n  /core-js@3.0.0:\n    resolution: {integrity: sha512-CCCC}\n    requiresBuild: true\n")
	if pn.Hash != "sha512-CCCC" || !pn.Scripts {
		t.Fatalf("pnpm %+v", pn)
	}
	sum := strings.Repeat("ab", 32)
	cg := parse("Cargo.lock", "[[package]]\nname = \"serde\"\nversion = \"1.0.0\"\nsource = \"registry+https://github.com/rust-lang/crates.io-index\"\nchecksum = \""+sum+"\"\n")
	if cg.Hash != sum || !strings.HasPrefix(cg.Source, "registry+") {
		t.Fatalf("cargo %+v", cg)
	}
	uv := parse("uv.lock", "[[package]]\nname = \"httpx\"\nversion = \"0.27.0\"\nsource = { git = \"https://github.com/encode/httpx?rev=1\" }\n")
	if uv.Source != "git+https://github.com/encode/httpx?rev=1" {
		t.Fatalf("uv %+v", uv)
	}
	if g := parse("go.sum", "golang.org/x/net v0.1.0 h1:xyz=\ngolang.org/x/net v0.1.0/go.mod h1:abc=\n"); g.Hash != "h1:xyz=" {
		t.Fatalf("go.sum %+v", g)
	}

	pkgs := []Package{{Ecosystem: EcoNpm, Name: "@scope/pkg", Version: "1.0.0+build", Hash: "sha256-" + "q83vEjRWeJA=", Source: "https://registry.npmjs.org/x.tgz"},
		{Ecosystem: EcoPyPI, Name: "Some_Pkg", Version: "2.0"}, cg}
	if u := PURL(pkgs[0]); u != "pkg:npm/%40scope/pkg@1.0.0%2Bbuild" {
		t.Fatalf("purl %s", u)
	}
	if u := PURL(pkgs[1]); u != "pkg:pypi/some-pkg@2.0" {
		t.Fatalf("pypi purl %s", u)
	}
	at := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	spdx, err := SBOM("spdx", "demo", pkgs, at)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := SBOM("spdx", "demo", []Package{pkgs[2], pkgs[0], pkgs[1]}, at)
	if string(spdx) != string(again) {
		t.Fatal("the same packages gave another document")
	}
	var s struct {
		Version  string `json:"spdxVersion"`
		Packages []struct {
			Name      string `json:"name"`
			Checksums []struct {
				Algorithm string `json:"algorithm"`
				Value     string `json:"checksumValue"`
			} `json:"checksums"`
			Refs []struct {
				Locator string `json:"referenceLocator"`
			} `json:"externalRefs"`
		} `json:"packages"`
		Relationships []any `json:"relationships"`
	}
	if err := json.Unmarshal(spdx, &s); err != nil || s.Version != "SPDX-2.3" || len(s.Packages) != 3 || len(s.Relationships) != 3 {
		t.Fatalf("spdx %s %v", spdx, err)
	}
	if c := s.Packages[1].Checksums; s.Packages[1].Name != "serde" || len(c) != 1 || c[0].Algorithm != "SHA256" || c[0].Value != sum {
		t.Fatalf("cargo checksum %+v", s.Packages)
	}
	if c := s.Packages[2].Checksums; len(c) != 1 || c[0].Value != "abcdef1234567890" {
		t.Fatalf("npm integrity decoded %+v", s.Packages[2])
	}
	cdx, err := SBOM("cyclonedx", "demo", pkgs, at)
	var c struct {
		Format     string `json:"bomFormat"`
		Serial     string `json:"serialNumber"`
		Components []struct {
			PURL   string                 `json:"purl"`
			Hashes []struct{ Alg string } `json:"hashes"`
		} `json:"components"`
	}
	if err != nil || json.Unmarshal(cdx, &c) != nil || c.Format != "CycloneDX" || len(c.Components) != 3 || !strings.HasPrefix(c.Serial, "urn:uuid:") ||
		len(c.Components[1].Hashes) != 1 || c.Components[1].Hashes[0].Alg != "SHA-256" {
		t.Fatalf("cyclonedx %s %v", cdx, err)
	}
	if _, err := SBOM("xml", "demo", pkgs, at); err == nil {
		t.Fatal("an unknown format was accepted")
	}
}
