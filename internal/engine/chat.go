package engine

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/agenthook"
	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/chatcmd"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/memory/secrets"
	"github.com/afterleads/agentready/internal/platform"
)

// chatLockWait bounds, in seconds, how long a chat command waits for the vault: a person is waiting for the answer, and
// the tools give a prompt hook longer than a tool call.
const chatLockWait = 8

// cardsFile remembers which cards the chat showed the person, so that typing the command again decides. It is not
// versioned, and it proves nothing: it only makes sure that AgentReady's own card came before the decision.
const cardsFile = "tmp/chat-cards.json"

// cardWindow is how long a shown card may be decided by typing the command again.
const cardWindow = 30 * time.Minute

// shownCard is a card the chat showed. Seal ties it to the approval key, so that an entry somebody else wrote counts for
// nothing.
type shownCard struct {
	Seal string `json:"seal"`
	At   string `json:"at"`
}

// chat answers a chat command. The answer goes to the person; a note goes to the agent when the person's decision lets
// it carry on. ev.NotPerson says why the message may not be the person's: then nothing is decided.
func (e *Engine) chat(ev *agenthook.Event, call *chatcmd.Call) (answer, note string) {
	e.lockSeconds = chatLockWait
	last := func() int64 {
		ev, _, _ := e.Log.LastEvent()
		return ev.Seq
	}
	before := last()
	fail := func(err error) (string, string) {
		x := core.As(err)
		start := "Nothing changed: "
		if last() != before { // the command recorded something before it failed, or another one ran beside it
			start = "This did not finish, and part of it may have happened; '/agentready-status' shows how things stand. "
		}
		return start + printableLines(sentence(x.What)+" "+sentence(x.Why)+" "+sentence(x.Do)), ""
	}
	// person says why this call may not decide, or "". A switch or an approval is a message of one line, so that a long
	// text that starts with a command decides nothing; words for the agent may run on.
	person := func(oneLine bool) string {
		switch {
		case ev.NotPerson != "":
			return "Nothing changed: AgentReady takes this only from a person, and " + ev.NotPerson + ". In your own terminal: " + call.InTerminal()
		case e.DryRun:
			return "A dry run: nothing changed."
		case oneLine && call.Lines:
			return "Nothing changed: type the command alone, on one line."
		}
		return ""
	}
	// accepted says why this project takes no approvals from the chat, or "".
	accepted := func() string {
		if ev.Tool == "copilot" {
			// Copilot hands the answer to the agent to pass on, so the person could be shown another card than ours.
			return "Copilot shows AgentReady's answers through the agent, so this is decided in your own terminal: " + call.InTerminal()
		}
		if e.Policy().Accepts(ChatChannel) {
			return ""
		}
		return "This project takes approvals in a terminal only. In your own terminal: " + call.InTerminal() +
			"\nTo approve from the chat too, switch on \"prompt-hook\" under Profile and approvals in 'agentready ui'."
	}
	first, rest, _ := strings.Cut(call.Args, " ")
	switch call.Name {
	case chatcmd.Status:
		return e.chatStatus(), ""
	case chatcmd.Lazy:
		return e.chatLazy(call, person, accepted, fail)
	case chatcmd.Approve, chatcmd.Deny:
		if first == "" {
			return e.chatApprovals(), ""
		}
		id := strings.ToUpper(first)
		deny := call.Name == chatcmd.Deny
		if why := person(!deny); why != "" {
			return why, ""
		}
		if deny && strings.TrimSpace(rest) == "" {
			return "Nothing changed: say what is wrong, for example /agentready-deny " + id + " the list is not sorted", ""
		}
		if !deny && rest != "" {
			return "Nothing changed: /agentready-approve takes only the identifier, such as /agentready-approve " + id, ""
		}
		card, err := e.PendingCard(id)
		if err != nil {
			return fail(err)
		}
		if why := accepted(); why != "" {
			return card + "\n" + why, ""
		}
		if why := e.terminalOnly(id, deny); why != "" {
			return card + "\nNothing changed: " + why + " In your own terminal: " + call.InTerminal(), ""
		}
		if !deny && !e.cardShown(id, card) {
			return card + "\nThis is AgentReady's own card. To approve it, type the same command again: /agentready-approve " + id, ""
		}
		v, err := e.Decide(id, !deny, rest, ChatChannel)
		if err != nil {
			return fail(err)
		}
		did := map[bool]string{true: "denied", false: "approved"}[deny]
		what := id + " " + did + ": " + approval.Printable(approval.Headline(v.Record))
		if d := v.Decision; d != nil {
			rest = d.Note // as it was recorded, without a secret
		}
		note := "AgentReady: the user " + did + " " + id + " (" + approval.Printable(approval.Headline(v.Record)) + ") in this chat"
		if deny {
			note += " with these words: " + approval.Printable(rest)
		}
		if v.Next != "" {
			note += "; next: " + v.Next
		}
		return what, note
	case chatcmd.Answer:
		return e.chatAnswer(call, person, fail)
	case chatcmd.Stop:
		reason := call.Args
		if reason == "" {
			reason = "stopped from the chat"
		}
		if e.DryRun {
			return "A dry run: nothing changed.", ""
		}
		if err := e.StopWork(reason); err != nil {
			return fail(err)
		}
		return "All work is stopped: " + e.State.Stop.Reason + "\nEvery changing command refuses now. To go on, run in your own terminal: agentready stop --clear", ""
	}
	return "", ""
}

