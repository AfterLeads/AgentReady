package cli_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/testkit"
)

// TestAR_AC_01355_AGateWithInputsReusesItsPassingResult: a gate with inputs runs once and reuses its passing result
// while the matched files are unchanged; a changed input, --fresh and a failure run it again.
func TestAR_AC_01355_AGateWithInputsReusesItsPassingResult(t *testing.T) {
	r, dir := verifyProject(t)
	testkit.WriteFile(t, dir, "src/a.txt", "one\n")
	counter := filepath.Join(t.TempDir(), "runs")
	setTop(t, dir, "gates", `gates:
    - {id: unit, run: 'echo x >> "`+filepath.ToSlash(counter)+`" && grep -q one src/a.txt', inputs: ["src/**"]}`)
	setTop(t, dir, "gate_profiles", "gate_profiles:\n    task: [unit]")
	runs := func() int {
		b, _ := os.ReadFile(counter)
		return strings.Count(string(b), "x")
	}
	first := data(t, r.Must(t, "verify", "--json"))
	if runs() != 1 {
		t.Fatalf("first run: %d", runs())
	}
	second := data(t, r.Must(t, "verify", "--json"))
	g := second["gates"].([]any)[0].(map[string]any)
	if runs() != 1 || g["reused"] != first["id"] || !strings.Contains(g["summary"].(string), "reused the passing result of "+first["id"].(string)) {
		t.Fatalf("second run: %d %v", runs(), g)
	}
	testkit.WriteFile(t, dir, "other.txt", "not an input\n")
	r.Must(t, "verify")
	if runs() != 1 {
		t.Fatal("a file outside the inputs ran the gate again")
	}
	r.Must(t, "verify", "--fresh")
	if runs() != 2 {
		t.Fatal("--fresh reused the result")
	}
	testkit.WriteFile(t, dir, "src/a.txt", "two\n")
	if res := r.Run("verify"); res.Code != 1 || runs() != 3 {
		t.Fatalf("a changed input: %d, runs %d", res.Code, runs())
	}
	if res := r.Run("verify"); res.Code != 1 || runs() != 4 {
		t.Fatalf("a failure ran again: %d, runs %d", res.Code, runs())
	}
	testkit.WriteFile(t, dir, "src/a.txt", "one\n")
	if out := r.Must(t, "verify").Stdout; runs() != 4 || !strings.Contains(out, "reused the passing result") {
		t.Fatalf("back to the passing inputs: runs %d\n%s", runs(), out)
	}
}

// TestAR_AC_01355_TheMergeCommitCarriesTheEvidenceHash: the merge commit's AgentReady-Evidence trailer is the hash of
// the manifest kept with the merge run, and each record in it matches its file in the vault.
func TestAR_AC_01355_TheMergeCommitCarriesTheEvidenceHash(t *testing.T) {
	p := newMergeProject(t)
	d := data(t, p.impl.Must(t, "merge", p.feat, "--json"))
	msg := p.git(t, "log", "-1", "--format=%B", "main")
	trailer := ""
	for _, l := range strings.Split(msg, "\n") {
		if v, ok := strings.CutPrefix(l, "AgentReady-Evidence: "); ok {
			trailer = v
		}
	}
	if trailer == "" || trailer != d["evidence"] {
		t.Fatalf("trailer %q, result %v:\n%s", trailer, d["evidence"], msg)
	}
	vault := filepath.Join(p.dir, ".agentready")
	b, err := os.ReadFile(filepath.Join(vault, "state", "runs", d["run"].(string), "evidence.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m struct {
		Feature string `json:"feature"`
		Records []struct {
			Kind, ID, Path, Hash string
		} `json:"records"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	var raw any
	_ = json.Unmarshal(b, &raw)
	if h, _ := eventlog.HashOf(raw); h != trailer {
		t.Fatalf("the manifest hashes to %s, the trailer says %s", h, trailer)
	}
	kinds := ""
	for _, rec := range m.Records {
		kinds += rec.Kind + " "
		f, err := os.ReadFile(filepath.Join(vault, filepath.FromSlash(rec.Path)))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(f)
		want := "sha256:" + hex.EncodeToString(sum[:])
		if rec.Kind == "approval" { // what was approved and the decision; consuming it changed the rest
			var all map[string]any
			_ = json.Unmarshal(f, &all)
			part := map[string]any{}
			for _, k := range []string{"id", "kind", "subject", "summary", "request", "decision"} {
				if v, ok := all[k]; ok {
					part[k] = v
				}
			}
			want, _ = eventlog.HashOf(part)
			if all["status"] != "consumed" {
				t.Fatalf("the approval is %v", all["status"])
			}
		}
		if want != rec.Hash {
			t.Fatalf("%s %s does not match its file", rec.Kind, rec.ID)
		}
	}
	if m.Feature != p.feat || kinds != "run review approval " {
		t.Fatalf("manifest: %s %q", m.Feature, kinds)
	}
}
