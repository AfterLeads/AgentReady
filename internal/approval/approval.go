// Package approval holds the approval record, the per-user sealing key and the seal.
//
// A human decision is only trusted when the record that carries it is sealed: mac is the HMAC-SHA-256 of the
// canonical record without the mac field, keyed with 32 random bytes kept in the user directory, outside every
// repository, readable by the user only. A record whose seal is missing or wrong is ignored and reported.
package approval

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/platform"
)

// Kinds of approval.
const (
	KindMerge        = "merge"
	KindPhaseGate    = "phase-gate"
	KindPlanRevision = "plan-revision"
	KindRequest      = "request"
	KindEscalation   = "escalation"
	KindPolicy       = "policy"
	KindStopClear    = "stop-clear"
	KindUninstall    = "uninstall"
)

// Status values.
const (
	Pending     = "pending"
	Approved    = "approved"
	Denied      = "denied"
	Expired     = "expired"
	Invalidated = "invalidated"
	Consumed    = "consumed"
	Cancelled   = "cancelled"
)

// Live reports whether an approval in this status still matters: pending or approved.
func Live(status string) bool { return status == Pending || status == Approved }

// Record is an approval record, records/approvals/AR-APR-*.json.
type Record struct {
	V           int       `json:"v"`
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	Status      string    `json:"status"`
	CreatedAt   string    `json:"created_at"`
	ExpiresAt   string    `json:"expires_at"`
	Subject     Subject   `json:"subject"`
	RequestedBy Requester `json:"requested_by"`
	Summary     Summary   `json:"summary"`
	HumanTest   []Step    `json:"human_test"`
	NoTest      string    `json:"human_test_none,omitempty"`
	Request     *Request  `json:"request,omitempty"`
	Mandate     *Mandate  `json:"mandate,omitempty"` // plan revision under profile lazy: what the approval also grants
	Decision    *Decision `json:"decision"`
	ConsumedAt  *string   `json:"consumed_at"`
	EndedAt     string    `json:"ended_at,omitempty"`   // when it became invalidated, expired or cancelled
	EndReason   string    `json:"end_reason,omitempty"` // why
	MAC         string    `json:"mac"`
}

// Subject is what the approval is bound to.
type Subject struct {
	Feature      string   `json:"feature,omitempty"`
	Phase        string   `json:"phase,omitempty"`
	Branch       string   `json:"branch,omitempty"`
	Head         string   `json:"head,omitempty"`
	Tree         string   `json:"tree,omitempty"`
	Target       string   `json:"target,omitempty"`
	Plan         string   `json:"plan,omitempty"`
	PlanRevision int      `json:"plan_revision,omitempty"`
	PlanHash     string   `json:"plan_hash,omitempty"`
	Tasks        []string `json:"tasks"`
	Reviews      []string `json:"reviews"`
	Runs         []string `json:"runs"`
}