// terminalOnly says why an approval is decided only at a terminal, or "". Turning down a plan with a mandate grants
// nothing, so the chat may.
func (e *Engine) terminalOnly(id string, deny bool) string {
	r, err := e.readApproval(id)
	switch {
	case err != nil:
		return ""
	case r.Kind == approval.KindPolicy:
		return "this loosens the project's protection, which a person confirms at a terminal."
	case r.Mandate != nil && !deny:
		return "approving this plan also lets AgentReady approve work for you, and that is granted at a terminal."
	}
	return ""
}

// cardShown reports whether the chat showed exactly this card a short while ago, and remembers it when not.
func (e *Engine) cardShown(id, card string) bool {
	p := e.V.Path(filepath.FromSlash(cardsFile))
	cards := map[string]shownCard{}
	if b, err := platform.ReadFile(p, 1<<20); err == nil {
		_ = json.Unmarshal(b, &cards)
	}
	key, err := e.approvalKey(true)
	if err != nil {
		return false // the decision itself says what is wrong with the key
	}
	seal := func(at string) string {
		m := hmac.New(sha256.New, key)
		m.Write([]byte("chat card\n" + id + "\n" + at + "\n" + card))
		return hex.EncodeToString(m.Sum(nil))
	}
	if c, ok := cards[id]; ok && hmac.Equal([]byte(c.Seal), []byte(seal(c.At))) {
		if at, err := time.Parse(time.RFC3339, c.At); err == nil && !e.Now().Before(at) && e.Now().Sub(at) < cardWindow {
			return true
		}
	}
	for k, c := range cards {
		if at, err := time.Parse(time.RFC3339, c.At); err != nil || e.Now().Sub(at) >= cardWindow {
			delete(cards, k)
		}
	}
	now := e.Now().UTC().Format(time.RFC3339)
	cards[id] = shownCard{Seal: seal(now), At: now}
	if b, err := json.Marshal(cards); err == nil {
		_ = platform.MkdirAll(e.V.Path("tmp"))
		_ = platform.WriteFile(p, b, 0o600)
	}
	return false
}

// StopWork sets the emergency stop. Anyone may: it only takes work away.
func (e *Engine) StopWork(reason string) error {
	reason = capText(secrets.Redact(approval.Printable(reason)), 300) // it goes into a file, the worklog and a commit message
	return e.MutateDuringStop("stop", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "stop.set", Data: map[string]any{"reason": reason}}); err != nil {
			return err
		}
		t.Commit("stop: " + reason)
		return e.V.Write("state/STOP", []byte(reason+"\n"))
	})
}

// waitsOnPerson lists what waits on the person, each with the chat command or the terminal command that settles it.
func (e *Engine) waitsOnPerson() []string {
	var out []string
	if s := e.State.Stop; s != nil {
		out = append(out, "work is stopped ("+approval.Printable(s.Reason)+"). In your terminal: agentready stop --clear")
	}
	if list, err := e.ApprovalList(""); err == nil {
		for _, v := range list {
			if v.Effective == approval.Pending {
				out = append(out, v.ID+", "+approval.Printable(approval.Headline(v.Record))+": /agentready-approve "+v.ID+" shows it")
			}
		}
	}
	qs, form := e.openQuestions()
	for _, q := range qs {
		out = append(out, "question "+strconv.Itoa(q.n)+" of "+q.plan+": "+approval.Printable(q.text)+" Answer with "+form(q)+" <your answer>")
	}
	for _, id := range sortedKeys(e.State.Escalations) {
		if x := e.State.Escalations[id]; x.Status == "open" {
			out = append(out, id+" on "+x.Subject+": "+approval.Printable(x.Cause)+". In your terminal: agentready resolve "+id)
		}
	}
	if n := len(e.State.LazyUnseen); n > 0 {
		out = append(out, core.Count(n, "merge")+" approved for you since your last look: /agentready-lazy report shows them")
	}
	return out
}

