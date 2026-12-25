// Package state is the snapshot derived from the worklog. The snapshot is a cache: it is always reproducible by
// replaying every event (state rebuild), and every reducer is a pure function of the event.
package state

import (
	"errors"
	"fmt"
	"sort"

	"github.com/afterleads/agentready/internal/eventlog"
)

// Version is the snapshot format.
const Version = 1

// Snapshot is state/state.json.
type Snapshot struct {
	V             int                    `json:"v"`
	LastSeq       int64                  `json:"last_seq"`
	LastHash      string                 `json:"last_hash"`
	Mode          string                 `json:"mode"`
	DefaultBranch string                 `json:"default_branch"`
	Protected     map[string]string      `json:"protected"` // branch → protection base commit
	InitSteps     []string               `json:"init_steps"`
	Stop          *Stop                  `json:"stop"`
	Sessions      map[string]*Session    `json:"sessions"`
	Plans         map[string]*Plan       `json:"plans"`
	Features      map[string]*Feature    `json:"features"`
	Tasks         map[string]*Task       `json:"tasks"`
	Reviews       map[string]*Review     `json:"reviews"`
	Findings      map[string]*Finding    `json:"findings"`
	Approvals     map[string]*Approval   `json:"approvals"`
	Escalations   map[string]*Escalation `json:"escalations"`
	Phases        map[string]*Phase      `json:"phases"`
	Changes       map[string]*Change     `json:"changes"`             // plan change requests
	LastKnownGood map[string]string      `json:"last_known_good"`     // branch → commit
	LKGRun        map[string]string      `json:"last_known_good_run"` // branch → the verification run behind it
	Verified      map[string]string      `json:"verified"`            // criterion → the run at a protected head whose passing test names it
	Notes         []Note                 `json:"notes"`               // evidence notes (evidence add)
	Hooks         string                 `json:"hooks"`               // "", installed
	Remotes       map[string]string      `json:"remotes"`             // remote → the address last trusted; the sealed record is in the user's folder
	Adapters      map[string]string      `json:"adapters"`            // tool → version
	Items         map[string]string      `json:"items"`               // identifier → vault-relative file, for items AgentReady created
	Policy        *Policy                `json:"policy"`              // the approved policy
	// LazyUnseen lists the merges Lazy mode approved under a mandate since the person's last checkpoint, as
	// "feature tier decision".
	LazyUnseen []string `json:"lazy_unseen,omitempty"`
	// LazyAreas is the trust Lazy mode earned per area of the plan (an epic): its level and the accepted merges in a row.
	LazyAreas map[string]*LazyArea `json:"lazy_areas,omitempty"`
	// LazyFrom is what Lazy mode was switched on over, so that switching it off can put it back.
	LazyFrom *LazyFrom `json:"lazy_from,omitempty"`
	// Interview is what the Lazy mode interview settled for each plan.
	Interview map[string]*Interview `json:"interview,omitempty"`
	// Production is the production bar of Lazy mode: what the product handles, and the evidence for each item.
	Production *Production `json:"production,omitempty"`
	// LazyRescue is the person's hint for the step of a Lazy mode run that got stuck (lazy rescue --hint).
	LazyRescue *LazyRescue `json:"lazy_rescue,omitempty"`
}

// Production is what the product handles (from the interview) and how each production bar item was met.
type Production struct {
	Answered bool                `json:"answered"`
	Data     map[string]bool     `json:"data"`     // accounts, personal_data, payments, public, multi_tenant, uploads
	Evidence map[string]*Settled `json:"evidence"` // item → the evidence note (By is the session or human)
	Waived   map[string]*Settled `json:"waived"`   // item → why it does not apply, decided by a person
	// Matrix is the access matrix: who may do what to which resource, one test per cell.
	Matrix *AccessMatrix `json:"matrix,omitempty"`
}

// AccessMatrix lists the roles (and "logged-out"), the resources and the actions of the product. Each cell
// role:resource:action carries whether it is allowed and the test that tries it.
type AccessMatrix struct {
	Roles     []string               `json:"roles"`
	Resources []string               `json:"resources"`
	Actions   []string               `json:"actions"`
	Cells     map[string]*AccessCell `json:"cells"`
}

