# Memory

Memory is what every agent and every tool should know about the project and would otherwise have to rediscover:
conventions, structure, decisions, lessons, known issues. It is plain Markdown under the vault's `memory/` folder,
so any tool can read it without AgentReady, and the vault's git history versions it.

## Files

| File | Holds |
|---|---|
| `INDEX.md` | One line per memory file, and the loading map in its frontmatter. Start here. |
| `PROJECT.md` | What the project is: essentials, goals, constraints, environment |
| `ARCHITECTURE.md` | Structure, components and key flows, short; details go in `components/` |
| `CONVENTIONS.md` | Naming, code, tests, commits and reviews |
| `DECISIONS.md` | A digest of decisions, each linking its decision record |
| `LESSONS.md` | Mistakes and discoveries worth keeping |
| `KNOWN-ISSUES.md` | Current defects, flaky tests, workarounds |
| `OPEN-QUESTIONS.md` | A digest of the open questions (the register is authoritative) |
| `ACTIVE.md` | What is being worked on now; generated from state at every checkpoint, never edited |
| `components/<name>.md`, `integrations/<name>.md` | Knowledge about one component or one external integration |
| `history/` | Session digests and superseded entries, written by the engine |

`init` creates the standard files from templates and the three folders. It never overwrites a file that exists.

## Entries

```markdown
### AR-MEM-0042 — Use pnpm, never npm
All package operations use pnpm 9; the lockfile is `pnpm-lock.yaml`.
<!-- ar: conf=verified src=code:package.json at=2026-11-11 by=AR-SES-0031 tool=opencode tags=build,deps key=build.package_manager -->
```

- The heading carries the identifier and the title; the body is a few sentences; the metadata line ends the entry.
- `conf` says how sure the entry is: `verified` (checked against code or command output), `instruction` (the user
  said so), `decision` (a decision record), `assumption` or `uncertain`.
- `src` says where it comes from: `code:<path>`, `user:<reference>`, `doc:<path or URL>`, `run:<AR-RUN id>`,
  `adr:<id>` or `session`. `at`, `by`, `tool` and `model` say when and by which session it was established.
- `tags` feed the loading map and search; `key` names a single-valued fact (two live entries with one key and
  different text contradict each other); `review` and `expires` are dates for revalidation and temporary facts.
- A heading inside a code fence is an illustration, never an entry.

## Commands

```sh
agentready memory add --file CONVENTIONS.md --section Code --title "Use pnpm, never npm" \
  --body "All package operations use pnpm 9." --conf verified --src code:package.json --tags build,deps
agentready memory list --tag deps
agentready memory lint
agentready memory seed --dry-run
```

- `memory add` assigns the identifier and writes the provenance itself. It refuses an entry longer than
  `memory.budgets.entry_chars` (AR-E0611) and anything that looks like a secret (AR-E0612, naming the rule, never the
  value). A new `components/` or `integrations/` file is created and listed in the index.
- `memory lint` exits 1 while anything below is wrong, and lists entries that are due without failing.
- `memory stats` shows the lines and entries of each file against its limit, the entries per confidence class, the
  files over budget and the number of entries due.
- `memory seed` gives an existing project a head start with verified entries that cite its own paths: languages and
  project type (PROJECT.md), the package manager, the checks and the commit style (CONVENTIONS.md), and one
  `components/<name>.md` per `existing` or `partial` inventory capability whose evidence exists. Facts already in
  memory, by key, are skipped, so it can be run again after the inventory grows.

## Consolidation

Memory stays useful only if it is kept small and current. Three habits do that.

```sh
agentready memory note "the export test times out when the runner is busy" --tags tests
agentready memory candidates
agentready memory promote NOTE-0001 --file KNOWN-ISSUES.md --conf uncertain
agentready memory discard NOTE-0002 --reason "fixed in AR-TASK-0143"
agentready memory supersede AR-MEM-0042 --title "Use pnpm 10" --body "Upgraded on 2026-12-01." --conf verified --src code:package.json
```

- **The inbox.** `memory note` keeps an observation without deciding yet where it belongs or how sure it is; gate
  runs add flaky-gate notes there too. `memory promote` files a note as an entry, keeping the session and date that
  took it; the confidence class is always chosen at promotion. `memory discard` closes a note with a reason.
  `session end` lists the notes still open (warning AR-W0610) and the session digest counts them.
- **Superseding.** `memory supersede` replaces an entry: either with a new one written now (by default in the same
  file and section, with the old key and tags, and `supersedes=` pointing back) or with an existing entry named by
  `--by`. The old entry moves to `history/superseded-YYYY.md` with a line that links its successor, and the vault's
  git history keeps both versions. This is how a MEM-CONTRADICTION is resolved.