// Requester is the session that asked.
type Requester struct {
	Session string `json:"session,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Model   string `json:"model,omitempty"`
}

// Decision is the human decision.
type Decision struct {
	By       string `json:"by"`
	Channel  string `json:"channel"`
	OSUser   string `json:"os_user"`
	At       string `json:"at"`
	Approved bool   `json:"approved"`
	Note     string `json:"note"`
}

// Summary is what the card shows besides the subject.
type Summary struct {
	Title      string   `json:"title,omitempty"`
	Commits    int      `json:"commits,omitempty"`
	Files      int      `json:"files,omitempty"`
	Insertions int      `json:"insertions,omitempty"`
	Deletions  int      `json:"deletions,omitempty"`
	Closes     []string `json:"closes,omitempty"`
	Review     string   `json:"review,omitempty"`
	Verify     string   `json:"verify,omitempty"`
	Overview   []string `json:"overview,omitempty"`
	// Workflow is the plan's workflow as a person reads it ("Bug fix (bugfix)") and WorkflowReason the agent's one line.
	Workflow       string `json:"workflow,omitempty"`
	WorkflowReason string `json:"workflow_reason,omitempty"`
	Sandbox        bool   `json:"sandbox,omitempty"`
}

// Request is what an action request asks for: the exact effect, the paths, refs or command, the risk and
// the reason. Nothing runs until a human approves it, and then only once.
type Request struct {
	Kind       string      `json:"kind"` // delete-file, delete-branch, delete-tag, command, policy, worktree-remove, remote-protect
	Reason     string      `json:"reason"`
	Effect     string      `json:"effect"`
	Exact      string      `json:"exact"` // the exact operation, as a command line
	Risk       string      `json:"risk"`
	Task       string      `json:"task,omitempty"`
	Files      []File      `json:"files,omitempty"`
	Ref        string      `json:"ref,omitempty"` // refs/heads/… or refs/tags/…
	Oid        string      `json:"oid,omitempty"` // the ref's value when requested
	Tag        *TagInfo    `json:"tag,omitempty"`
	Argv       []string    `json:"argv,omitempty"`
	Dir        string      `json:"dir,omitempty"`        // relative to the working tree's root
	Worktree   string      `json:"worktree,omitempty"`   // worktree-remove: the absolute path of the worktree
	Payload    string      `json:"payload,omitempty"`    // remote-protect: the settings sent to GitHub
	Gate       string      `json:"gate,omitempty"`       // waiver: the gate it skips
	Feature    string      `json:"feature,omitempty"`    // waiver, scope: the feature it covers, when it covers a feature rather than a task
	Paths      []string    `json:"paths,omitempty"`      // scope: the path patterns added to the feature's scope
	Dependency *Dependency `json:"dependency,omitempty"` // dependency: the dependency it records
	Policy     string      `json:"policy,omitempty"`
	Weakens    []string    `json:"weakens,omitempty"`
	RanAt      string      `json:"ran_at,omitempty"`
	RanHead    string      `json:"ran_head,omitempty"`
	Outcome    string      `json:"outcome,omitempty"`
}

// Mandate is what a person grants, under profile lazy, when they approve a plan revision: the engine may approve the
// plan's features on their behalf within these limits. It is part of the sealed record, so it holds only as the person
// saw it on the card; config.yaml can narrow it later, never widen it.
type Mandate struct {
	Policy string      `json:"policy"` // the hash of the guarded policy the person saw
	Lazy   config.Lazy `json:"lazy"`
}

// Dependency is what a dependency request records: a dependency at one version under one licence, or (with Files)
// only the licence the human was told about for one manifest or lockfile content.
type Dependency struct {
	Name    string `json:"name,omitempty"`
	Version string `json:"version,omitempty"`
	Licence string `json:"licence,omitempty"`
}

// File is one path of a request (delete-file, dependency) with its content hash when requested.
type File struct {
	Path    string `json:"path"`
	Tracked bool   `json:"tracked"`
	Hash    string `json:"hash"` // sha256 of the content
	Backup  string `json:"backup,omitempty"`
}

// TagInfo keeps a deleted tag recoverable.
type TagInfo struct {
	Name    string `json:"name"`
	Object  string `json:"object"` // the tag object, or the commit for a lightweight tag
	Target  string `json:"target"` // the commit it points at
	Message string `json:"message,omitempty"`
}

// Step is one step of the human test script.
type Step struct {
	Do     string `json:"do"`
	Expect string `json:"expect"`
}

// KeyFile is the name of the key in the user directory.
const KeyFile = "approval.key"

// KeyPath is where the key lives.
func KeyPath() (string, error) {
	d, err := platform.UserDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, KeyFile), nil
}

// KeyProblem says why the key cannot be used.
type KeyProblem struct {
	Path   string
	Reason string
}

func (k *KeyProblem) Error() string { return k.Path + ": " + k.Reason }

// LoadKey reads the key, creating it on first use when create is set. It refuses a key inside any of the given
// repository roots and a key whose permissions are wider than user-only.
func LoadKey(roots []string, create bool) ([]byte, string, error) {
	path, err := KeyPath()
	if err != nil {
		return nil, "", err
	}
	if p := inside(path, roots); p != "" {
		return nil, path, &KeyProblem{Path: path, Reason: "the key lies inside the repository " + p + "; set AGENTREADY_HOME to a directory outside every repository"}
	}
	if !platform.Exists(path) {
		if !create {
			return nil, path, &KeyProblem{Path: path, Reason: "no key yet; it is created by the first approval request"}
		}
		k, err := NewKey()
		if err != nil {
			return nil, path, err
		}
		if err := platform.WritePrivate(path, []byte(hex.EncodeToString(k)+"\n")); err != nil {
			return nil, path, err
		}
		return k, path, nil
	}
	if err := platform.CheckPrivate(path); err != nil {
		return nil, path, &KeyProblem{Path: path, Reason: err.Error()}
	}
	raw, err := platform.ReadFile(path, 1024)
	if err != nil {
		return nil, path, err
	}
	k, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(k) != 32 {
		return nil, path, &KeyProblem{Path: path, Reason: "the key is not 32 bytes in hexadecimal"}
	}
	return k, path, nil
}

// NewKey returns 32 random bytes.
func NewKey() ([]byte, error) {
	k := make([]byte, 32)
	if _, err := (core.SystemRandom{}).Read(k); err != nil {
		return nil, err
	}
	return k, nil
}

// WriteKey replaces the key file (key rotate).
func WriteKey(k []byte) error {
	path, err := KeyPath()
	if err != nil {
		return err
	}
	return platform.WritePrivate(path, []byte(hex.EncodeToString(k)+"\n"))
}

func inside(path string, roots []string) string {
	for _, r := range roots {
		if r != "" && platform.Within(r, path) {
			return r
		}
	}
	return ""
}

// Seal computes the record's mac.
func Seal(key []byte, r *Record) (string, error) {
	c := *r
	c.MAC = ""
	b, err := canonicalWithoutMAC(&c)
	if err != nil {
		return "", err
	}
	m := hmac.New(sha256.New, key)
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil)), nil
}

// Sign sets the record's mac.
func Sign(key []byte, r *Record) error {
	mac, err := Seal(key, r)
	if err != nil {
		return err
	}
	r.MAC = mac
	return nil
}

// ErrSeal is returned for a missing or wrong seal.
var ErrSeal = errors.New("the seal is missing or does not match")

// Verify checks the record's mac.
func Verify(key []byte, r *Record) error {
	if r.MAC == "" {
		return ErrSeal
	}
	want, err := Seal(key, r)
	if err != nil {
		return err
	}
	got, err := hex.DecodeString(r.MAC)
	if err != nil {
		return ErrSeal
	}
	w, _ := hex.DecodeString(want)
	if !hmac.Equal(got, w) {
		return ErrSeal
	}
	return nil
}

func canonicalWithoutMAC(r *Record) ([]byte, error) {
	raw, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	delete(m, "mac")
	return eventlog.Canonical(m)
}

// Parse reads a record.
func Parse(b []byte) (*Record, error) {
	var r Record
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("not an approval record: %w", err)
	}
	return &r, nil
}
