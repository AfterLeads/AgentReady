package engine

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
)

// EvidenceNotesRef holds one evidence note per merge commit, so the evidence travels with the history.
const EvidenceNotesRef = "refs/notes/agentready-evidence"

// EvidenceNoteFormat names the layout of an evidence note.
const EvidenceNoteFormat = "agentready-evidence/1"

// MergeEvidence is the note on a merge commit: the manifest, its hash (also in the commit's trailer) and, when
// evidence.sign is on, an Ed25519 signature of the hash.
type MergeEvidence struct {
	Format    string            `json:"format"`
	Hash      string            `json:"hash"`
	Manifest  *EvidenceManifest `json:"manifest"`
	Signature *NoteSignature    `json:"signature,omitempty"`
}

// NoteSignature is the signature of an evidence note.
type NoteSignature struct {
	Alg string `json:"alg"` // ed25519
	Key string `json:"key"` // approval.KeyID of the public key
	Sig string `json:"sig"` // base64 of the signature of the hash
}

// evidenceSigner loads the signing key when evidence.sign is on. It runs before the merge commit, so a key that
// cannot be used stops the merge instead of leaving an unsigned one.
func (e *Engine) evidenceSigner() (ed25519.PrivateKey, error) {
	if !e.Cfg.Evidence.Sign {
		return nil, nil
	}
	k, path, err := approval.LoadEvidenceKey(e.approvalRoots())
	if err != nil {
		why := err.Error()
		if kp, ok := err.(*approval.KeyProblem); ok {
			why = kp.Reason
		}
		return nil, core.M("AR-E0992", "{path}", path, "{why}", why)
	}
	return k, nil
}

// writeEvidenceNote notes the merge commit with its evidence; it returns a warning when the note cannot be written.
func (e *Engine) writeEvidenceNote(commit, hash string, m *EvidenceManifest, key ed25519.PrivateKey) string {
	n := MergeEvidence{Format: EvidenceNoteFormat, Hash: hash, Manifest: m}
	if key != nil {
		pub, _ := key.Public().(ed25519.PublicKey)
		n.Signature = &NoteSignature{Alg: "ed25519", Key: approval.KeyID(pub),
			Sig: base64.StdEncoding.EncodeToString(ed25519.Sign(key, []byte(hash)))}
	}
	b, err := json.MarshalIndent(n, "", "  ")
	if err == nil {
		err = e.Repo.AddNote(EvidenceNotesRef, commit, string(b)+"\n")
	}
	if err != nil {
		return "the evidence note could not be written: " + firstLine(err.Error())
	}
	return ""
}

// EvidenceCheck is the result of checking one merge commit's evidence.
type EvidenceCheck struct {
	Commit  string `json:"commit"`
	Feature string `json:"feature,omitempty"`
	Hash    string `json:"hash"`
	Signed  bool   `json:"signed"`
	Key     string `json:"key,omitempty"`
	OK      bool   `json:"ok"`
	Problem string `json:"problem,omitempty"`
}

// VerifyEvidence checks the merge commits reachable from rev (at most limit commits are read) that carry the
// evidence trailer: each needs its note, the note's hash must equal the trailer and its manifest, the manifest's
// head must be a parent of the commit, and with pub each note must be signed by that key. It reads git only, so it
// runs where the vault is not, such as in CI.
func VerifyEvidence(repo gitx.Repo, rev string, limit int, pub ed25519.PublicKey) ([]EvidenceCheck, error) {
	if strings.HasPrefix(rev, "-") {
		// git would read it as an option of git log (such as --output=<file>), not as a revision.
		return nil, core.M("AR-E0005", "{value}", rev, "{name}", "the revision", "{reason}", "a revision does not start with '-'",
			"{allowed}", "a commit, a branch or a tag")
	}
	out, err := repo.Run("log", "-n", strconv.Itoa(limit), "--format=%H%x1f%P%x1f%(trailers:key="+EvidenceTrailer+",valueonly,separator=%x2C)%x1e", rev, "--")
	if err != nil {
		return nil, gitx.Wrap(err)
	}
	checks := []EvidenceCheck{}
	for _, rec := range strings.Split(out, "\x1e") {
		f := strings.Split(strings.TrimSpace(rec), "\x1f")
		if len(f) < 3 || strings.TrimSpace(f[2]) == "" {
			continue
		}
		c := EvidenceCheck{Commit: f[0], Hash: strings.TrimSpace(strings.Split(f[2], ",")[0])}
		c.Problem = checkNote(repo, &c, strings.Fields(f[1]), pub)
		c.OK = c.Problem == ""
		checks = append(checks, c)
	}
	return checks, nil
}