// AccessCell is one cell of the access matrix.
type AccessCell struct {
	Expect string `json:"expect"` // allow or deny
	Test   string `json:"test"`   // the name of the test that tries it
	By     string `json:"by"`
}

// Interview is the coverage map of one plan's interview: each area settled, and the new questions found per round.
type Interview struct {
	Project  map[string]*Settled            `json:"project,omitempty"`
	Features map[string]map[string]*Settled `json:"features,omitempty"`
	Rounds   []int                          `json:"rounds,omitempty"`
	// SettledSinceRound is true when an area was settled after the last round of the question hunt: that round did
	// not read it, so another round must.
	SettledSinceRound bool `json:"settled_since_round,omitempty"`
	// Questions are the questions asked outside the areas: by the question hunt, or by an agent during the build
	// instead of guessing. Each open one waits for the person.
	Questions []*Question `json:"questions,omitempty"`
}

// Question is one question for the person, tagged with the interview area (the topic) it belongs to.
type Question struct {
	N          int    `json:"n"`
	Feature    string `json:"feature,omitempty"`
	Topic      string `json:"topic"`
	Text       string `json:"text"`
	AskedBy    string `json:"asked_by"` // the session, or "person"
	At         string `json:"at"`
	Answer     string `json:"answer,omitempty"`
	AnsweredAt string `json:"answered_at,omitempty"`
}

// Settled is how an interview area was settled: answer (the person answered), assumption (the person saw it), or
// n/a (it does not apply).
type Settled struct {
	By   string `json:"by"`
	Note string `json:"note"`
	At   string `json:"at"`
}

// LazyFrom holds the settings Lazy mode replaced when it was switched on.
type LazyFrom struct {
	Profile         string `json:"profile"`
	Granularity     string `json:"granularity"`
	PhaseGate       string `json:"phase_gate"`
	Scope           string `json:"scope"`
	Budgets         string `json:"budgets"`
	MinCompleteness int    `json:"min_completeness"`
	// Kept is true once Lazy mode was switched off without a person: the settings it holds stricter are still in
	// place, until a person switches it off too.
	Kept bool `json:"kept,omitempty"`
}

// LazyArea is the track record of one area under Lazy mode.
type LazyArea struct {
	Level  string `json:"level"` // watched, standard, trusted
	Streak int    `json:"streak"`
}

// Policy is the approved policy: its hash and how it was approved. Its content is state/policy.json.
type Policy struct {
	Hash string `json:"hash"`
	At   string `json:"at"`
	By   string `json:"by"` // adopted, tightened, or the approved policy request
}

// Stop is the emergency stop.
type Stop struct {
	Reason string `json:"reason"`
	By     string `json:"by"`
	At     string `json:"at"`
}

// Session is one agent session.
type Session struct {
	ID       string `json:"id"`
	Tool     string `json:"tool"`
	Model    string `json:"model"`
	Role     string `json:"role"`
	Worktree string `json:"worktree"`
	Host     string `json:"host,omitempty"`
	Started  string `json:"started"`
	Ended    string `json:"ended,omitempty"`
	LastSeen string `json:"last_seen"`
	Note     string `json:"note,omitempty"`
	// TokensIn and TokensOut add up the token usage the tool reported; zero when it reports none.
	TokensIn  int64 `json:"tokens_in,omitempty"`
	TokensOut int64 `json:"tokens_out,omitempty"`
	Usage     int   `json:"usage_reports,omitempty"`
}

