package cli_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// TestAR_AC_01345_DepsReviewNamesRiskyLockfileChanges: against the committed lockfile, a version whose checksum
// changed, a package from a git repository or an unknown host, and one whose source moved between registries fail the review; an install script and a
// downgrade are listed for a reviewer without failing it; additions, upgrades and removals are listed; a plain
// upgrade passes; an unknown base is refused.
func TestAR_AC_01345_DepsReviewNamesRiskyLockfileChanges(t *testing.T) {
	r, dir := verifyProject(t)
	reg := "https://registry.npmjs.org/"
	testkit.WriteFile(t, dir, "web/package-lock.json", `{"lockfileVersion":3,"packages":{"":{},
		"node_modules/a":{"version":"1.0.0","resolved":"`+reg+`a.tgz","integrity":"sha512-old"},
		"node_modules/b":{"version":"2.0.0","resolved":"`+reg+`b.tgz"},
		"node_modules/c":{"version":"3.0.0","resolved":"`+reg+`c.tgz"},
		"node_modules/gone":{"version":"1.0.0","resolved":"`+reg+`gone.tgz"},
		"node_modules/m":{"version":"1.0.0","resolved":"`+reg+`m.tgz"},
		"node_modules/up":{"version":"1.0.0","resolved":"`+reg+`up.tgz"}}}`)
	testkit.Git(t, dir, "checkout", "-q", "-b", "work")
	testkit.Git(t, dir, "add", "-A")
	testkit.Git(t, dir, "commit", "-q", "--no-verify", "-m", "chore: lock")
	testkit.WriteFile(t, dir, "web/package-lock.json", `{"lockfileVersion":3,"packages":{"":{},
		"node_modules/a":{"version":"1.0.0","resolved":"`+reg+`a.tgz","integrity":"sha512-new"},
		"node_modules/b":{"version":"1.9.0","resolved":"`+reg+`b.tgz","hasInstallScript":true},
		"node_modules/c":{"version":"3.0.0","resolved":"https://evil.example/c.tgz"},
		"node_modules/fresh":{"version":"0.1.0","resolved":"git+ssh://git@github.com/x/fresh.git"},
		"node_modules/m":{"version":"1.0.0","resolved":"https://registry.yarnpkg.com/m.tgz"},
		"node_modules/up":{"version":"1.1.0","resolved":"`+reg+`up.tgz"}}}`)
	res := r.Run("deps", "review", "--base", "HEAD", "--json")
	var d struct {
		Changes []struct {
			Name, Kind string
			Risks      []string
		} `json:"changes"`
		Risky int `json:"risky"`
	}
	var env struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(res.Stdout), &env); err != nil || json.Unmarshal(env.Data, &d) != nil {
		t.Fatalf("json: %s %v", res.Stdout, err)
	}
	got := map[string]string{}
	for _, c := range d.Changes {
		got[c.Name] = c.Kind + " " + strings.Join(c.Risks, ",")
	}
	want := map[string]string{"a": "changed-hash changed-hash", "b": "downgraded downgrade,install-scripts", "c": "source-changed unusual-source", "m": "source-changed moved-source",
		"fresh": "added unusual-source", "gone": "removed ", "up": "upgraded "}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %q, want %q", k, got[k], v)
		}
	}
	if res.Code != 1 || d.Risky != 4 || !strings.Contains(res.Stdout+res.Stderr, "AR-E0985") {
		t.Fatalf("risky: %d %d %s", res.Code, d.Risky, res.Stderr)
	}

	// A second version beside an existing one is a change of its own: here from a git repository, and a changed
	// checksum on that nested version is seen too.
	nested := strings.Replace(plainUpgrade(reg), `"node_modules/up":`, `"node_modules/x/node_modules/up":{"version":"0.9.0","resolved":"git+https://evil.example/up.git"},
		"node_modules/up":`, 1)
	testkit.WriteFile(t, dir, "web/package-lock.json", nested)
	if res := r.Run("deps", "review", "--base", "HEAD"); res.Code != 1 || !strings.Contains(res.Stdout, "added          npm/up 0.9.0") ||
		!strings.Contains(res.Stdout, "git repository") {
		t.Fatalf("a nested second version: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	testkit.WriteFile(t, dir, "web/package-lock.json", plainUpgrade(reg))
	if res := r.Run("deps", "review", "--base", "HEAD"); res.Code != 0 || !strings.Contains(res.Stdout, "upgraded       npm/b 2.0.0 -> 2.1.0") ||
		!strings.Contains(res.Stdout, "1 lockfile change since HEAD, 0 to look at before merging") {
		t.Fatalf("a plain upgrade: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res := r.Run("deps", "review"); res.Code != 0 || !strings.Contains(res.Stdout, "added          npm/gone 1.0.0") {
		t.Fatalf("against main, where the lockfile did not exist: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res := r.Run("deps", "review", "--base", "no-such-ref"); res.Code != 2 || !strings.Contains(res.Stderr, "AR-E0005") {
		t.Fatalf("an unknown base: %d %s", res.Code, res.Stderr)
	}
}

// plainUpgrade is the committed lockfile with one plain upgrade, of b.
func plainUpgrade(reg string) string {
	return `{"lockfileVersion":3,"packages":{"":{},
		"node_modules/a":{"version":"1.0.0","resolved":"` + reg + `a.tgz","integrity":"sha512-old"},
		"node_modules/b":{"version":"2.1.0","resolved":"` + reg + `b.tgz"},
		"node_modules/c":{"version":"3.0.0","resolved":"` + reg + `c.tgz"},
		"node_modules/gone":{"version":"1.0.0","resolved":"` + reg + `gone.tgz"},
		"node_modules/m":{"version":"1.0.0","resolved":"` + reg + `m.tgz"},
		"node_modules/up":{"version":"1.0.0","resolved":"` + reg + `up.tgz"}}}`
}

// TestAR_AC_01346_DepsSettingsAndSBOM: each package manager's release-age setting is read where it lives and in its
// own unit (npm days, pnpm minutes, uv durations), a missing or short one fails with the line to add, Yarn classic is
// left out, deps.min_release_days: 0 checks nothing; 'deps sbom' writes SPDX and CycloneDX of the locked packages.
func TestAR_AC_01346_DepsSettingsAndSBOM(t *testing.T) {
	r, dir := verifyProject(t)
	testkit.WriteFile(t, dir, "web/package-lock.json", `{"lockfileVersion":3,"packages":{"":{},"node_modules/a":{"version":"1.0.0"}}}`)
	testkit.WriteFile(t, dir, "web/.npmrc", "min-release-age=3\n")
	testkit.WriteFile(t, dir, "app/pnpm-lock.yaml", "lockfileVersion: '9.0'\npackages:\n  b@1.0.0:\n    resolution: {integrity: sha512-x}\n")
	testkit.WriteFile(t, dir, "py/uv.lock", "[[package]]\nname = \"httpx\"\nversion = \"0.27.0\"\nsource = { registry = \"https://pypi.org/simple\" }\n")
	testkit.WriteFile(t, dir, "py/pyproject.toml", "[project]\nname = \"x\"\n\n[tool.uv]\nexclude-newer = \"1 week\"\n")
	testkit.WriteFile(t, dir, "old/yarn.lock", "# yarn lockfile v1\n\nleft-pad@^1.3.0:\n  version \"1.3.0\"\n")
	res := r.Run("deps", "settings")
	if res.Code != 1 || !strings.Contains(res.Stdout, "short    npm   web/.npmrc: min-release-age 3 is less than 7 days; add: min-release-age=7") ||
		!strings.Contains(res.Stdout, "missing  pnpm  app/pnpm-workspace.yaml: minimumReleaseAge not set; add: minimumReleaseAge: 10080") ||
		!strings.Contains(res.Stdout, `ok       uv    py/pyproject.toml: exclude-newer = "1 week" (7 days)`) || strings.Contains(res.Stdout, "yarn") ||
		!strings.Contains(res.Stderr, "AR-E0986") {
		t.Fatalf("settings: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	testkit.WriteFile(t, dir, "web/.npmrc", "min-release-age = 7 # a week\n")
	testkit.WriteFile(t, dir, "app/pnpm-workspace.yaml", "packages:\n  - '.'\nminimumReleaseAge: 10080\n")
	if res := r.Run("deps", "settings"); res.Code != 0 {
		t.Fatalf("all set: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	testkit.WriteFile(t, dir, "app/pnpm-workspace.yaml", "minimumReleaseAge: 60\n")
	setTop(t, dir, "deps", "deps:\n    min_release_days: 0")
	if res := r.Run("deps", "settings"); res.Code != 0 || !strings.Contains(res.Stdout, "checks nothing") && !strings.Contains(res.Stdout, "no release-age setting is checked") {
		t.Fatalf("turned off: %d %s", res.Code, res.Stdout)
	}

	res = r.Run("deps", "sbom")
	if res.Code != 0 || !strings.Contains(res.Stdout, `"spdxVersion": "SPDX-2.3"`) || !strings.Contains(res.Stdout, "pkg:npm/a@1.0.0") ||
		!strings.Contains(res.Stdout, "pkg:pypi/httpx@0.27.0") {
		t.Fatalf("spdx: %d %s %s", res.Code, res.Stdout, res.Stderr)
	}
	if res := r.Run("deps", "sbom", "--format", "cyclonedx"); res.Code != 0 || !strings.Contains(res.Stdout, `"bomFormat": "CycloneDX"`) {
		t.Fatalf("cyclonedx: %d %s", res.Code, res.Stdout)
	}
	if res := r.Run("deps", "sbom", "--format", "xml"); res.Code == 0 {
		t.Fatal("an unknown format was accepted")
	}
}
