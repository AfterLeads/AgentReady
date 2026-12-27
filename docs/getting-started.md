# Getting started

This guide takes you from an empty folder to your first approved feature. It takes about twenty minutes. You do
the steps marked **You**; your coding agent does the steps marked **Agent**, and it learns them from the adapter
that step 4 installs, so you only need to read them to know what to expect.

## 1. Check what you need

**You:**

```sh
git --version
agentready version
```

Git must be 2.34 or newer; there is a [download](https://git-scm.com/downloads) for every system. If `agentready` is
not found, [install it](install.md) and open a new terminal.

## 2. Set up a project

**You**, in the folder of your project (an existing repository or a new one). A project needs a folder of its own, so a new
one starts like this:

```sh
mkdir my-project
cd my-project
```

AgentReady refuses your home folder and folders such as Desktop and Documents, because everything in a project's folder can
go into its git repository. Only if the folder is not a repository yet:

```sh
git init
```

Then:

```sh
agentready init
agentready status
agentready doctor
```

`init` creates `.agentready/`, the configuration and the git hooks (`agentready init --dry-run` lists what it would
write and changes nothing). `status` shows where things stand, and `doctor` checks git, the vault, the hooks and the
adapters.

`.agentready/` is a private git repository of its own. Your project repository ignores it, so nothing of it is
ever pushed with your code. `git status` shows nothing new after `init`.

## 3. Tell AgentReady how to check your project

A task counts as done only when your project's own checks pass, so AgentReady needs to know them. `init` proposes
checks from what it finds (`agentready detect` shows what that is) and writes them under `gates:` in
`.agentready/config.yaml`, each marked `confirm: true`.

Do this, and choose the profile, before any other command that changes something. ([Lazy mode](lazy.md) has a switch
of its own, `agentready lazy on`, that you can use at any time.) `init` does not lock the settings in: the first
changing command after it, such as `agentready adapter install`, makes `config.yaml` as it then is the approved
policy. After that, a weaker setting needs a `policy` request that you approve
([Requests](requests.md#the-approved-policy)).

**You**, the easy way, with no file to edit:

```sh
agentready ui
```

It opens the settings page in your browser. On **Checks**, look at each proposed command and press **Looks right** for the ones you keep, add any that are
missing with **Add a check**, then press **Review and save**. The page checks the settings and writes
`.agentready/config.yaml` for you. [The settings page](settings-page.md) explains it, and every other setting is on
it too.

**Or** edit the file yourself: open `.agentready/config.yaml`, check each proposed command, delete `confirm: true`
from the ones you keep, and add any that are missing. In a folder with no code yet there is nothing to detect, so
`init` writes the built-in repository checks instead (stray secrets and private files, conflict markers, file names
that clash on Windows or macOS, text hygiene), which need no toolchain and no confirmation. They run no tests, so add your
build and test commands beside them as soon as they exist: until then `task done` refuses a task that a test has to prove,
with "has no passing test named after it". For example:

```yaml
gates:
  - {id: build, run: "npm run build", tags: [build]}
  - {id: unit, run: "npm test", tags: [unit]}
gate_profiles:
  task: [build, unit]
  feature: [build, unit]
  merge: [build, unit]
```

```sh
agentready config validate
```

That says whether the file is valid and how many gates it has. [Verification gates](verification.md) explains every field.

## 4. Connect your agent tool

**You:**

```sh
agentready adapter install claude-code
```

Other names are `opencode`, `cursor`, `codex` and `generic`. `agentready adapter status` shows what is installed and
whether it drifted, and `agentready adapter sandbox claude-code` the permission settings we recommend.

For OpenCode, install it as `agentready adapter install opencode --with plugin`: the plugin is the live guard that
checks every tool call, and `agentready doctor` warns while it is missing.

The adapter adds the instructions and hooks your tool reads, so the agent knows to start a session, follow the
plan and stop at the gates. Any tool that can run commands can use the `generic` adapter.

## 5. Let the agent plan

**You**, to your agent: describe what you want built, and ask it to plan the work with AgentReady. You do not have
to say how to split it: the agent chooses the workflow (a quick change, a bug fix, one feature, several features, a
new product, a change that keeps behaviour) and tells you which in one line; say "bigger" or "smaller" if it got
the size wrong ([planning.md](planning.md#choosing-the-workflow)).

**Agent:** writes the plan as files under `.agentready/plans/` with `agentready new plan`, `new req`, `new feature`
and `new task`, then checks it:

```sh
agentready lint          # every file is well formed, with file:line for each problem
agentready plan check    # every requirement is covered and every task has a scope
agentready plan propose --reason "first complete plan"
```

**You** can read the plan at any time:

- `agentready trace` shows requirement → acceptance criterion → feature → task.
- `agentready next` shows what is ready to start, and why everything else is not.

## 6. Approve the plan

A reviewer agent (a second session with the reviewer role) reviews the proposed plan. When it passes, the agent asks
you for approval and shows a card with an approval id.

**You**, in your own terminal (an agent cannot run this for you):

```sh
agentready approval list
agentready approve AR-APR-0001
```

The first lists what is waiting for you. The second shows the card again, then asks you to type a short code.
Use `agentready deny AR-APR-0001 --note "…"` to send it back with a reason.

In an agent tool whose adapter is installed, you can also type AgentReady's own commands in the chat:
`/agentready-status` shows where the project stands, `/agentready-stop` stops all work, and with `prompt-hook` in
`approval.channels` `/agentready-approve AR-APR-0001` decides from there ([all of them](adapters.md#chat-commands)).

## 7. Let the agent build

**Agent:** starts a session, takes the next ready task, writes the code and finishes it:

```sh
agentready session start --tool claude-code --model <model> --role implementer
agentready task start AR-TASK-0001
agentready task done AR-TASK-0001   # AgentReady runs your checks itself on a clean tree
```

A task is done only when AgentReady's own run of your project's checks passed for that exact commit. If the agent
claims more than the evidence shows, `task done` refuses and says why.

**You** can watch without interrupting:

- `agentready status` shows sessions, tasks in progress and anything waiting for you.
- `agentready next` shows what comes after the work in progress.

## 8. Review and approve the feature

When every task of a feature is done, a reviewer agent reviews the branch. After a PASS review the implementing agent
asks for your approval, and the card lists the human test steps of the feature.

**You:** follow the test steps on the card, then:

```sh
agentready approve AR-APR-0002
```

**Agent:** merges the feature with `agentready merge AR-FEAT-0001`, which makes a merge commit on the target branch.

## 9. When something goes wrong

- `agentready stop --reason "checking something"` stops every agent at its next command, and `agentready stop --clear`
  lets them go on. Only you can clear it, in your own terminal.
- `agentready doctor` says what is wrong and how to fix it.
- `agentready log verify` checks that the record has not been changed by hand.
- `agentready help <command>` says what a command does, with examples.

Every refusal says what happened, why, and what to do next, and carries a code you can look up in
[the message reference](reference/messages.md).

## 10. Before a release

```sh
agentready report dod --level release
```

It lists every condition of a release: every must requirement verified, no traceability gaps, every phase closed,
the release checklist ticked and nothing blocking. It exits 1 until all of them hold.

## Where to go next

- [Planning](planning.md): requirements, features, tasks and traceability.
- [Finishing a task](completion.md): the Definition of Done and evidence.
- [Review](review.md) and [approval](approval.md): the two gates after done.
- [Adapters](adapters.md): what each tool integration installs.
- [Command reference](reference/commands.md): every command with examples.