// Plan is a plan's engine state.
type Plan struct {
	ID           string `json:"id"`
	Status       string `json:"status"`   // draft, proposed, approved, active, paused, completed, cancelled, superseded
	Revision     int    `json:"revision"` // the latest revision recorded
	Hash         string `json:"hash,omitempty"`
	Baseline     int    `json:"baseline,omitempty"` // the approved revision
	Proposed     int    `json:"proposed,omitempty"` // the revision awaiting a decision
	ProposedHash string `json:"proposed_hash,omitempty"`
	Change       string `json:"change,omitempty"` // the open change request
	// Stages lists the planning stages completed, in order.
	Stages []string `json:"stages,omitempty"`
	// Elaborated maps a phase to the revision that elaborated its tasks.
	Elaborated map[string]int `json:"elaborated,omitempty"`
	// Mandate is the approval whose sealed record holds the Lazy mode mandate of the baseline, until a new baseline or a
	// revocation ends it; Revoked is the last one revoked.
	Mandate string `json:"mandate,omitempty"`
	Revoked string `json:"mandate_revoked,omitempty"`
}

// Change is a plan change request.
type Change struct {
	ID        string   `json:"id"`
	Plan      string   `json:"plan"`
	Base      int      `json:"base_revision"`
	Revision  int      `json:"proposed_revision,omitempty"`
	Reason    string   `json:"reason"`
	Status    string   `json:"status"` // open, proposed, approved, rejected, cancelled
	Files     []string `json:"files_at_open"`
	By        string   `json:"by"`
	OpenedAt  string   `json:"opened_at"`
	DecidedAt string   `json:"decided_at,omitempty"`
	Approval  string   `json:"approval,omitempty"`
}

// Open reports whether a change request is still waiting for its decision.
func (c *Change) Open() bool { return c.Status == "open" || c.Status == "proposed" }

// Feature is a feature's engine state.
type Feature struct {
	ID          string   `json:"id"`
	Status      string   `json:"status"` // planned, active, verified, integrated
	Branch      string   `json:"branch"`
	Base        string   `json:"base"`
	BaseCommit  string   `json:"base_commit,omitempty"`
	Target      string   `json:"target"`
	Worktree    string   `json:"worktree,omitempty"`
	StartedAt   string   `json:"started_at,omitempty"`
	MergedAt    string   `json:"merged_at,omitempty"`
	MergeCommit string   `json:"merge_commit,omitempty"`
	Runs        []string `json:"runs,omitempty"`
	VerifiedAt  string   `json:"verified_head,omitempty"` // the head of the latest feature verify
	VerifyRun   string   `json:"verify_run,omitempty"`
	VerifyOK    bool     `json:"verify_passed,omitempty"`
	// Pull-request mode: the feature's pull request, the head it was opened at and its state.
	PR      int    `json:"pr,omitempty"`
	PRURL   string `json:"pr_url,omitempty"`
	PRHead  string `json:"pr_head,omitempty"`
	PRState string `json:"pr_state,omitempty"` // open, closed, merged
	// Mutation is the latest planted fault check of the feature (Lazy mode).
	Mutation *Mutation `json:"mutation,omitempty"`
	// SealedRun is the latest run of the feature's hidden sealed tests (Lazy mode).
	SealedRun *SealedRun `json:"sealed_run,omitempty"`
}

// SealedRun is one run of a feature's hidden sealed tests on a checkout of its head.
type SealedRun struct {
	Head   string `json:"head"`
	Passed bool   `json:"passed"`
	Failed string `json:"failed,omitempty"`
}

// Mutation is the result of planting faults in the lines a feature added and running its feature profile on each.
type Mutation struct {
	Head    string   `json:"head"`
	Planted int      `json:"planted"`
	Caught  int      `json:"caught"`
	Missed  []string `json:"missed,omitempty"` // path:line from → to, for the faults the tests did not catch
	At      string   `json:"at"`
}

