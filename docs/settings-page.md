# The settings page

`agentready ui` opens a page in your browser where you can see and change every setting of
`.agentready/config.yaml` without editing the file. Each setting has a plain explanation in English and Arabic, its
default, and a mark when it protects your project. Nothing is written until you save, and every save can be undone.

```sh
agentready ui                 # opens the page in your default browser
agentready ui --lang ar       # opens it in Arabic (the page has a switch too)
agentready ui --no-open       # prints the address without opening a browser
agentready ui --port 8765     # a fixed port instead of a free one
```

Run it in your own terminal, in the folder of your project, and keep that terminal open while you use the page.
Type `q` and press Enter, or press **Close settings** on the page, to stop it.

## What you can change

The left side of the page lists the sections; together they hold every key of the file.

| Section | What it covers |
|---|---|
| Overview | Where the file is, whether the project is set up, checks found in the project, recent saves with Undo, whether work is stopped, git remotes you have not trusted, the [Lazy mode switch](#lazy-mode), the [commands you can type in your agent tool](#the-commands-in-your-agent-tool), and under profile `lazy` the cockpit: whether the mandate holds, what waits on you, the merges approved since your last look and the trust each area earned |
| Checks | The commands that prove the work is done (gates) and when each one runs (task, feature, merge, phase, stop, release) |
| Approvals | What needs your approval and at which step |
| Lazy mode | What the engine may approve for you under profile `lazy`: the risk tiers, how separate the reviewers are, and the counts that stop a run |
| Agent guard | What an agent's commands may do: unknown commands, network use, protected paths, rule packs |
| Limits | Budgets, scope and how strictly they are enforced |
| Review | Independent review: lenses, rounds, model diversity |
| Git and commits | Protected branches, branch names, commit message rules, merge mode |
| Repository, docs, dependencies | The built-in repository checks, documentation that must change with code, package checks |
| Planning, memory | How plans are checked and how much the memory may hold |
| Agent tools | Install, update or remove the adapter of Claude Code, OpenCode, Cursor, Codex or the generic one |
| Project | The project's name, its parts and the profile |

Choosing a profile (sandbox, lazy, guarded, phase-gated) fills in the settings that profile changes; you can still change
each one after. A value you chose yourself stays, and going back to the profile you came from puts everything back.

## Lazy mode

The Overview says whether [Lazy mode](lazy.md) is on, off or only half on (and then why), with a button that switches it.
The button does what `agentready lazy on` and `agentready lazy off` do: it changes every setting Lazy mode needs, or
puts the earlier ones back. Nothing is written until you save, and until then the card offers to take the switch back.
Switching either way loosens something, so your terminal asks for the code. When an agent switched Lazy mode off, the
card says what still counts, and which settings stay stricter, until you switch it off yourself.

## The commands in your agent tool

The Overview lists the [chat commands](adapters.md#chat-commands), such as `/agentready-lazy on`, and in which of your
installed tools they work. Where one needs an optional part (OpenCode's plugin, Codex's hooks) or the `prompt-hook`
channel, a button takes you to that setting.

## Setting up your checks

This is the page's answer to the step that used to need the file: setting your build, lint and test commands.

- **Checks found in your project.** `init` proposes checks from what it finds and marks them as not yet confirmed.
  On **Checks**, each proposed check shows its command. Press **Looks right** on each one you keep (this removes
  `confirm: true` for you), or **They all look right**.
- **Add a check.** Press **Add a check**, give it a short name and the command, and tick when it runs. A check found
  in the project that you do not have yet has an **Add** button of its own.
- **Remove a check.** Each check has a remove button; it also leaves the lists of when checks run.
- **Build into an ignored folder.** If your build writes files, have it write them to a folder listed in
  `.gitignore`, such as `bin/`, so that a check never leaves the working tree changed.

The page validates the settings as you type, the same way `agentready config validate` does, and says what is wrong
before you can save.

## Saving

**Review and save** lists every change, from the old value to the new one. When you save, the page writes
`.agentready/config.yaml` in the root of your project. In a project without AgentReady, the Overview offers to set it
up first (the same as `agentready init`), and the file is created where it belongs.

If the file changed since the page loaded it (in an editor, or from another command), the page does not overwrite
it; it offers to load the new version instead. If the file is broken, the page opens with the defaults and says what
is wrong, so that saving writes a valid file again.

**Undo.** Recent saves are listed on the Overview with an Undo button, and `agentready undo --list` lists them too; an
undo that loosens protection asks for the code, on the page and in the terminal. Undo
puts back the file as it was before that save.

## Changes that loosen protection

Some changes make the project less protected: turning a check off, allowing an agent's network use, removing an
adapter or turning off one of its optional parts (Codex's hooks, OpenCode's plugin), lowering an approval step,
switching Lazy mode on. The page marks these settings with the word "protection". When a save loosens protection, the
page does not write it straight away: your terminal shows what loosens and a four-letter code. Type the code there and
press Enter to confirm, or press Enter alone to refuse. Changes that only make the project stricter need no code.

This is the same rule as the rest of AgentReady: an agent cannot loosen your settings, because only the person at
the terminal sees the code. For the same reason, `agentready ui` refuses to start when an agent runs it.

**Git Bash on Windows.** Git Bash's own window (MinTTY) cannot read a code reliably, so there the page shows that
loosening changes cannot be confirmed. Everything else works. To confirm a loosening change, run `agentready ui` in
PowerShell or Windows Terminal, or as `winpty agentready ui` in Git Bash.

## How it stays private

- The page is served by `agentready ui` itself, on `127.0.0.1` only: no other computer can reach it, and it stops when
  the command stops. This is the only listener AgentReady has.
- The address carries a one-time key, made new each run; a request without it is refused, and so is a request from
  any other web page or under any other host name.
- The page loads nothing from the internet. Its style and script are built into the `agentready` program, and the
  browser is told to run nothing else.
- Every change is recorded in the vault's history like any other command.
