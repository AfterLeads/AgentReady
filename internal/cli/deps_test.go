package cli_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestAR_AC_10071_AManifestOrLockfileChangeNeedsADependencyRecord(t *testing.T) {
	p := newRequestProject(t)
	r, dir := p.r, p.dir
	precommit := func() testkit.Result { return r.Run("hook", "pre-commit") }
	commit := func() { testkit.Git(t, dir, "commit", "-q", "--no-verify", "-m", "deps") }

	// A new dependency in go.mod without a record is refused.
	testkit.WriteFile(t, dir, "go.mod", "module example.com/app\n\ngo 1.27\n\nrequire github.com/google/uuid v1.6.0\n")
	testkit.WriteFile(t, dir, "go.sum", "github.com/google/uuid v1.6.0 h1:x\n")
	testkit.Git(t, dir, "add", "go.mod", "go.sum")
	if res := precommit(); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0963") || !strings.Contains(res.Stderr, "github.com/google/uuid@v1.6.0 in go.mod") {
		t.Fatalf("a dependency without a record is refused: %d %s", res.Code, res.Stderr)
	}
	// A licence that is not on the allowlist is refused when filed.
	if res := r.Run("request", "dependency", "--name", "github.com/google/uuid", "--version", "v1.6.0", "--licence", "GPL-3.0-only", "--reason", "ids"); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0919") {
		t.Fatalf("a licence off the allowlist: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("request", "dependency", "--file", "README.md", "--reason", "x"); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0918") {
		t.Fatalf("a file that is no manifest: %d %s", res.Code, res.Stderr)
	}
	id, card := p.file(t, "dependency", "--name", "github.com/google/uuid", "--version", "v1.6.0", "--licence", "(MIT OR BSD-3-Clause)", "--reason", "stable ids for exports")
	if !strings.Contains(card, "record github.com/google/uuid@v1.6.0 ((MIT OR BSD-3-Clause)) as an approved dependency") {
		t.Fatalf("the card names the dependency:\n%s", card)
	}
	if res := precommit(); res.Code == 0 {
		t.Fatal("still refused while the request is pending")
	}
	p.approve(t, id)
	if res := precommit(); res.Code != 0 {
		t.Fatalf("with an approved record the commit passes: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("request", "run", id); res.Code == 0 {
		t.Fatal("a dependency record has nothing to run")
	}
	commit()

	// A pre-approved name needs no request; the lockfile beside a staged manifest comes with it.
	setTop(t, dir, "deps", "deps:\n    preapproved: [lodash]\n    licences: [MIT, Apache-2.0, BSD-2-Clause, BSD-3-Clause, ISC, 0BSD, MPL-2.0]")
	testkit.WriteFile(t, dir, "web/package.json", `{"name":"web","dependencies":{"lodash":"^4.17.21"}}`+"\n")
	testkit.WriteFile(t, dir, "web/package-lock.json", `{"lockfileVersion":3}`+"\n")
	testkit.Git(t, dir, "add", "web")
	if res := precommit(); res.Code != 0 {
		t.Fatalf("a pre-approved dependency passes: %d %s", res.Code, res.Stderr)
	}
	if res := r.Run("request", "dependency", "--name", "lodash", "--version", "4.17.21", "--licence", "MIT", "--reason", "x"); res.Code == 0 || !strings.Contains(res.Stderr, "AR-E0962") {
		t.Fatalf("a covered dependency needs no request: %d %s", res.Code, res.Stderr)
	}
	commit()

	// A manifest edit that changes no dependency does not bring a lockfile with it.
	testkit.WriteFile(t, dir, "web/package.json", `{"name":"web","description":"the web app","dependencies":{"lodash":"^4.17.21"}}`+"\n")
	testkit.WriteFile(t, dir, "web/package-lock.json", `{"lockfileVersion":3,"packages":{"node_modules/evil":{"version":"1.0.0"}}}`+"\n")
	testkit.Git(t, dir, "add", "web")
	if res := precommit(); res.Code == 0 || !strings.Contains(res.Stderr, "the content of web/package-lock.json") {
		t.Fatalf("a lockfile beside a cosmetic manifest edit is refused: %d %s", res.Code, res.Stderr)
	}
	testkit.Git(t, dir, "checkout", "HEAD", "--", "web")

	// A lockfile that changes alone needs a record of its exact content.
	testkit.WriteFile(t, dir, "web/package-lock.json", `{"lockfileVersion":3,"packages":{}}`+"\n")
	testkit.Git(t, dir, "add", "web/package-lock.json")
	if res := precommit(); res.Code == 0 || !strings.Contains(res.Stderr, "the content of web/package-lock.json") {
		t.Fatalf("a lockfile alone is refused: %d %s", res.Code, res.Stderr)
	}
	lock, _ := p.file(t, "dependency", "--file", "web/package-lock.json", "--licence", "MIT", "--reason", "npm audit fix")
	p.approve(t, lock)
	if res := precommit(); res.Code != 0 {
		t.Fatalf("the approved content passes: %d %s", res.Code, res.Stderr)
	}
	// Other content is not covered by that record.
	testkit.WriteFile(t, dir, "web/package-lock.json", `{"lockfileVersion":3,"packages":{"x":{}}}`+"\n")
	testkit.Git(t, dir, "add", "web/package-lock.json")
	if res := precommit(); res.Code == 0 {
		t.Fatal("different content needs its own record")
	}
	// Removing a dependency needs nothing.
	testkit.Git(t, dir, "checkout", "--", ".")
	testkit.Git(t, dir, "reset", "-q")
	testkit.WriteFile(t, dir, "web/package.json", `{"name":"web","dependencies":{}}`+"\n")
	testkit.Git(t, dir, "add", "web/package.json")
	if res := precommit(); res.Code != 0 {
		t.Fatalf("a removal passes: %d %s", res.Code, res.Stderr)
	}
}
