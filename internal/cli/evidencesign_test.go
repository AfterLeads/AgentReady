package cli_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// signEvidence turns evidence.sign on in the project's config.
func signEvidence(t *testing.T, dir string) {
	t.Helper()
	cfg := filepath.Join(dir, ".agentready", "config.yaml")
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^(\s+)sign: false$`)
	if !re.Match(b) {
		t.Fatalf("config.yaml has no evidence sign line:\n%s", b)
	}
	if err := os.WriteFile(cfg, re.ReplaceAll(b, []byte("${1}sign: true")), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestAR_AC_01370_WithSigningOnAMergeNeedsTheKeyAndSignsItsEvidenceNote: with evidence.sign on and no key the merge
// stops before its commit; once a person has made the key, the merge commit gets a signed note under
// refs/notes/agentready-evidence that evidence verify checks against the public key.
func TestAR_AC_01370_WithSigningOnAMergeNeedsTheKeyAndSignsItsEvidenceNote(t *testing.T) {
	p := newMergeProject(t)
	signEvidence(t, p.dir)
	before := p.git(t, "rev-parse", "main")
	res := p.impl.Run("merge", p.feat, "--json")
	if c := errCode(t, res); c != "AR-E0992" || res.Code != 4 {
		t.Fatalf("a merge without the key stops: %d %s\n%s", res.Code, c, res.Stdout)
	}
	if now := p.git(t, "rev-parse", "main"); now != before {
		t.Fatalf("no merge commit without the key: %s -> %s", before, now)
	}
	if res := p.impl.Run("evidence", "key"); res.Code != 5 {
		t.Fatalf("an agent cannot make the key: %d %s", res.Code, res.Stderr)
	}
	pubPath := filepath.Join(t.TempDir(), "evidence.pub")
	out := p.human().RunHuman("evidence", "key", "--public", pubPath)
	if out.Code != 0 || !strings.Contains(out.Stdout, "Made the evidence key ed25519:") {
		t.Fatalf("evidence key: %d %s %s", out.Code, out.Stdout, out.Stderr)
	}
	pub, err := os.ReadFile(pubPath)
	if err != nil || !strings.Contains(string(pub), "AGENTREADY ED25519 PUBLIC KEY") {
		t.Fatalf("the public key file: %v\n%s", err, pub)
	}
	priv := filepath.Join(os.Getenv("AGENTREADY_HOME"), "evidence.key")
	if rel, err := filepath.Rel(p.dir, priv); err == nil && !strings.HasPrefix(rel, "..") {
		t.Fatalf("the private key lies inside the repository: %s", priv)
	}
	if again := p.human().RunHuman("evidence", "key"); again.Code != 0 || !strings.Contains(again.Stdout, "The evidence key ed25519:") {
		t.Fatalf("a second run shows the existing key: %d %s", again.Code, again.Stdout)
	}
	d := data(t, p.impl.Must(t, "merge", p.feat, "--json"))
	note := p.git(t, "notes", "--ref=refs/notes/agentready-evidence", "show", "main")
	for _, want := range []string{`"format": "agentready-evidence/1"`, `"hash": "` + d["evidence"].(string) + `"`, `"alg": "ed25519"`} {
		if !strings.Contains(note, want) {
			t.Fatalf("the note lacks %s:\n%s", want, note)
		}
	}
	v := data(t, p.impl.Must(t, "evidence", "verify", "main", "--key", pubPath, "--json"))
	cs, _ := v["commits"].([]any)
	if len(cs) != 1 || v["failed"] != float64(0) {
		t.Fatalf("one signed merge verifies: %v", v)
	}
	if c := cs[0].(map[string]any); c["ok"] != true || c["signed"] != true || c["feature"] != p.feat {
		t.Fatalf("the check: %v", c)
	}
}

// TestAR_AC_01371_EvidenceVerifyFindsMissingAlteredAndUnsignedNotesWithoutAVault: evidence verify reads git only,
// so it runs in a clone without the vault; it fails a merge whose note is missing, altered or, with --key, unsigned.
func TestAR_AC_01371_EvidenceVerifyFindsMissingAlteredAndUnsignedNotesWithoutAVault(t *testing.T) {
	p := newMergeProject(t)
	p.impl.Must(t, "merge", p.feat, "--json")
	clone := filepath.Join(t.TempDir(), "clone")
	testkit.Git(t, filepath.Dir(clone), "clone", "-q", "-b", "main", p.dir, clone)
	testkit.Git(t, clone, "fetch", "-q", "origin", "refs/notes/agentready-evidence:refs/notes/agentready-evidence")
	if _, err := os.Stat(filepath.Join(clone, ".agentready", "config.yaml")); err == nil {
		t.Fatal("the clone should have no vault")
	}
	r := &testkit.Runner{Dir: clone}
	v := data(t, r.Must(t, "evidence", "verify", "--json"))
	if cs, _ := v["commits"].([]any); len(cs) != 1 || cs[0].(map[string]any)["ok"] != true || cs[0].(map[string]any)["signed"] != false {
		t.Fatalf("an unsigned note verifies without --key: %v", v)
	}
	// An unsigned note fails against a key.
	h := p.human().RunHuman("evidence", "key", "--public", filepath.Join(clone, "evidence.pub"))
	if h.Code != 0 {
		t.Fatalf("evidence key: %d %s", h.Code, h.Stderr)
	}
	expect := func(why string) {
		t.Helper()
		res := r.Run("evidence", "verify", "--key", "evidence.pub", "--json")
		if c := errCode(t, res); c != "AR-E0993" || res.Code != 1 || !strings.Contains(res.Stdout, why) {
			t.Fatalf("verify fails with %q: %d %s\n%s", why, res.Code, c, res.Stdout)
		}
	}
	expect("the note is not signed")
	// An altered manifest no longer matches its hash.
	note := testkit.Git(t, clone, "notes", "--ref=refs/notes/agentready-evidence", "show", "HEAD")
	altered := strings.Replace(note, `"feature": "`+p.feat+`"`, `"feature": "AR-FEAT-9999"`, 1)
	if altered == note {
		t.Fatalf("the note names the feature:\n%s", note)
	}
	testkit.WriteFile(t, clone, "altered.json", altered)
	testkit.Git(t, clone, "notes", "--ref=refs/notes/agentready-evidence", "add", "-f", "-F", "altered.json", "HEAD")
	res := r.Run("evidence", "verify", "--json")
	if c := errCode(t, res); c != "AR-E0993" || !strings.Contains(res.Stdout, "the manifest does not match its hash") {
		t.Fatalf("an altered note fails: %s\n%s", c, res.Stdout)
	}
	// A missing note fails.
	testkit.Git(t, clone, "notes", "--ref=refs/notes/agentready-evidence", "remove", "HEAD")
	res = r.Run("evidence", "verify")
	if res.Code != 1 || !strings.Contains(res.Stdout, "no evidence note") {
		t.Fatalf("a missing note fails: %d\n%s\n%s", res.Code, res.Stdout, res.Stderr)
	}
	if res := r.Run("evidence", "verify", "--key", "missing.pub", "--json"); errCode(t, res) != "AR-E0994" {
		t.Fatalf("an unreadable public key is refused: %s", res.Stdout)
	}
}

// TestEvidenceVerifyRefusesARevisionThatIsAnOption: a revision starting with '-' would reach git log as an option
// (--output=<file> writes a file), so it is refused and nothing is written.
func TestEvidenceVerifyRefusesARevisionThatIsAnOption(t *testing.T) {
	dir := t.TempDir()
	testkit.Git(t, dir, "init", "-q")
	testkit.Git(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "init")
	out := filepath.Join(dir, "written")
	res := (&testkit.Runner{Dir: dir}).Run("evidence", "verify", "--json", "--", "--output="+out)
	if c := errCode(t, res); c != "AR-E0005" || res.Code == 0 {
		t.Fatalf("an option as the revision is refused: %d %s\n%s", res.Code, c, res.Stdout)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("git log wrote the file the option named")
	}
}