// Task is a task's engine state with its four facets.
type Task struct {
	ID        string            `json:"id"`
	Feature   string            `json:"feature"`
	Work      string            `json:"work"`     // todo, active, blocked, done
	Evidence  string            `json:"evidence"` // none, failing, passing
	Docs      string            `json:"docs"`     // pending, done, waived
	Review    string            `json:"review"`   // none, requested, passed, changes
	Cursor    string            `json:"cursor"`   // last completed step
	Steps     []string          `json:"steps_done,omitempty"`
	Skipped   map[string]string `json:"skipped,omitempty"` // step → reason
	Attempts  int               `json:"attempts"`
	Lease     *Lease            `json:"lease,omitempty"`
	Blocked   string            `json:"blocked,omitempty"`
	LastRun   string            `json:"last_run,omitempty"`
	Commits   []string          `json:"commits,omitempty"`
	StartedAt string            `json:"started_at,omitempty"`
	DoneAt    string            `json:"done_at,omitempty"`

	BlockKind   string              `json:"block_kind,omitempty"`       // question, request, dependency, environment, escalation
	BlockUntil  string              `json:"block_until,omitempty"`      // the unblock condition
	BlockedFrom string              `json:"blocked_from,omitempty"`     // the work status before the block
	Escalation  string              `json:"escalation,omitempty"`       // the open escalation that blocks the task
	Runs        []string            `json:"runs,omitempty"`             // the evidence runs of task done
	Tests       map[string][]string `json:"tests,omitempty"`            // criterion → passing tests, at task done
	Failure     string              `json:"failure,omitempty"`          // the signature of the last counted refusal
	Repeats     int                 `json:"repeats,omitempty"`          // how many counted refusals in a row had that signature
	Exceeded    []string            `json:"exceeded,omitempty"`         // budgets reported as exceeded
	Accepted    []string            `json:"budgets_accepted,omitempty"` // exceeded budgets a human accepted; they warn and no longer block
	Refusals    int                 `json:"refusals,omitempty"`         // every refused task done, counted or not
	Approved    bool                `json:"approved,omitempty"`         // the approval facet: a human decision covers the task
	Approval    string              `json:"approval,omitempty"`         // the approval that set it
}

// Note is an evidence note: manual evidence for a criterion, the source of a fact, a tracked exception or a remark.
type Note struct {
	Kind   string `json:"kind"` // criterion, fact, exception, note
	Ref    string `json:"ref"`  // the criterion, the fact, the path of the exception
	Text   string `json:"text"`
	Source string `json:"source,omitempty"`
	Task   string `json:"task,omitempty"`
	By     string `json:"by"`
	At     string `json:"at"`
	Seq    int64  `json:"seq"`
}

// Lease is a task lease.
type Lease struct {
	Session  string `json:"session"`
	Worktree string `json:"worktree"`
	Acquired string `json:"acquired"`
	Expires  string `json:"expires"`
}

// Review is one review round of a feature, or a review of a plan's proposed revision.
type Review struct {
	ID           string                        `json:"id"`
	Kind         string                        `json:"kind"` // feature, plan
	Feature      string                        `json:"feature,omitempty"`
	Plan         string                        `json:"plan,omitempty"`
	Change       string                        `json:"change_request,omitempty"` // plan review of a change request's revision
	Revision     int                           `json:"revision,omitempty"`       // plan review: the proposed revision
	RevisionHash string                        `json:"revision_hash,omitempty"`  // plan review: its manifest hash
	Round        int                           `json:"round"`
	Previous     string                        `json:"previous,omitempty"` // the review of the previous round
	Branch       string                        `json:"branch,omitempty"`
	Base         string                        `json:"merge_base,omitempty"`
	Head         string                        `json:"head,omitempty"`
	Files        []string                      `json:"files,omitempty"` // changed files from the merge base to the head
	Delta        []string                      `json:"delta,omitempty"` // changed files since the previous round's head
	Tasks        []string                      `json:"tasks,omitempty"`
	Requirements []string                      `json:"requirements,omitempty"`
	Criteria     []string                      `json:"criteria,omitempty"`
	PlanRevision int                           `json:"plan_revision,omitempty"` // feature review: the plan baseline
	Lenses       []string                      `json:"lenses"`                  // the required lenses
	Why          map[string]string             `json:"why,omitempty"`           // lens → why it is required
	Carried      []string                      `json:"carried,omitempty"`       // findings still open from earlier rounds
	Status       string                        `json:"status"`                  // requested, started, submitted, stale
	Verdict      string                        `json:"verdict,omitempty"`
	Parts        []*ReviewPart                 `json:"parts,omitempty"`
	Answers      map[string]map[string]*Answer `json:"answers,omitempty"` // lens → item number → answer
	Findings     []string                      `json:"findings,omitempty"`
	Runs         []string                      `json:"runs,omitempty"`
	Summary      string                        `json:"summary,omitempty"`
	RequestedBy  string                        `json:"requested_by,omitempty"`
	RequestedAt  string                        `json:"requested_at,omitempty"`
	SubmittedAt  string                        `json:"submitted_at,omitempty"`
	StaleAt      string                        `json:"stale_at,omitempty"`
	Escalation   string                        `json:"escalation,omitempty"`
	Reviewer     string                        `json:"reviewer,omitempty"` // the session of the first part
	// Plan reviews: the contradiction candidate pairs ("A|B") and the reviewer's judgement of each.
	Pairs      []string              `json:"pairs,omitempty"`
	Judgements map[string]*Judgement `json:"judgements,omitempty"`
}