- **Session digests.** `session end` appends a digest of 3 to 8 lines to `history/YYYY-MM.md`: the session, the task
  and its next step, the branch and commit, the last known good run, what waits on a human, the inbox and the handoff.

Entries under `history/` are no longer live: lint, `memory list` and context leave them out.

## Search and context

```sh
agentready context --orient                  # where everything is, at most 120 lines, changes nothing
agentready context --task AR-TASK-0012       # what to read before this task, with line counts
agentready context --task AR-TASK-0012 --print
agentready context --role reviewer --activity debugging
agentready memory search stripe webhook --tag integration:stripe --conf verified
```

- `context` evaluates the loading map at the top of `memory/INDEX.md` in order. A task contributes its `components`
  and its own and its feature's `tags`; a feature contributes those of all its tasks. `{component}` and `{name}` in a
  path are filled in (`integration:stripe` → `integrations/stripe.md`), each place is listed once, and a place the map
  names that does not exist yet is shown as not written yet. Only files under `memory/` are read: a place outside it
  (an absolute path, or one that climbs out with `..`) is never read and is shown as not written yet, so an edited map
  cannot print a file the guard keeps from agents.
- After the map come related entries from other files whose tags meet the task's components or tags
  (`component:auth`, `integration:stripe`), most tags in common first.
- Expired entries are dropped from the text and named. The list stops at `memory.context_budget_lines` (400 by
  default) and names what it left out, so an agent never loads more than the budget.
- `memory search` ranks live entries with BM25 (k1 1.2, b 0.75) over the title, counted twice, the text, the tags and
  the identifier. Common words are ignored and a plain plural matches its singular. `--tag` needs every tag given,
  `--conf` accepts any class given, `--limit` caps the list (10 by default). Only the hits are printed.

## What lint checks

| Rule | Finds |
|---|---|
| MEM-FORMAT | A malformed entry heading, a date that is not YYYY-MM-DD, unknown metadata |
| MEM-ID | Two entries with one identifier |
| MEM-PROVENANCE | A missing metadata line, `src`, `at` or `by`, or a source of an unknown kind |
| MEM-CONFIDENCE | A missing confidence class or one that is not among the five |
| MEM-INDEX | A memory file the index does not list, a listed file that does not exist, an index without a loading map |
| MEM-CONTRADICTION | Two live entries with one `key` and different text; keep one with `memory supersede` |
| MEM-DUPLICATE | Two entries with the same title (case and spacing ignored) |
| MEM-PATH | A `code:` source or a path in backticks that no longer exists in the project |
| MEM-STALE | A reference to an item that does not exist or is deprecated, or to a memory entry that does not exist |
| MEM-LINK | A Markdown link to a memory file or project path that does not exist |
| MEM-TAG | A tag outside the vocabulary (`tags:` in the frontmatter of INDEX.md) |
| MEM-BUDGET | A file over `memory.budgets.file_lines`, an entry over `entry_chars`, an index over `index_lines`; each message says how to consolidate |
| MEM-REVIEW, MEM-EXPIRED | Listed, not failing: an entry whose `review` date has come, or whose `expires` date has passed (it is left out of context output) |

## Choices made where the design left room

- The metadata line ends an entry; prose after it belongs to the file, not to the entry above.
- Values in the metadata line never contain spaces: tags are comma-separated and a space in a source reference is
  written `%20`.
- Component file names come from the capability identifier (`CAP-SIGNIN` → `components/signin.md`).
- `memory/components`, `memory/integrations` and `memory/history` each hold a `.keep` file, because git keeps no empty
  folder; it is not a memory file.
- The tag vocabulary is the `tags:` list in the frontmatter of INDEX.md; a word that ends in `*` allows every tag with
  that prefix (`integration:*`). `memory add` refuses a tag outside it (AR-E0614). An index without a `tags:` list,
  from an older vault, has no vocabulary and no tag is checked.
- A path is checked when it appears in backticks with at least one slash (`internal/auth/signin.go`), so commands and
  file names alone are not mistaken for paths.
- Entries due for review or expired are listed by lint but do not fail it: a date that comes is a reminder, not a
  defect.
- Search is lexical and runs over the parsed entries each time; memory is small enough (a few hundred entries within
  the budgets) that no index file is kept, so nothing can go stale. An index without a loading map falls back to the
  `always` rule of the template (PROJECT.md essentials, CONVENTIONS.md, ACTIVE.md).
- `context --orient` shows at most 8 plans, tasks and ready items and 16 memory files, each followed by how many more
  there are, so it stays within two screens however large the project grows.