func bullets(title string, lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return title + "\n- " + strings.Join(lines, "\n- ") + "\n"
}

// chatStatus is the project's state for a person: what waits on them first.
func (e *Engine) chatStatus() string {
	var b strings.Builder
	head := "AgentReady"
	if e.Cfg.Project.Name != "" {
		head += " · " + approval.Printable(e.Cfg.Project.Name)
	}
	branch, _ := e.Work.Branch()
	b.WriteString(head + " · " + e.lazyLine() + " · branch " + orDash(branch) + "\n")
	if waits := e.waitsOnPerson(); len(waits) > 0 {
		b.WriteString(bullets("Waits on you:", waits))
	} else {
		b.WriteString("Nothing waits on you.\n")
	}
	if s, err := e.LoadItems(); err == nil {
		var plans []string
		for _, id := range sortedKeys(s.Plans) {
			merged, all := 0, 0
			for fid, f := range s.Features {
				if f.Plan != id {
					continue
				}
				all++
				if fs := e.State.Features[fid]; fs != nil && fs.MergedAt != "" {
					merged++
				}
			}
			st := "draft"
			if ps := e.State.Plans[id]; ps != nil && ps.Status != "" {
				st = ps.Status
			}
			plans = append(plans, id+" "+approval.Printable(s.Plans[id].Title)+" ("+st+"): "+strconv.Itoa(merged)+" of "+core.Count(all, "feature")+" merged")
		}
		b.WriteString(bullets("Plans:", plans))
		var active []string
		for _, id := range sortedTaskIDs(e.State.Tasks) {
			if t := e.State.Tasks[id]; t.Work == "active" {
				title := ""
				if it := s.Tasks[id]; it != nil {
					title = " " + approval.Printable(it.Title)
				}
				active = append(active, id+title)
			}
		}
		b.WriteString(bullets("In progress:", active))
	}
	if w := e.LazyWarning(); w != "" {
		b.WriteString("Note: " + w + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// lazyLine says in a few words whether Lazy mode is on.
func (e *Engine) lazyLine() string {
	switch {
	case e.Cfg.Profile != "lazy":
		return "Lazy mode off (profile " + e.Cfg.Profile + ")"
	case len(e.Cfg.LazyGaps()) > 0:
		return "Lazy mode half on"
	}
	return "Lazy mode on"
}

// LazyStatus says how Lazy mode stands, for a person.
func (e *Engine) LazyStatus() string {
	var b strings.Builder
	b.WriteString(e.lazyLine() + ".\n")
	switch w := e.LazyWarning(); {
	case w != "":
		b.WriteString(sentence(w) + "\n")
	case e.Cfg.Profile == "lazy":
		b.WriteString(bullets("The mandate, what AgentReady may approve for you:", e.lazyNextSteps()))
		if n := len(e.State.LazyUnseen); n > 0 {
			b.WriteString(core.Count(n, "merge") + " approved for you since your last look; it stops after " + itoa(e.lazyHolds().MaxUnseenMerges) + ".\n")
		}
	default:
		if e.LazyHeldOff() {
			b.WriteString("Somebody else than you switched it off, so the production bar still counts at the end of the plan until your own /agentready-lazy off, or 'agentready lazy off' in your terminal.\n")
			if kept := e.LazyKept(); len(kept) > 0 {
				b.WriteString("Still stricter until then: " + strings.Join(kept, ", ") + ".\n")
			}
		}
		b.WriteString("Approvals follow your profile. Switch Lazy mode on with /agentready-lazy on in your agent tool, or 'agentready lazy on' in your terminal.\n")
	}
	if waits := e.waitsOnPerson(); len(waits) > 0 {
		b.WriteString(bullets("Waits on you:", waits))
	}
	return strings.TrimRight(b.String(), "\n")
}

// Text says what a switch did, for the person.
func (s *LazySwitched) Text(e *Engine) string {
	var b strings.Builder
	switch {
	case s.On && !s.Changed:
		b.WriteString("Lazy mode is on already.\n")
	case s.On:
		b.WriteString("Lazy mode is on: once you approve a plan at your terminal, AgentReady approves its routine merges for you and stops for the risky ones.\n")
	case !s.Changed:
		b.WriteString("Lazy mode is off already (profile " + s.Profile + ").\n")
	default:
		b.WriteString("Lazy mode is off (profile " + s.Profile + "): you approve every step again, and no mandate counts.\n")
	}
	if !s.On && e.lazyHeld() {
		b.WriteString("No person switched it off, so the production bar still counts at the end of the plan, and a phase card still names the merges you have not looked at. Your own 'off' ends that too.\n")
	}
	for _, l := range ChangeLines(s.Changes) {
		b.WriteString("  " + l + "\n")
	}
	b.WriteString(bullets("Still stricter than before Lazy mode, until you switch it off yourself:", s.Kept))
	b.WriteString(bullets("Now:", s.Next))
	return strings.TrimRight(b.String(), "\n")
}

// ChangeLines shows settings changes for a person: "profile: guarded → lazy".
func ChangeLines(changes []ConfigChange) []string {
	out := make([]string, 0, len(changes))
	for _, c := range changes {
		out = append(out, c.Key+": "+shortValue(c.From)+" → "+shortValue(c.To))
	}
	return out
}

func shortValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "none"
	case string:
		return x
	case []any:
		parts := make([]string, len(x))
		for i, y := range x {
			parts[i] = shortValue(y)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func (e *Engine) chatLazy(call *chatcmd.Call, person func(bool) string, accepted func() string, fail func(error) (string, string)) (string, string) {
	switch strings.ToLower(call.Args) {
	case "", "status":
		return e.LazyStatus(), ""
	case "on":
		if why := person(true); why != "" {
			return why, ""
		}
		res, err := e.LazyOn(ChatChannel, "switched on with /agentready-lazy on in the agent tool")
		if err != nil {
			return fail(err)
		}
		return res.Text(e), ""
	case "off":
		if e.DryRun {
			return "A dry run: nothing changed.", ""
		}
		res, err := e.LazyOff(ChatChannel, person(true) == "", "switched off with /agentready-lazy off in the agent tool")
		if err != nil {
			return fail(err)
		}
		return res.Text(e), ""
	case "report":
		return e.chatReport(), ""
	case "seen":
		if why := person(true); why != "" {
			return why, ""
		}
		if len(e.State.LazyUnseen) == 0 {
			return "Nothing was approved for you since your last look.", ""
		}
		if why := accepted(); why != "" {
			return e.chatReport() + "\n" + why, ""
		}
		report := e.chatReport()
		if !e.cardShown("lazy-report", report) {
			return report + "\nIf you accept these, type the same command again: /agentready-lazy seen", ""
		}
		cp, err := e.MandateCheckpoint(ChatChannel, nil, "looked at in the agent tool's chat")
		if err != nil {
			return fail(err)
		}
		return "Recorded that you looked at " + core.Count(len(cp.Seen), "merge") + "; AgentReady may approve routine merges again.", "AgentReady: the user looked at the merges approved for them; carry on with 'agentready lazy next'"
	}
	return "Nothing changed. /agentready-lazy takes: on, off, report, seen, or nothing to see how it stands.", ""
}

// chatReport lists the merges the mandate approved since the person's last look.
func (e *Engine) chatReport() string {
	r, err := e.LazyReport()
	if err != nil {
		return core.As(err).What
	}
	if len(r.Merges) == 0 {
		return "Nothing was merged for you since your last look."
	}
	var b strings.Builder
	b.WriteString(core.Count(len(r.Merges), "merge") + " approved for you since your last look; AgentReady stops for you after " + itoa(r.Max) + ".\n")
	for _, m := range r.Merges {
		line := "- " + m.Feature + " " + approval.Printable(m.Title) + " (" + m.Tier
		if m.First {
			line += ", look at this one first"
		}
		line += ", " + core.Count(len(m.Files), "file") + ")"
		if len(m.Why) > 0 {
			line += ": " + approval.Printable(strings.Join(m.Why, "; "))
		}
		if len(m.Try) > 0 {
			line += "\n  try it: " + approval.Printable(m.Try[0])
		}
		b.WriteString(line + "\n")
	}
	b.WriteString("To turn one down, in your terminal: agentready mandate checkpoint --turn-down <feature> --note \"what is wrong\"")
	return b.String()
}

// chatApprovals lists what waits for an approval, with the card when there is only one.
func (e *Engine) chatApprovals() string {
	list, err := e.ApprovalList("")
	if err != nil {
		return core.As(err).What
	}
	var waits []*ApprovalView
	for _, v := range list {
		if v.Effective == approval.Pending {
			waits = append(waits, v)
		}
	}
	switch len(waits) {
	case 0:
		return "Nothing waits for your approval."
	case 1:
		return waits[0].Card + "\nTo decide: /agentready-approve " + waits[0].ID + ", or /agentready-deny " + waits[0].ID + " <what you saw>"
	}
	var lines []string
	for _, v := range waits {
		lines = append(lines, v.ID+", "+approval.Printable(approval.Headline(v.Record))+": /agentready-approve "+v.ID+" shows the card")
	}
	return strings.TrimRight(bullets("Waits for your approval:", lines), "\n")
}

type openQuestion struct {
	plan string
	n    int
	text string
}

// openQuestions lists the interview questions that wait for the person, and the command that answers one: with its plan
// when questions of several plans wait.
func (e *Engine) openQuestions() ([]openQuestion, func(openQuestion) string) {
	var qs []openQuestion
	plans := map[string]bool{}
	for _, id := range sortedKeys(e.State.Interview) {
		for _, q := range e.State.Interview[id].Questions {
			if q.Answer == "" {
				qs = append(qs, openQuestion{id, q.N, q.Text})
				plans[id] = true
			}
		}
	}
	return qs, func(q openQuestion) string {
		if len(plans) > 1 {
			return "/agentready-answer " + q.plan + " " + itoa(q.n)
		}
		return "/agentready-answer " + itoa(q.n)
	}
}

// printableLines is text without escape sequences and other control characters, with its line breaks.
func printableLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = approval.Printable(l)
	}
	return strings.Join(lines, "\n")
}

// chatAnswer lists the open interview questions, or answers one.
func (e *Engine) chatAnswer(call *chatcmd.Call, person func(bool) string, fail func(error) (string, string)) (string, string) {
	qs, form := e.openQuestions()
	if len(qs) == 0 {
		return "No question waits for you.", ""
	}
	list := func() string {
		var lines []string
		for _, q := range qs {
			lines = append(lines, itoa(q.n)+". "+approval.Printable(q.text)+"  ("+form(q)+" <your answer>)")
		}
		return strings.TrimRight(bullets("Questions that wait for you:", lines), "\n")
	}
	args := call.Args
	if args == "" {
		return list(), ""
	}
	planID := ""
	if f, rest, _ := strings.Cut(args, " "); core.KindOf(strings.ToUpper(f)) == core.KindPLAN {
		planID, args = strings.ToUpper(f), rest
	}
	num, text, _ := strings.Cut(args, " ")
	n, err := strconv.Atoi(strings.TrimPrefix(num, "#"))
	var pick []openQuestion
	for _, q := range qs {
		if (planID == "" || q.plan == planID) && err == nil && q.n == n {
			pick = append(pick, q)
		}
	}
	if len(pick) != 1 || strings.TrimSpace(text) == "" {
		return "Nothing changed: start with the question's number, then your answer.\n" + list(), ""
	}
	if why := person(false); why != "" {
		return why, ""
	}
	q := pick[0]
	if _, err := e.InterviewAnswer(q.plan, q.n, text, ChatChannel); err != nil {
		return fail(err)
	}
	return "Answered question " + itoa(q.n) + " (" + approval.Printable(q.text) + "): " + approval.Printable(text),
		"AgentReady: the user answered question " + itoa(q.n) + " of " + q.plan + " (" + approval.Printable(q.text) + "): " + approval.Printable(text) + ". Carry on with 'agentready next'"
}

// sentence writes a message part as a sentence: a capital letter in front, unless it starts with a name such as
// config.yaml or an identifier, and a full stop at the end.
func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	if first, _, _ := strings.Cut(s, " "); !strings.ContainsAny(first, "._/'\"") && first != "agentready" {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	if strings.HasSuffix(s, ".") {
		return s
	}
	return s + "."
}
