package eventlog

import "sort"

// TypeDoc documents an event type: what it means and the shape of its subject and data.
type TypeDoc struct {
	Group   string
	Summary string
	Subject string
	Data    string
}

var docs = map[string]TypeDoc{}

// Document registers the documentation of event types; docs/reference/events.md is generated from it.
func Document(group string, entries map[string]TypeDoc) {
	for k, v := range entries {
		v.Group = group
		docs[k] = v
	}
}

// Documented returns the documented event types, sorted.
func Documented() []string {
	out := make([]string, 0, len(docs))
	for k := range docs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Doc returns the documentation of an event type.
func Doc(t string) (TypeDoc, bool) {
	d, ok := docs[t]
	return d, ok
}

func init() {
	Document("Vault", map[string]TypeDoc{
		"vault.initialised":   {Summary: "the vault was created", Data: "mode (new or existing), default_branch, engine"},
		"init.step.completed": {Summary: "one step of init finished", Data: "step"},
		"config.changed":      {Summary: "the configuration changed", Data: "keys, request"},
		"migration.applied":   {Summary: "a vault migration ran", Data: "from, to"},
		"lock.takeover":       {Summary: "a lock left by a process that no longer runs was taken over", Data: "pid, host, command, since"},
		"log.repaired":        {Summary: "an interrupted last worklog line was removed", Data: "removed_bytes"},
		"protection.started":  {Summary: "a branch became protected", Subject: "branch", Data: "base (the commit protection starts from)"},
		"hooks.installed":     {Summary: "the git hooks were installed", Data: "hooks, path, chained, replaced"},
		"hooks.repaired":      {Summary: "missing or changed git hooks were restored", Data: "hooks, path, chained, replaced"},
		"remote.trusted":      {Summary: "the address of a remote was recorded as the one protected branches follow: at the first use, or by a human", Subject: "remote", Data: "url and was (without credentials), settings (names), by (first use or human)"},
		"hook.blocked":        {Summary: "a git hook refused an operation", Data: "hook, code, what"},
		"adapter.installed":   {Summary: "an agent-tool adapter was installed", Subject: "tool", Data: "version, files"},
		"adapter.updated":     {Summary: "an adapter was updated", Subject: "tool", Data: "version, files"},
		"adapter.removed":     {Summary: "an adapter was removed", Subject: "tool", Data: "files"},
		"mcp.pinned":          {Summary: "a human pinned MCP servers as checked", Data: "servers"},
		"checks.accepted":     {Summary: "a human accepted the repository checks' current findings as the baseline", Data: "entries, findings, reason"},
		"undo.done":           {Summary: "a recorded change was reversed", Data: "undoes, kind, target, from, to, human, what"},
		"config.imported":     {Summary: "a human imported another tool's rules into config.yaml", Data: "source, changes, skipped"},
		"engine.uninstalled":  {Summary: "AgentReady was removed from the project; the vault stays", Data: "hooks_removed, hooks_restored, adapters, purge"},
	})
	Document("Session", map[string]TypeDoc{
		"session.started":     {Summary: "an agent session started", Subject: "session", Data: "tool, model, role, worktree, host"},
		"session.ended":       {Summary: "a session ended", Subject: "session", Data: "note, handoff"},
		"session.usage":       {Summary: "the tool reported token usage for the session; the counts add up on the session", Subject: "session", Data: "input_tokens, output_tokens, source"},
		"session.takeover":    {Summary: "a session whose lease expired was closed by a new one", Subject: "session", Data: "note"},
		"checkpoint.created":  {Summary: "a resume point was recorded with a work-in-progress snapshot", Subject: "checkpoint, task", Data: "trigger, branch, head, wip_ref, dirty, cursor, last_run, note"},
		"checkpoint.restored": {Summary: "a checkpoint's files were put back in a worktree, after a checkpoint of the files they replaced", Subject: "checkpoint, task", Data: "backup, files, head, tree, worktree"},
		"lease.acquired":      {Summary: "a session took the lease of a task", Subject: "task, feature", Data: "session, worktree, expires"},
		"lease.renewed":       {Summary: "the holder's activity extended a lease", Subject: "task", Data: "session, expires"},
		"lease.released":      {Summary: "a lease was given up (session end)", Subject: "task", Data: "session, reason"},
		"lease.expired":       {Summary: "a lease ran out without renewal", Subject: "task", Data: "session, expired_at"},
		"lease.takeover":      {Summary: "a session took a lease that had expired", Subject: "task, feature", Data: "session, from, worktree, expires"},
	})
	Document("Items and plan", map[string]TypeDoc{
		"memory.noted":         {Summary: "a quick note went to the memory inbox", Subject: "note", Data: "tags"},
		"memory.triaged":       {Summary: "an inbox note was promoted to an entry or discarded", Subject: "note", Data: "result (promoted | discarded), entry"},
		"memory.superseded":    {Summary: "a memory entry was replaced and moved to the history with a link to its successor", Subject: "memory", Data: "by, file"},
		"memory.added":         {Summary: "a memory entry was written with its provenance and confidence", Subject: "memory", Data: "file, conf, src (the source kind)"},
		"item.created":         {Summary: "an item was scaffolded by `new` or added to a register; its identifier is permanent", Subject: "item", Data: "kind, file"},
		"register.updated":     {Summary: "a register entry changed: a question answered, an assumption validated, a risk updated", Subject: "item", Data: "register, action, status"},
		"plan.proposed":        {Summary: "a plan revision was proposed with its manifest of item hashes", Subject: "plan", Data: "revision, hash, reason, file, changed (count of differing files)"},
		"plan.stage.completed": {Summary: "a planning stage ended (orient, understand, clarify, research, specify, decompose, propose, review, approval), so planning resumes at the next one", Subject: "plan", Data: "stage, number, note"},
		"plan.workflow":        {Summary: "the planning agent chose or switched a plan's workflow (its shape), with the reason the approval card shows", Subject: "plan", Data: "workflow, from, reason"},
		"plan.elaborated":      {Summary: "the tasks of a feature-level phase were written and accepted automatically as a new baseline revision (adds tasks only)", Subject: "plan, phase", Data: "revision, tasks"},
		"pcr.opened":           {Summary: "a plan change request was opened on the approved baseline", Subject: "pcr, plan", Data: "base_revision, reason, by, files (already differing when it was opened)"},
		"pcr.proposed":         {Summary: "a change request proposed its revision with the diff, checks and impact", Subject: "pcr, plan", Data: "revision, hash, files, impact"},
		"pcr.decided":          {Summary: "a change request ended: approved, rejected (base content restored) or cancelled", Subject: "pcr, plan", Data: "outcome, revision, approval, restored, retired (identifiers created under the request whose files the restore removed)"},
		"plan.status":          {Summary: "a plan moved in its lifecycle (approved, active, paused, completed, draft after a denial)", Subject: "plan", Data: "status, revision, hash, from, approval, mandate (the approval holding a Lazy mode mandate)"},
		"lazy.decided":         {Summary: "Lazy mode approved a feature's merge into its phase's integration branch under the plan's mandate", Subject: "feature, approval (the plan approval holding the mandate)", Data: "tier, decision (auto or checkpoint), reasons, why, head, target"},
		"lazy.switched":        {Summary: "Lazy mode was switched on by a person, or off", Subject: "", Data: "on, channel, from (the settings it replaced, when switched on), restored (off: whether a person put them back)"},
		"lazy.mutation":        {Summary: "faults were planted in the lines a feature added, one at a time, and its feature profile ran on each", Subject: "feature", Data: "head, planted, caught, missed (path:line from → to)"},
		"tests.sealed":         {Summary: "a reviewer session sealed acceptance tests of a feature: visible ones must stay unchanged at its head, hidden ones stay in the vault", Subject: "feature", Data: "files, hidden, paths"},
		"tests.sealed.ran":     {Summary: "a feature's hidden sealed tests ran on a checkout of its head", Subject: "feature", Data: "head, hidden, passed, failed"},
		"interview.settled":    {Summary: "an area of the Lazy mode interview was settled: the person answered, saw an assumption, or it does not apply", Subject: "plan, feature (for a feature's area)", Data: "area, by (answer, assumption, n/a), note"},
		"interview.round":      {Summary: "a full round of the interview's question hunt ended, with the number of new questions it found", Subject: "plan", Data: "found"},
		"production.answers":   {Summary: "what the product handles, from the interview: it picks the items of the Lazy mode production bar", Subject: "", Data: "accounts, personal_data, payments, public, multi_tenant, uploads"},
		"production.evidence":  {Summary: "evidence was recorded for an item of the production bar", Subject: "", Data: "item, note, by"},
		"interview.asked":      {Summary: "a question for the person was asked outside the interview's areas: by the question hunt, or by an agent during the build instead of guessing", Subject: "plan, feature (optional)", Data: "topic (the interview area), text, asked_by (session or person)"},
		"interview.answered":   {Summary: "the person answered a question at their terminal", Subject: "plan", Data: "n, answer, channel"},
		"lazy.rescued":         {Summary: "a person gave a hint at their terminal for a Lazy mode step the agent could not get past", Subject: "", Data: "step (who, what and command), hint, channel"},
		"production.matrix":    {Summary: "the access matrix of the production bar was set out: its roles (with logged-out), resources and actions; it starts with no cell decided", Subject: "", Data: "roles, resources, actions, by"},
		"production.cell":      {Summary: "one cell of the access matrix got its expected outcome and the test that tries it", Subject: "", Data: "cell (role:resource:action), expect (allow or deny), test, by"},
		"production.waived":    {Summary: "a person decided at their terminal that an item of the production bar does not apply", Subject: "", Data: "item, reason, channel"},
		"mandate.checkpoint":   {Summary: "a person looked at the merges Lazy mode approved since the last checkpoint, at their terminal", Subject: "", Data: "features, turned_down, note, areas (each area's earned trust: level, streak), channel"},
		"mandate.granted":      {Summary: "a person granted the Lazy mode mandate for a plan revision that was approved before Lazy mode was on", Subject: "plan, approval (the sealed record that holds it)", Data: "revision"},
		"mandate.revoked":      {Summary: "the Lazy mode mandate of a plan was revoked; the plan's features ask a person again", Subject: "plan, approval", Data: "reason"},
		"phase.closed":         {Summary: "a phase passed its gate: every feature merged, the phase profile green at the head, every exit criterion with evidence", Subject: "phase, plan", Data: "tag, head, run, profile, approval, features, integration, merge_commit"},
		"integration.created":  {Summary: "a phase integration branch was created from the tip of the protected branch, for features of the phase to branch from and merge into (integration-branch mode)", Subject: "phase, plan", Data: "branch, from, commit"},
		"release.tagged":       {Summary: "an annotated release tag was created at the tip of a protected branch", Subject: "", Data: "tag, branch, commit"},
	})
	Document("Feature and task", map[string]TypeDoc{
		"feature.started":     {Summary: "a feature branch was created from the tip of its base", Subject: "feature", Data: "branch, base, base_commit, worktree"},
		"worktree.added":      {Summary: "a started feature got its own worktree for its existing branch", Subject: "feature", Data: "path, branch"},
		"worktree.retired":    {Summary: "a clean worktree whose head is merged was removed with git worktree remove (the branch stays)", Subject: "feature (when the worktree belonged to one)", Data: "path, branch, head, how (after-merge, or the request that removed it)"},
		"task.started":        {Summary: "a task passed its Definition of Ready and was leased", Subject: "task, feature", Data: "plan, revision"},
		"task.step.completed": {Summary: "a task step was completed, in order or with a skip reason", Subject: "task, feature", Data: "step, skipped, skip_reason, checkpoint"},
		"task.blocked":        {Summary: "a task was blocked with a reason, a kind and an unblock condition", Subject: "task, feature, escalation", Data: "reason, kind, until"},
		"task.unblocked":      {Summary: "a blocked task was restored to the work status it had", Subject: "task, feature", Data: "reason, reset_attempts"},
		"task.done.refused":   {Summary: "task done found a Definition-of-Done group unmet; groups D5 to D7 count as an attempt", Subject: "task, feature", Data: "group, condition, failures, counted, signature, attempt, run, note"},
		"task.done":           {Summary: "the engine verified the task's Definition of Done and set implementation.done", Subject: "task, feature", Data: "runs, commits, tests, files, docs, note"},
		"task.facet.reverted": {Summary: "a facet of a task was taken back", Subject: "task, feature", Data: "facet, reason"},
		"commit.linked":       {Summary: "a commit was linked to a task, by its trailer or by task attribute", Subject: "task, feature", Data: "commit, subject, files, how"},
		"budget.exceeded":     {Summary: "a task went over one of its budgets; block mode blocks the task and opens an escalation", Subject: "task, feature", Data: "budget, limit, value, mode"},
		"budget.accepted":     {Summary: "a human accepted a task's exceeded budgets when resolving its escalation; they warn and no longer block", Subject: "task, feature, escalation", Data: "budgets"},
		"feature.verified":    {Summary: "feature verify ran the feature profile at head on a clean tree", Subject: "feature, run", Data: "result, head, branch"},
		"escalation.opened":   {Summary: "a limit was reached or a review was blocked, and only a human can decide how to go on", Subject: "escalation, task, feature, plan, review", Data: "cause, kind, detail"},
		"escalation.resolved": {Summary: "a human resolved an escalation through the human channel; the sealed decision record is named", Subject: "escalation, task, feature", Data: "decision, extra, note, channel, record"},
		"request.ran":         {Summary: "an approved request was carried out (files staged or moved, a ref archived and deleted, a command started)", Subject: "approval, task", Data: "request, outcome"},
		"policy.adopted":      {Summary: "the first state-changing command adopted config.yaml as the approved policy", Subject: "—", Data: "hash, by"},
		"policy.tightened":    {Summary: "a stricter config.yaml became the approved policy", Subject: "—", Data: "hash, from, by"},
		"policy.approved":     {Summary: "an approved policy request made a weaker config.yaml the approved policy", Subject: "—", Data: "hash, from, by, weakens"},
		"escalation.settled":  {Summary: "a new approved plan revision settled a replan or cancel decision; the feature may continue", Subject: "escalation, feature", Data: "by"},
	})
	Document("Review", map[string]TypeDoc{
		"review.requested":          {Summary: "a review round was created with its range, scope, required lenses and the findings it carries", Subject: "review, feature, plan", Data: "kind, round, previous, branch, merge_base, head, files, delta, tasks, requirements, criteria, plan_revision, revision, revision_hash, lenses, why, carried, pairs, change_request"},
		"review.pair.judged":        {Summary: "the plan reviewer judged a contradiction candidate pair consistent or conflicting", Subject: "review, plan", Data: "pair, judgement, note"},
		"review.stale":              {Summary: "the subject of a review moved (a new commit or a newer proposed revision); its verdict no longer counts", Subject: "review, feature, plan", Data: "why, now"},
		"review.started":            {Summary: "a reviewer session took some lenses of a review; only the hash of its role token is stored", Subject: "review, feature, plan", Data: "lenses, token_hash, head, tool, model"},
		"review.checklist.answered": {Summary: "a checklist item was answered", Subject: "review, feature, plan", Data: "lens, item, result, note"},
		"review.finding.added":      {Summary: "a reviewer recorded a finding", Subject: "finding, review, feature, plan", Data: "round, severity, lens, file, line, item, criterion, text, fix, evidence"},
		"review.finding.updated":    {Summary: "a finding was resolved by the implementer, or confirmed, reopened or withdrawn by a reviewer", Subject: "finding, review, feature, plan", Data: "status, severity, commit, note"},
		"review.submitted":          {Summary: "a reviewer part submitted its verdict; review_verdict is set when the review is decided", Subject: "review, feature, plan, escalation", Data: "verdict, summary, review_verdict"},
	})
	Document("Approval", map[string]TypeDoc{
		"approval.requested":   {Summary: "an approval was requested and its sealed record written", Subject: "approval, feature, plan", Data: "kind, expires_at, tasks, head, revision"},
		"approval.decided":     {Summary: "a human (or, with profile sandbox, the auto channel) approved or denied", Subject: "approval, feature, plan", Data: "approved, channel, note, kind"},
		"approval.invalidated": {Summary: "an approval stopped holding: a new commit, a new plan revision, a changed plan item or a rotated key", Subject: "approval, feature, plan", Data: "reason, kind"},
		"approval.expired":     {Summary: "an approval passed its expiry", Subject: "approval, feature, plan", Data: "reason, kind"},
		"approval.cancelled":   {Summary: "an approval was withdrawn before a decision", Subject: "approval, feature, plan", Data: "reason, kind"},
		"approval.consumed":    {Summary: "an approval was used up by what it authorised", Subject: "approval, feature, plan", Data: "by"},
		"key.rotated":          {Summary: "a human replaced the approval key; live approvals became invalid", Data: "resealed, invalidated"},
	})
	Document("Evidence", map[string]TypeDoc{
		"cmd.observed":      {Summary: "shell commands an agent ran, as its tool's post-tool hook reported them; folded in at checkpoints", Subject: "task, session", Data: "tool, commands, count, dropped"},
		"cmd.recorded":      {Summary: "a command run through `run` was recorded with its exit code and capped output", Subject: "run, task", Data: "argv, exit_code, duration_ms, timed_out, truncated"},
		"run.started":       {Summary: "a verification run started its gates", Subject: "run, task, feature, review", Data: "profile, gates, head, dirty"},
		"run.completed":     {Summary: "a verification run finished; a passing full run on a clean tree becomes the branch's last known good", Subject: "run, task, feature, review", Data: "profile, result, gates, covered, failing_criteria, dirty, evidence, full, flaky, branch, head, tree, last_known_good, duration_ms"},
		"evidence.added":    {Summary: "a note was recorded: manual evidence for a criterion, a fact's source, a tracked exception or a remark", Subject: "task", Data: "kind, ref, text, source"},
		"evidence.imported": {Summary: "a result file produced elsewhere was stored as a run", Subject: "run, task", Data: "gate, parser, file, result, covered, environment"},
		"flaky.detected":    {Summary: "a gate gave a different result than an earlier run on the same clean tree", Subject: "run, gate", Data: "earlier, earlier_result, result, tests, head"},
	})
	Document("Safety", map[string]TypeDoc{
		"guard.decision": {Summary: "the guard denied an agent's tool call or asked about it (allowed calls are not recorded)", Subject: "session", Data: "tool, kind, decision, rule, category, segment, agent"},
		"stop.set":       {Summary: "the emergency stop was set, by a person or by a Lazy mode tripwire", Data: "reason, by (lazy tripwire when Lazy mode set it)"},
		"stop.cleared":   {Summary: "a human cleared the emergency stop", Data: "channel"},
	})
	Document("Recovery", map[string]TypeDoc{
		"integrity.violation": {Summary: "the consistency check found history that AgentReady did not record (C9 or C13); work stops until a human decides", Subject: "branch, task", Data: "check, key, commit, cause"},
		"commit.unlinked":     {Summary: "a human accepted that a linked commit is no longer on its branch; the link was dropped", Subject: "task, feature", Data: "commit, escalation"},
		"handoff.recorded":    {Summary: "an ending session wrote its handoff record for the next one", Subject: "session, handoff", Data: "task, next_step, path"},
	})
	Document("Merge", map[string]TypeDoc{
		"pr.created":      {Summary: "pr create pushed the feature branch and opened (or updated) its pull request on GitHub", Subject: "feature", Data: "number, url, branch, target, head, updated"},
		"pr.closed":       {Summary: "pr sync found the feature's pull request closed without a merge", Subject: "feature", Data: "number"},
		"pr.merged":       {Summary: "pr sync found the pull request merged by a human at the reviewed head with a merge commit: the approval (channel github-pr) and the merge", Subject: "feature", Data: "number, url, head, commit, target, channel, by, merged_at"},
		"merge.started":   {Summary: "merge took the merge lock and found every prerequisite met", Subject: "feature, approval, review", Data: "branch, head, target, target_head"},
		"merge.completed": {Summary: "a two-parent merge commit landed on the target after the merge profile passed on the merged tree", Subject: "feature, approval, review, run", Data: "branch, head, target, commit, parents, tree, post_run, post_result"},
		"merge.aborted":   {Summary: "a merge stopped and left branch and target as they were", Subject: "feature, run", Data: "branch, target, stage (sync, conflict, gates, commit), reason, files"},
		"feature.updated": {Summary: "feature update merged the target into the feature branch (never a rebase); review and approval become stale", Subject: "feature", Data: "branch, target, target_head, commit, conflict, files"},
		"branch.pushed":   {Summary: "a branch was pushed without force by push or by git.push: auto", Subject: "feature", Data: "branch, remote, head, after (push, task done, merge)"},
	})
}
