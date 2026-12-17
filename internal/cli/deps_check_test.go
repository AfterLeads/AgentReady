package cli_test

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// writeZip writes a zip archive of the named files.
func writeZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, body := range files {
		fw, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestAR_AC_01342_DepsCheckMatchesLocalAdvisories: with no advisory database only look-alike names are checked, and
// the output says so; with local OSV copies (a folder and a zip) a malicious package and vulnerabilities are reported
// from the versions the lockfile pins, a fixed version is not, a VEX statement silences an advisory, and a database
// that cannot be read fails the check rather than passing it.
func TestAR_AC_01342_DepsCheckMatchesLocalAdvisories(t *testing.T) {
	r, dir := verifyProject(t)
	testkit.WriteFile(t, dir, "web/package-lock.json", `{"lockfileVersion":3,"packages":{"":{},"node_modules/expresz":{"version":"4.0.0"},
		"node_modules/left-pad":{"version":"1.3.0"},"node_modules/lodash":{"version":"4.17.20"},"node_modules/minimist":{"version":"1.2.8"}}}`)
	res := r.Run("deps", "check")
	if res.Code != 1 || !strings.Contains(res.Stdout, "npm/expresz@4.0.0  lookalike") || !strings.Contains(res.Stdout, "no advisory database is set") ||
		!strings.Contains(res.Stdout+res.Stderr, "AR-E0984") {
		t.Fatalf("no database: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}

	testkit.WriteFile(t, dir, "osv/npm/GHSA-aaaa.json", `{"id":"GHSA-aaaa","summary":"prototype pollution","aliases":["CVE-2026-1"],
		"affected":[{"package":{"ecosystem":"npm","name":"lodash"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":"4.17.21"}]}]}]}`)
	testkit.WriteFile(t, dir, "osv/npm/GHSA-bbbb.json", `{"id":"GHSA-bbbb","summary":"fixed long ago",
		"affected":[{"package":{"ecosystem":"npm","name":"minimist"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"},{"fixed":"1.2.6"}]}]}]}`)
	testkit.WriteFile(t, dir, "osv/npm/MAL-2026-1.json", `{"id":"MAL-2026-1","summary":"malicious code in expresz",
		"affected":[{"package":{"ecosystem":"npm","name":"expresz"},"ranges":[{"type":"SEMVER","events":[{"introduced":"0"}]}]}]}`)
	writeZip(t, filepath.Join(dir, "left.zip"), map[string]string{"GHSA-cccc.json": `{"id":"GHSA-cccc","details":"denial of service\nmore text",
		"affected":[{"package":{"ecosystem":"npm","name":"left-pad"},"versions":["1.2.0","1.3.0"]}]}`})
	setTop(t, dir, "deps", "deps:\n    advisories: [osv, left.zip]")
	res = r.Run("deps", "check", "--json")
	d := data(t, res)
	got := map[string]string{}
	for _, f := range d["findings"].([]any) {
		m := f.(map[string]any)
		got[m["kind"].(string)+" "+m["package"].(map[string]any)["name"].(string)] = m["detail"].(string)
	}
	if res.Code != 1 || d["records"].(float64) != 4 || got["malicious expresz"] != "malicious code in expresz" || got["vulnerability lodash"] == "" ||
		got["vulnerability left-pad"] != "denial of service" || got["lookalike expresz"] == "" || len(got) != 4 {
		t.Fatalf("with databases: %d %v %v", res.Code, d, got)
	}

	setTop(t, dir, "deps", "deps:\n    advisories: [osv, left.zip]\n    lookalike_ignore: [expresz]\n    vex:\n        - {id: CVE-2026-1, package: lodash, status: not_affected, reason: \"the polluted path is never called\"}\n        - {id: MAL-2026-1, status: fixed, reason: \"replaced by express in the next commit\"}\n        - {id: GHSA-cccc, status: not_affected, reason: \"only used in tests\"}")
	if res := r.Run("deps", "check"); res.Code != 0 || !strings.Contains(res.Stdout, "silenced by deps.vex (not_affected: the polluted path") ||
		!strings.Contains(res.Stdout, "0 findings") {
		t.Fatalf("with VEX: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}

	setTop(t, dir, "deps", "deps:\n    advisories: [osv-missing]")
	if res := r.Run("deps", "check"); res.Code != 4 || !strings.Contains(res.Stderr, "AR-E0969") {
		t.Fatalf("a missing database: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	testkit.WriteFile(t, dir, "osv/npm/broken.json", `{"summary":"no id"}`)
	setTop(t, dir, "deps", "deps:\n    advisories: [osv]")
	if res := r.Run("deps", "check"); res.Code != 4 || !strings.Contains(res.Stderr, "broken.json") {
		t.Fatalf("a broken record: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
}