// Judgement is the plan reviewer's decision on one contradiction candidate pair.
type Judgement struct {
	Judgement string `json:"judgement"` // consistent, conflicting
	Note      string `json:"note"`
	By        string `json:"by"`
	At        string `json:"at"`
}

// ReviewPart is one reviewer run of a review: one session covering all the required lenses or some of them.
type ReviewPart struct {
	Session   string   `json:"session"`
	Tool      string   `json:"tool,omitempty"`
	Model     string   `json:"model,omitempty"`
	Lenses    []string `json:"lenses"`
	Token     string   `json:"token_hash,omitempty"` // SHA-256 of the role token; empty once used
	Head      string   `json:"head,omitempty"`
	Started   string   `json:"started"`
	Verdict   string   `json:"verdict,omitempty"`
	Summary   string   `json:"summary,omitempty"`
	Submitted string   `json:"submitted,omitempty"`
}

// Answer is the answer to one checklist item.
type Answer struct {
	Result string `json:"result"` // pass, fail, na; answered for an adversarial question
	Note   string `json:"note"`
	By     string `json:"by"`
	At     string `json:"at"`
}

// Finding is a review finding. It keeps its identifier across rounds.
type Finding struct {
	ID        string         `json:"id"`
	Review    string         `json:"review"` // the review that raised it
	Round     int            `json:"round"`
	Feature   string         `json:"feature,omitempty"`
	Plan      string         `json:"plan,omitempty"`
	Severity  string         `json:"severity"`
	Lens      string         `json:"lens"`
	File      string         `json:"file,omitempty"`
	Line      int            `json:"line,omitempty"`
	Item      string         `json:"item,omitempty"` // a plan item, for a plan review
	Criterion string         `json:"criterion,omitempty"`
	Text      string         `json:"text"`
	Fix       string         `json:"fix,omitempty"`
	Evidence  string         `json:"evidence,omitempty"`
	Status    string         `json:"status"` // open, resolved, confirmed, reopened, withdrawn
	Commit    string         `json:"commit,omitempty"`
	By        string         `json:"by"`
	At        string         `json:"at"`
	History   []FindingEvent `json:"history,omitempty"`
}

// FindingEvent is one change of a finding.
type FindingEvent struct {
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
	Commit string `json:"commit,omitempty"`
	Review string `json:"review,omitempty"`
	By     string `json:"by"`
	At     string `json:"at"`
}

