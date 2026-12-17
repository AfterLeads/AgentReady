package engine

import (
	"encoding/json"
	"os"

	"github.com/afterleads/agentready/internal/eventlog"
)

// approvalDecided are the fields of an approval record that say what was approved and how it was decided; consuming
// the approval at the merge changes only the others.
var approvalDecided = []string{"id", "kind", "subject", "summary", "request", "decision"}

// EvidenceTrailer is the merge commit trailer that carries the hash of the evidence manifest.
const EvidenceTrailer = "AgentReady-Evidence"

// EvidenceManifest names the records a merge rests on, each with the SHA-256 of its file in the vault. Its hash goes
// into the merge commit, so the commit can later be checked against the vault's records.
type EvidenceManifest struct {
	Feature string         `json:"feature"`
	Branch  string         `json:"branch"`
	Head    string         `json:"head"`
	Target  string         `json:"target"`
	Records []EvidenceFile `json:"records"`
}

// EvidenceFile is one record of the manifest. Hash is the SHA-256 of the file for a run and a review; for an approval
// it is the canonical hash of the fields in approvalDecided, which the merge's consumption of the approval leaves
// unchanged.
type EvidenceFile struct {
	Kind string `json:"kind"` // run, review or approval
	ID   string `json:"id"`
	Path string `json:"path"` // vault-relative
	Hash string `json:"hash"`
}

// evidenceManifest builds the manifest of a merge and its hash. A record named but missing is an error, so a
// trailer never claims evidence that is not there.
func (e *Engine) evidenceManifest(feature, branch, head, target, run, review, approvalID string) (*EvidenceManifest, string, error) {
	m := &EvidenceManifest{Feature: feature, Branch: branch, Head: head, Target: target, Records: []EvidenceFile{}}
	for _, r := range []struct{ kind, id, path string }{
		{"run", run, "state/runs/" + run + "/run.json"},
		{"review", review, ReviewDir + "/" + review + ".md"},
		{"approval", approvalID, approvalsDir + approvalID + ".json"},
	} {
		if r.id == "" {
			continue
		}
		b, err := os.ReadFile(e.V.Path(r.path))
		if err != nil {
			return nil, "", err
		}
		h := "sha256:" + sha256Hex(b)
		if r.kind == "approval" {
			if h, err = decidedHash(b); err != nil {
				return nil, "", err
			}
		}
		m.Records = append(m.Records, EvidenceFile{Kind: r.kind, ID: r.id, Path: r.path, Hash: h})
	}
	h, err := eventlog.HashOf(m)
	return m, h, err
}

// decidedHash is the canonical hash of the decided fields of an approval record.
func decidedHash(b []byte) (string, error) {
	var all map[string]any
	if err := json.Unmarshal(b, &all); err != nil {
		return "", err
	}
	part := map[string]any{}
	for _, k := range approvalDecided {
		if v, ok := all[k]; ok {
			part[k] = v
		}
	}
	return eventlog.HashOf(part)
}