func checkNote(repo gitx.Repo, c *EvidenceCheck, parents []string, pub ed25519.PublicKey) string {
	raw, err := repo.Run("notes", "--ref="+EvidenceNotesRef, "show", c.Commit)
	if err != nil {
		return "no evidence note (fetch " + EvidenceNotesRef + " from the remote)"
	}
	var n MergeEvidence
	if json.Unmarshal([]byte(raw), &n) != nil || n.Format != EvidenceNoteFormat || n.Manifest == nil {
		return "the evidence note cannot be read"
	}
	c.Feature, c.Signed = n.Manifest.Feature, n.Signature != nil
	if n.Signature != nil {
		c.Key = n.Signature.Key
	}
	if n.Hash != c.Hash {
		return "the note's hash differs from the commit's trailer"
	}
	if h, err := eventlog.HashOf(n.Manifest); err != nil || h != n.Hash {
		return "the manifest does not match its hash"
	}
	parent := false
	for _, p := range parents {
		parent = parent || p == n.Manifest.Head
	}
	if !parent {
		return "the manifest names head " + gitx.ShortOid(n.Manifest.Head) + ", which is not a parent of the commit"
	}
	if pub == nil {
		return ""
	}
	switch {
	case n.Signature == nil:
		return "the note is not signed"
	case n.Signature.Alg != "ed25519" || n.Signature.Key != approval.KeyID(pub):
		return "signed by another key (" + n.Signature.Key + ")"
	}
	sig, err := base64.StdEncoding.DecodeString(n.Signature.Sig)
	if err != nil || !ed25519.Verify(pub, []byte(n.Hash), sig) {
		return "the signature does not verify"
	}
	return ""
}

// EvidenceKeyResult is the outcome of evidence key.
type EvidenceKeyResult struct {
	Path    string `json:"path"`
	Key     string `json:"key"`    // the key's id, as signed notes name it
	Public  string `json:"public"` // the public key in PEM, to commit to the repository
	Created bool   `json:"created"`
}

// EvidenceKeyCard is the text a person confirms before the signing key is made.
func (e *Engine) EvidenceKeyCard(replace bool) string {
	if replace {
		return "Replace the evidence signing key. Notes signed with the old key keep verifying only against the old public key."
	}
	return "Make the evidence signing key. Merges sign their evidence notes with it while evidence.sign is on."
}

// EvidenceKey makes the evidence signing key, or with an existing key and no replace, shows its public half.
func (e *Engine) EvidenceKey(replace bool) (*EvidenceKeyResult, error) {
	k, path, err := approval.LoadEvidenceKey(e.approvalRoots())
	if err == nil && !replace {
		pub, _ := k.Public().(ed25519.PublicKey)
		return &EvidenceKeyResult{Path: path, Key: approval.KeyID(pub), Public: string(approval.PublicPEM(pub))}, nil
	}
	if kp, ok := err.(*approval.KeyProblem); err != nil && !replace && (!ok || !strings.HasPrefix(kp.Reason, "no evidence key yet")) {
		why := err.Error()
		if ok {
			why = kp.Reason
		}
		return nil, core.M("AR-E0992", "{path}", path, "{why}", why)
	}
	if k, err = approval.NewEvidenceKey(); err != nil {
		return nil, core.Internal(err)
	}
	if path, err = approval.WriteEvidenceKey(k, e.approvalRoots()); err != nil {
		why := err.Error()
		if kp, ok := err.(*approval.KeyProblem); ok {
			why = kp.Reason
		}
		return nil, core.M("AR-E0992", "{path}", path, "{why}", why)
	}
	pub, _ := k.Public().(ed25519.PublicKey)
	return &EvidenceKeyResult{Path: path, Key: approval.KeyID(pub), Public: string(approval.PublicPEM(pub)), Created: true}, nil
}