// Approval is an approval's engine state. The sealed record in records/approvals/ carries the decision.
type Approval struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Status   string   `json:"status"` // pending, approved, denied, expired, invalidated, consumed, cancelled
	Subject  string   `json:"subject"`
	Feature  string   `json:"feature,omitempty"`
	Plan     string   `json:"plan,omitempty"`
	Revision int      `json:"revision,omitempty"`
	Head     string   `json:"head,omitempty"`
	Tasks    []string `json:"tasks,omitempty"`
	Created  string   `json:"created,omitempty"`
	Expires  string   `json:"expires,omitempty"`
	Decided  string   `json:"decided,omitempty"`
	Channel  string   `json:"channel,omitempty"`
	Reason   string   `json:"reason,omitempty"` // why it ended: invalidated, expired or cancelled
	// Request is the kind of an action request (delete-file, delete-branch, delete-tag, command, policy, scope …);
	// Target is what it acts on, and Ran when `request run` carried it out.
	Request string `json:"request,omitempty"`
	Target  string `json:"target,omitempty"`
	Ran     string `json:"ran,omitempty"`
}

// Escalation is a human escalation.
type Escalation struct {
	ID       string `json:"id"`
	Cause    string `json:"cause"`
	Subject  string `json:"subject"`
	Status   string `json:"status"` // open, resolved
	Decision string `json:"decision,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Opened   string `json:"opened,omitempty"`
	Kind     string `json:"kind,omitempty"`    // attempts, review_rounds, review_blocked, …
	Feature  string `json:"feature,omitempty"` // the feature the escalation concerns
	Extra    int    `json:"extra,omitempty"`   // the extension granted by an extend decision
	// Waiting is true after a replan or cancel decision until a new plan baseline settles it.
	Waiting bool `json:"waiting,omitempty"`
	// Key names the integrity violation an escalation of kind integrity stands for (C13:<branch>, C9:<task>:<commit>).
	Key string `json:"key,omitempty"`
}

// Phase is a phase's engine state.
type Phase struct {
	ID       string `json:"id"`
	Status   string `json:"status"` // open, closed
	ClosedAt string `json:"closed_at,omitempty"`
	Tag      string `json:"tag,omitempty"`      // the annotated tag in the project repository
	Head     string `json:"head,omitempty"`     // the commit the tag points at: the head that passed the phase profile
	Run      string `json:"run,omitempty"`      // the passing run of the phase profile
	Approval string `json:"approval,omitempty"` // the phase-gate approval, when the policy asks for one
	// Integration-branch mode: the phase's integration branch and the --no-ff merge commit that brought it
	// into the protected branch at the gate.
	Integration string `json:"integration,omitempty"`
	MergeCommit string `json:"merge_commit,omitempty"`
}

// New returns an empty snapshot.
func New() *Snapshot {
	return &Snapshot{V: Version, LastHash: eventlog.Genesis, Protected: map[string]string{}, InitSteps: []string{},
		Sessions: map[string]*Session{}, Plans: map[string]*Plan{}, Features: map[string]*Feature{}, Tasks: map[string]*Task{},
		Reviews: map[string]*Review{}, Findings: map[string]*Finding{}, Approvals: map[string]*Approval{},
		Escalations: map[string]*Escalation{}, Phases: map[string]*Phase{}, Changes: map[string]*Change{}, LastKnownGood: map[string]string{}, LKGRun: map[string]string{}, Verified: map[string]string{}, Notes: []Note{}, Adapters: map[string]string{}, Remotes: map[string]string{}, LazyAreas: map[string]*LazyArea{}, Interview: map[string]*Interview{},
		Items: map[string]string{}}
}

// Normalise fills nil maps after decoding an older or partial snapshot.
func (s *Snapshot) Normalise() {
	n := New()
	if s.Protected == nil {
		s.Protected = n.Protected
	}
	if s.InitSteps == nil {
		s.InitSteps = n.InitSteps
	}
	if s.Sessions == nil {
		s.Sessions = n.Sessions
	}
	if s.Plans == nil {
		s.Plans = n.Plans
	}
	if s.Features == nil {
		s.Features = n.Features
	}
	if s.Tasks == nil {
		s.Tasks = n.Tasks
	}
	if s.Reviews == nil {
		s.Reviews = n.Reviews
	}
	if s.Findings == nil {
		s.Findings = n.Findings
	}
	if s.Approvals == nil {
		s.Approvals = n.Approvals
	}
	if s.Escalations == nil {
		s.Escalations = n.Escalations
	}
	if s.Phases == nil {
		s.Phases = n.Phases
	}
	if s.Changes == nil {
		s.Changes = n.Changes
	}
	if s.LastKnownGood == nil {
		s.LastKnownGood = n.LastKnownGood
	}
	if s.Verified == nil {
		s.Verified = n.Verified
	}
	if s.Notes == nil {
		s.Notes = n.Notes
	}
	if s.LKGRun == nil {
		s.LKGRun = n.LKGRun
	}
	if s.Items == nil {
		s.Items = n.Items
	}
	if s.Adapters == nil {
		s.Adapters = n.Adapters
	}
	if s.Remotes == nil {
		s.Remotes = n.Remotes
	}
	if s.LazyAreas == nil {
		s.LazyAreas = n.LazyAreas
	}
	if s.Interview == nil {
		s.Interview = n.Interview
	}
}

// Reducer changes the snapshot for one event type.
type Reducer func(s *Snapshot, e eventlog.Event)

var reducers = map[string]Reducer{}

// On registers the reducer of an event type. Packages that own an event type register it from init.
func On(eventType string, r Reducer) {
	if _, dup := reducers[eventType]; dup {
		panic("duplicate reducer for " + eventType) // invariant: one reducer per event type, checked at start-up
	}
	reducers[eventType] = r
}

// Apply folds one event into the snapshot. Unknown types only advance the position, so an older engine can read a
// log written by a newer one in a compatible version.
func (s *Snapshot) Apply(e eventlog.Event) error {
	if e.Seq != s.LastSeq+1 {
		return fmt.Errorf("event %d does not follow %d", e.Seq, s.LastSeq)
	}
	if r, ok := reducers[e.Type]; ok {
		r(s, e)
	}
	if x, ok := s.Sessions[e.Actor.Session]; ok && e.Actor.Session != "" {
		x.LastSeen = e.TS
	}
	s.LastSeq, s.LastHash = e.Seq, e.Hash
	return nil
}

// Rebuild replays the whole log.
func Rebuild(l eventlog.Log) (*Snapshot, error) {
	s := New()
	err := l.Each(func(e eventlog.Event) error { return s.Apply(e) })
	return s, err
}

// CatchUp applies the events after the snapshot's position. It reports false when the snapshot does not belong to
// the log (a different hash at its position); the caller then rebuilds.
func (s *Snapshot) CatchUp(l eventlog.Log) (bool, error) {
	if s.LastSeq > 0 {
		tip, err := l.Tip()
		if err != nil {
			return false, err
		}
		if tip.Seq == s.LastSeq {
			return tip.Hash == s.LastHash, nil // current, or not this log's snapshot
		}
	}
	match := s.LastSeq == 0
	// Only the daily file that holds the snapshot's position and the newer ones are read, so a current snapshot
	// costs one file, not the whole log.
	err := l.EachFrom(s.LastSeq, func(e eventlog.Event) error {
		if e.Seq < s.LastSeq {
			return nil
		}
		if e.Seq == s.LastSeq {
			match = e.Hash == s.LastHash
			return nil
		}
		if !match {
			return errMismatch
		}
		return s.Apply(e)
	})
	if errors.Is(err, errMismatch) || (!match && s.LastSeq > 0) {
		return false, nil
	}
	return err == nil, err
}

type mismatch struct{}

func (mismatch) Error() string { return "snapshot does not match the log" }

var errMismatch error = mismatch{}

// EventTypes lists the event types with a reducer, sorted.
func EventTypes() []string {
	out := make([]string, 0, len(reducers))
	for t := range reducers {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}

// LiveSessions returns sessions that have not ended, sorted by id.
func (s *Snapshot) LiveSessions() []*Session {
	var out []*Session
	for _, x := range s.Sessions {
		if x.Ended == "" {
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// LazyRescue is a person's hint for one step of a Lazy mode run that the agent could not get past.
type LazyRescue struct {
	Step string `json:"step"` // the step's key: who, what and command
	Hint string `json:"hint"`
	At   string `json:"at"`
}
