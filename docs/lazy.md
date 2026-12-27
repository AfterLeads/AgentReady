# Lazy mode

Lazy mode is for people who want an AI agent to build a large project with far fewer approvals, without giving up
the protection the other profiles give. You still plan the work, answer the questions about what you want and approve
the plan. After that, the engine approves the routine steps for you under a **mandate**: a sealed record of what you
allowed when you approved the plan. Anything riskier, or anything the evidence cannot prove, still comes to you.

## Switching it on and off

| Where | On | Off |
|---|---|---|
| In the chat of your agent tool | `/agentready-lazy on` | `/agentready-lazy off` |
| In your own terminal | `agentready lazy on` | `agentready lazy off` |
| On the settings page (`agentready ui`) | **Switch Lazy mode on**, then save | **Switch Lazy mode off**, then save |

The three do the same. On sets the profile and every setting in [What the profile sets](#what-the-profile-sets) in
one change; off puts back what was there before. From profile `sandbox` the way back ends at `guarded`, never below it:
network commands ask again and closing a phase needs you. `agentready undo` takes a switch back too. The chat commands need an agent tool whose adapter is installed (see
[adapters.md](adapters.md#chat-commands)); AgentReady reads them from the message you type and answers them itself, so
they cost no model call. The terminal and the page ask you for a code. `agentready lazy status`, or
`/agentready-lazy` in the chat, says how it stands and what waits on you.

**Naming the profile by hand is not enough.** `agentready init` writes every setting into `config.yaml`, and a setting
written there wins over the profile, so changing only `profile: lazy` leaves Lazy mode half on: nothing is approved for
you. `status`, `lazy status`, `doctor` and the settings page say so and name what is missing; `agentready lazy on`
completes it.

**Switching it on approves nothing yet.** The engine approves only under a mandate, which you grant when you approve a
plan at your terminal. For a plan you approved before you switched Lazy mode on, run
`agentready mandate grant --plan AR-PLAN-0001` in your own terminal.

**Who may switch.** Only you may switch it on: an agent, a subagent's prompt and a run without a person are refused.
Anyone may switch it off, because that only takes autonomy away. When somebody else than you does it, the stricter
settings stay (scope, budgets, plan completeness), and so do the production bar and the list of merges you have not
looked at, until you switch it off yourself.

**When the chat refuses.** The chat switches only when that changes nothing but what the switch needs. When `config.yaml`
already loosens something nobody approved (`profile: lazy` written by hand counts), on and off both refuse
(`AR-E0718`); on refuses too when your `lazy` settings are looser than the defaults. Both send you to the terminal,
which shows every change first. To keep the switch
at the terminal always, set `approval.lazy_at_terminal: true`.

> **Status: built in stages.** The profile and its settings, the sealed mandate and its decision on merges into the
> phase branch, the interview, the production bar, the planted fault check, sealed tests and the driver (`lazy next`,
> `lazy run`) exist. A T2 change gets its second reviewer from another fresh reviewer session, which `lazy next`
> asks for. [Planned stages](#planned-stages) lists what is still to come.

## One step at a time

`agentready lazy next` names the one next step of the run and who takes it: the agent (an implementer session), a
fresh reviewer session, or you. It covers the interview, the plan's proposal, review and approval, the production
answers, each feature's tasks, verify, review and the mandate's checks, merges into the phase branch, your
checkpoints and the phase gate. Run the step, then ask again, or let the driver do it:

```sh
agentready lazy next
agentready lazy run --tool claude-code          # also opencode or codex
agentready lazy run --tool opencode --dry-run   # print the next command only
```

`lazy run` repeats `lazy next` and runs each agent or reviewer step in a fresh session of the tool, started with its
fixed headless command (`claude -p`, `opencode run`, `codex exec -`) and never with the tool's own safety switched
off; the guard checks the command first, and an agent cannot start the driver. The step's instructions go on the
tool's standard input, never on its command line, so a tool installed with npm on Windows (a `.cmd` file) gets them
whole. It stops at the first step that
needs you, when the plan is done, after `--max-steps` (20), or when a step changed nothing twice in a row.

## The interview comes first

Because the engine will later approve work for you, what you want is settled before the plan is proposed. Under
profile lazy, `agentready plan propose` refuses (`AR-E0713`) until the interview is done: every area of the product
(users and roles, data kept, personal data, money, integrations, scale, where it runs, laws and regions, languages,
look and feel, budget, what it must never do) and, for every feature, its happy path, errors, limits, permissions,
empty and first use, and examples. Each area is settled by your answer, by an assumption you were shown, or as not
applying. There is no cap on questions: the interview ends when no area is open and the last full round of the
question hunt, run after the last area was settled, found nothing new.

```sh
agentready interview status
agentready interview settle money --by n/a --note "no payments in version 1"
agentready interview settle errors --feature AR-FEAT-0002 --by answer --note "a wrong password keeps the email"
agentready interview round --found 0
```

The question hunt is a fresh look: a reviewer session that did not run the interview reads the plan and every
settled area again, asks each new question with `interview ask`, tagged with the area it belongs to, and records the
round; the session that ran the interview cannot record it (`AR-E0503`). The same command is how an agent asks during
the build instead of guessing. Every open question stops the run, and a plan with one cannot be proposed, until you
answer it in your own terminal; an area that was still open is settled by your answer.

```sh
agentready interview ask --topic money "Are refunds allowed after 30 days?"
agentready interview answer 1 "No refunds after 30 days"
```

The plan's approval card counts how many areas you answered and lists every assumption and every area settled as not
applying, so you see each one before you grant the mandate. The interview runs for every workflow, a one-line fix
too. Product areas you answered, or whose assumption you saw, in an earlier approved plan carry over to the next plan
of the same project, and its card lists them; an area a small change does not touch is settled as not applying.

## The production bar

A person new to building software rarely asks for backups, sign-in limits or security headers, and an agent rarely
adds them unasked. Lazy mode adds them: the production bar lists what a real product of this kind needs, picked from
the project's types and six plain answers the interview records:

```sh
agentready production answers --accounts yes --personal-data yes --payments no --public yes --multi-tenant no --uploads no
agentready production bar
agentready production evidence PB-AUTH --note "auth suite: lockout after 5 tries, sessions expire"
agentready production waive PB-PERF --reason "an internal tool for three people"   # a person, at their terminal
```

The six answers are yours: `lazy next` asks you for them before the plan is proposed, in your own terminal or to
your agent in its plan command, because an agent session the driver starts has no one to ask. Changing an earlier
yes to no takes items off the bar, so only you do it, at your own terminal; a yes may come from anyone.

Some items apply to every project (no secrets in the code, pinned and checked libraries, tests before every merge,
docs someone new can follow); the others follow from the answers, such as safe sign-in, access only to what each
person may see, privacy, payments that never charge twice, and backups with a restore tried. Each item is met by
evidence, whose note the phase gate shows beside it, or waived by a person. Under profile lazy the plan's last phase
cannot close while an item is open (condition P3), and the plan card and every phase card show the bar.

Who may see and change what is proved cell by cell, not by a note. The access matrix crosses the product's roles
with its resources and actions; someone logged out is always a role, and so is a user of another customer when
several customers share the product. Each cell gets its outcome and the name of the test that tries it. The access
and tenant items (PB-ACCESS, PB-TENANT) are met only when every cell is decided, every test name appears in the code
and another customer's user is denied every cell (`AR-E0714`); the evidence then starts with the matrix's counts.

```sh
agentready production matrix --roles admin,member --resources invoice,profile --actions read,change
agentready production cell member:invoice:change --expect deny --test TestMemberCannotChangeAnInvoice
agentready production matrix
```

## What the profile sets

`agentready lazy on` writes these; `agentready lazy off` puts back what was there before.

| Key | Lazy mode | Why |
|---|---|---|
| `approval.granularity` | `phase` | one approval covers a phase; features merge into the phase's integration branch after review, as with `phase-gated` (docs/phases.md) |
| `approval.channels` | `[tty, mandate]` | the engine may decide inside the mandate; you keep the terminal for everything above it |
| `approval.phase_gate` | `human` | closing a phase still needs you |
| `scope.enforcement` | `block` | a change outside its task's declared files is refused, not just warned about |
| `budgets.mode` | `block` | a task that runs past its time, command or change budget stops |
| `planning.min_completeness` | `95` | a plan needs a more complete specification before it is proposed |

Every key you write in `config.yaml` still wins over the profile. Your other approval channels stay, and so does a
plan completeness above 95. `mandate` is accepted in `approval.channels` only
with `profile: lazy`, as `auto` is only with `sandbox`.

## The mandate

Every change gets a risk tier. **T0** changes only tests and documentation. **T1** is ordinary product code inside
the plan. **T2** is sensitive: security paths, dependencies, migrations, infrastructure and build scripts, a large
change or a feature marked medium risk. **T3** waits for you before it goes anywhere: deleting work that existed
before the plan, changing CI, an agent tool's instructions or settings (the MCP servers it starts included), hooks,
the licence or a protected path, or a feature marked high risk. These paths match whatever the case of the name, as
Windows and macOS read them.

| Key | Default | Meaning |
|---|---|---|
| `lazy.auto_tier` | `T1` | the highest tier the engine approves without listing it |
| `lazy.checkpoint_tier` | `T2` | the highest tier the engine approves and lists at your next checkpoint; above it you decide |
| `lazy.independence` | `auto` | the least separated review accepted: `family` (another model family), `model` (another model of the same family), `session` (the same model in fresh sessions), or `auto` (what is set up, with the one-model safeguards below `family`) |
| `lazy.reviewers_t2` | `2` | independent reviewer sessions a T2 change needs; after the first PASS, `lazy next` asks another fresh reviewer session for a second opinion at the same head |
| `lazy.mutation_min` | `80` | the percent of planted faults the tests must catch; `0` turns the check off |
| `lazy.max_unseen_merges` | `8` | approvals under the mandate that may pile up before the run waits for a checkpoint |
| `lazy.tripwires.denials_in_a_row` | `3` | guard denials in a row that stop the run for you |
| `lazy.tripwires.denials_total` | `15` | guard denials in one run that stop it for you |

`auto_tier` must not be above `checkpoint_tier`, and `denials_in_a_row` must not be above `denials_total`. A `lazy`
section under another profile is kept and does nothing, so a file can switch profiles freely.

## Granting, checking and ending the mandate

Under `profile: lazy` the card of a plan approval (`agentready approval request --plan`) has a **Mandate** section
that says in plain words what approving also lets the engine do. When you approve at your own terminal, the mandate
becomes part of the sealed approval record, so it holds only as you saw it:

- `config.yaml` can narrow it at once (a lower tier, more reviewers, fewer unseen approvals), key by key; it can
  never widen it, even after a policy request. A wider mandate needs a new plan approval.
- An edited approval record breaks the seal, and the mandate stops counting.
- It holds only while the profile is `lazy`, `approval.channels` lists `mandate`, and the plan approval was decided
  at a terminal.
- A plan you approved before you switched Lazy mode on has no mandate. `agentready mandate grant --plan <plan>`, in your
  own terminal, shows the same section and grants it for the plan as you approved it.
- It carries over when the engine elaborates the tasks of a later phase, which adds tasks only. Any other new
  baseline replaces it.

```sh
agentready mandate show            # what was granted, what holds now, or why nothing holds
agentready mandate grant --plan AR-PLAN-0001   # for a plan approved before Lazy mode was on, by a person at their terminal
agentready mandate revoke --reason "I want to see each feature"
```

`status` says for each plan whether its mandate holds. Revoking only takes autonomy away, so anyone may do it, an
agent too; from then on the plan's features ask you, as with `phase-gated`, and `lazy next` goes on, naming the
approval each merge waits for. The worklog records the revocation
(`mandate.revoked`) and `report audit` lists it.

## What the mandate decides

Under `profile: lazy` features merge into their phase's integration branch, as with `phase-gated`. Before that
merge, prerequisite F4 of `agentready feature status` asks the mandate, which decides from evidence the engine
recorded itself, never from a model's opinion of the work:

| Decision | When | What happens |
|---|---|---|
| auto | every check holds and the change is at or below `lazy.auto_tier` | `agentready merge` merges it into the phase branch |
| checkpoint | every check holds and the change is at or below `lazy.checkpoint_tier` | it merges, and it is listed for your next look |
| human | a check is missing, the tier is higher, tests were weakened, or no mandate holds | `agentready approval request --feature` asks you, as without Lazy mode |
| stop | the implementer changed or removed a visible sealed test | the run stops for you: approve the merge yourself if the change is right, or have the agent put the test back |
| not ready | another prerequisite fails | the agent fixes that first |

The checks are: every acceptance criterion has a passing named test or evidence, the reviewers are as separate as
the mandate needs and as many as the tier needs, no existing test was deleted, skipped or weakened, and, when
`lazy.mutation_min` is above 0, the tests caught that share of planted faults. `feature status --json` shows the
tier, its reasons and the decision under `lazy`. A feature the mandate covers asks for no approval of its own
(`AR-E0998`), and the mandate never merges into a protected branch: the phase gate still asks you.

The mandate approves at most `lazy.max_unseen_merges` merges between your looks. `agentready lazy report` is the
checkpoint report: every merge since your last look, the riskier ones and any with an open question on top, with why
each got its tier, what the decision rested on (the planted faults the tests caught, the hidden sealed tests), the
files it changed and how to try it from the feature's human test. `--markdown` prints the same as Markdown to keep.
`agentready lazy inbox` lists everything that waits on you in one place, what blocks the run first, each with the
command that answers it. The overview of `agentready ui` shows both as the Lazy mode cockpit, in English or Arabic.
`agentready mandate checkpoint`, in your own terminal, records that you looked. In the chat of your agent tool,
`/agentready-lazy report` shows the report. `/agentready-lazy seen` shows it once more, and the same command again
records your look. Turning a merge down stays at the terminal:

```sh
agentready lazy report
agentready lazy inbox
agentready mandate checkpoint
agentready mandate checkpoint --turn-down AR-FEAT-0007 --note "the list is not sorted"
```

Each area of the plan (an epic) earns trust at these looks. Every area starts at **standard**, where the mandate's
`auto_tier` applies. After 8 accepted merges in a row (12 when the reviewers may share the builder's model family,
that is any `lazy.independence` but `family`) it becomes **trusted**, and changes up to the checkpoint tier merge
there without a listing. A merge you turn down drops its area a level, to **watched** at the bottom, where only T0
merges without a listing. A turned-down merge stays on the phase branch: tell the agent what to change, and the
phase gate still asks you before anything reaches the protected branch. `mandate show` lists each area's trust.

Nothing red reaches the phase branch: `agentready merge` runs the merge profile on the merged tree before it
commits, and aborts on a failure, so a feature that breaks another one's tests never lands there.

## The planted fault check

Passing tests prove little if they do not check what the code does. `agentready feature mutate <feature>` swaps one
operator at a time (`==` and `!=`, `<` and `>=`, `&&` and `||`, `+` and `-`, `true` and `false`) in up to 12
source lines the feature added, and runs the command gates of the feature profile on a fresh checkout of its head
for each. A planted fault that every gate still passes marks a line no test checks; the command lists those lines.
The repository is not changed.

```sh
agentready feature mutate AR-FEAT-0001
```

The mandate needs the share caught, at the feature's current head, to reach `lazy.mutation_min` (80 by default).
A feature that added no line with such an operator scores 100. Set `lazy.mutation_min: 0` to leave the check out.

## Sealed acceptance tests

An implementer that writes its own tests can write tests that pass. A tester session, the examiner, writes
acceptance tests from the specification and seals them; a reviewer may seal tests it has read; an implementer
session cannot seal. The tester agent may write test files and nothing else, in every tool, and the driver starts
it as `agentready-tester` in OpenCode and Claude Code:

```sh
agentready tests seal --feature AR-FEAT-0001 internal/auth/accept_test.go
agentready tests seal --feature AR-FEAT-0001 --hidden internal/auth/hidden_test.go
agentready tests run-sealed AR-FEAT-0001
```

A visible sealed file must be at its path, unchanged, at the feature's head: changing or removing one stops the
mandate for that feature (`stop`), for a person to look at. A hidden one is kept in the vault, outside the working
tree: sealing takes it out of the working tree when git does not track it, so the implementer never sees it. `tests run-sealed` copies the hidden files into a fresh
checkout of the head and runs the feature profile's command gates there, and the mandate needs a passing run at
the head since the last seal: sealing again, which may add a hidden test, asks for a new run. The seal record is signed with the approval key, so an edited record no longer counts. With one model
family (`lazy.independence` other than `family`), sealed tests are required before the mandate approves anything,
and `lazy next` gives a fresh tester the step: seal the feature's own tests that prove its criteria, then write one
hidden test per criterion. When a hidden test fails at the head, the implementer's step is to fix the product
without seeing the test; if the run stops there, a hidden test may be wrong, and a fresh tester session (or you)
can look at it and seal it again.

## Requests and tripwires

Requests (docs/requests.md) still ask you, with two exceptions the mandate approves because you can always undo
them: deleting files that the feature's own branch created or that git never tracked (a tracked file stays in git's
history, an untracked one goes to the vault's backups), and deleting the branch of a feature already merged (its tip
stays as `archive/<branch>`). A file outside a sensitive, protected, CI or agent path only, and never a secrets file
such as `.env`, which the backups would keep in the vault. Such a request's card
starts with `LAZY MODE` and names the mandate. Commands, waivers, scope, dependencies, policy and every other kind
still wait for you.

When the guard denies the agent `lazy.tripwires.denials_in_a_row` times with no allowed call between them, or
`lazy.tripwires.denials_total` times in one session, Lazy mode sets the emergency stop. Every changing command then
refuses until you clear it with `agentready stop --clear` in your own terminal. An agent that keeps running into the
guard is stuck or is trying something it should not. The guard's own questions stay questions: Lazy mode never turns
an ask of the guard into an allow.

When an agent is stuck on a step, `lazy run` stops after two runs of it that changed nothing. After three such runs,
counted across driver runs, the step becomes yours: `lazy next` names `agentready lazy rescue`, which shows the step,
how its last run ended, the end of what the tool printed and what the evidence says is still missing. Give the agent a
hint in your own terminal, and it gets fresh tries with the hint in its prompt; or do the step yourself.

```sh
agentready lazy rescue
agentready lazy rescue --hint "the test needs TZ=UTC"
```

## One AI subscription is enough

You do not need two AI providers. With `lazy.independence: session` or `auto`, reviewers run as fresh sessions of
the same model that never see the builder's conversation, notes or reasoning. Because the same model can share the
builder's blind spots, the engine then asks for more: a second reviewer for T1, one more for T2, a higher planted
fault score, the sealed acceptance tests, every T2 change listed for you, and a longer run of good results before it
earns more trust.

## Policy

Under `profile: lazy` the mandate is part of the guarded policy. Loosening it (a higher tier, a less separated
review, fewer reviewers, a lower fault score, more unseen approvals, looser tripwires) is refused until you approve a
`policy` request at your own terminal, like any other weakening (docs/requests.md). Tightening it is adopted at once.
The profiles order from least to most strict as `sandbox` < `lazy` < `guarded` < `phase-gated`.

## Planned stages

| Stage | What it adds | Status |
|---|---|---|
| 0 | The `lazy` profile, its keys, validation, policy and settings page | done |
| 1 | The sealed mandate: on the plan card, `mandate show`, `mandate revoke` | done |
| 2 | Risk tiers and the verdict on merges into the phase branch, `mandate checkpoint`, trust per area | done |
| 3 | Requests, asks and escalations: housekeeping requests, denial tripwires, loop detection and the rescue with a diagnosis and the person's hint are done; the guard's asks stay asks | done |
| 4 | Evidence an agent cannot game: the planted fault check, sealed acceptance tests with a hidden share and a second opinion from another fresh reviewer for T2 are done | done |
| 5 | The intent interview: the coverage map gating the proposal and the assumptions on the card are done; the question hunt by a fresh reviewer and questions tagged by area, from the hunt or during the build, are done; the example book is to come | in progress |
| 6 | The production bar: the catalogue, the answers, evidence, waivers and the last-phase condition are done; the access matrix proved cell by cell is done; secret slots and seed data are to come | in progress |
| 7 | The driver: `lazy next` and `lazy run` are done; parallel waves, a rehearsal, the forecast and model routing by tier are to come | in progress |
| 8 | `lazy report`, `lazy inbox` and the cockpit on the overview of `agentready ui` are done; the engine's own lines in Arabic are to come | in progress |
| 9 | Importing plans written with Spec Kit and OpenSpec is done; care runs for a finished product are to come | in progress |
| 10 | A scripted trial of a whole run, with a stand-in agent, from the merge to the closed plan is done; a live trial on a real product with a real agent tool is next | in progress |
