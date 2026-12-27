# Installing, updating and removing AgentReady

AgentReady is one program file. The install scripts download it from the project's GitHub releases, check it, put it in
a folder of your own and put that folder on your `PATH`, so that `agentready` runs from any folder. They need no
administrator rights and change nothing for other people on the computer. AgentReady also needs
[git](https://git-scm.com/downloads) 2.34 or newer.

## Install

On Linux or macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.sh | sh
```

On Windows, open the Start menu, type `PowerShell`, press Enter and paste this (Windows PowerShell 5.1 and PowerShell 7
both work):

```powershell
irm https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.ps1 | iex
```

On Windows `agentready` works at once in that window. On Linux and macOS open a new terminal, or run the one line the
script prints for the terminal that is open: a script cannot change the terminal that started it. Editors and agent
tools that were open find the program after a restart.

| | Linux and macOS | Windows |
|---|---|---|
| The program goes to | `~/.local/bin/agentready` | `%LOCALAPPDATA%\agentready\bin\agentready.exe` |
| Another folder | `--dir <folder>` or `AGENTREADY_INSTALL_DIR` | `-Dir <folder>` or `$env:AGENTREADY_INSTALL_DIR` |
| A certain version | `--version 1.1.0` | `-Version 1.1.0` |
| Leave `PATH` alone | `--no-modify-path` or `AGENTREADY_NO_MODIFY_PATH=1` | `-NoModifyPath` or `$env:AGENTREADY_NO_MODIFY_PATH = "1"` |
| Another place for the release files (a mirror) | `AGENTREADY_BASE_URL`, with `--version` | `$env:AGENTREADY_BASE_URL`, with `-Version` |

Options go after the script, like this:

```sh
curl -fsSL https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.sh | sh -s -- --version 1.1.0
```

```powershell
& ([scriptblock]::Create((irm https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.ps1))) -Version 1.1.0
```

A variable for `install.sh` belongs to `sh`, behind the `|`:

```sh
curl -fsSL https://raw.githubusercontent.com/AfterLeads/AgentReady/main/scripts/install.sh | AGENTREADY_NO_MODIFY_PATH=1 sh
```

Both scripts compare the download with its line in the release's `SHA256SUMS` and install nothing when it does not
match. The program that is there already is replaced only by one that runs on your computer; otherwise it stays. To check
a download by hand, compare `sha256sum <archive>` (`shasum -a 256 <archive>` on a Mac, `Get-FileHash <archive>` on
Windows) with that line.

### From source

With Go installed, `go install github.com/afterleads/agentready/cmd/agentready@latest` builds the program into Go's own
folder (`go env GOBIN`, else the `bin` folder in `go env GOPATH`). Go does not put that folder on `PATH`; whether it is
there depends on how Go was installed.

## What changes on your computer

Installing again changes nothing twice: an entry or a line that is there already stays where it is.

**Windows.** The folder goes to the front of the `Path` variable of your account (`HKEY_CURRENT_USER\Environment`).
Every other entry stays exactly as it is written, also one with a variable such as `%USERPROFILE%\bin`. The variable
for the whole computer is not touched. When a program is running while you update, its file is renamed, and deleted by
the next install.

**Linux and macOS.** One line is added at the end of the startup files that your shells read, and nothing else in them
changes. The line ends with `# added by the AgentReady installer` and does nothing when the folder is on `PATH`
already. It is added also when only the open terminal has the folder on its `PATH`, because the next one would not. A
folder that every program has on its `PATH`, such as `/usr/local/bin`, needs no line.

| Shell | File |
|---|---|
| bash, sh and other POSIX shells | each of `~/.bash_profile`, `~/.bash_login`, `~/.profile` and `~/.bashrc` that exists; `~/.profile` is made when there is none of the first three, and on Linux `~/.bashrc` when your shell is bash |
| ksh, mksh | also `~/.kshrc` or `~/.mkshrc` |
| zsh | `.zshrc` in your home folder or in `ZDOTDIR` |
| fish | a file of its own, `conf.d/agentready.fish`, in fish's configuration folder |

Run it without `sudo`: with it, the files would belong to root, so the script stops when it would install into your home
folder that way. For any other shell (Nushell, csh) it says which folder to add.

**Notes.** The scripts note which file or entry they changed in `installer.txt`, in AgentReady's folder for your
account (`~/.local/share/agentready`, `~/Library/Application Support/agentready`, `%LOCALAPPDATA%\agentready`). That
folder also holds your approval key and, for `uninstall --global`, a note for each project with the paths of its folder.

**On a build machine.** On GitHub Actions the folder is handed to the later steps of the job through `GITHUB_PATH`. On
any other machine with `CI` set, nothing is changed and the script names the folder to add. In a container image, set
`PATH` in the image, because no startup file is read there:

```dockerfile
ENV PATH="/root/.local/bin:$PATH"
```

### Undo the PATH change

`agentready uninstall --global` does it for you, together with the program. To take out only the `PATH` change:

- **Windows:** open the Start menu, type `environment variables` and choose the entry for your account. In the upper list
  select **Path** and press **Edit**, select the line with `agentready\bin`, press **Delete**, then **OK** twice.
- **Linux and macOS:** delete the line that ends with `# added by the AgentReady installer` from the files above, and
  `conf.d/agentready.fish` if you use fish.

## Update

Run the install command again. The new version takes the place of the old one in the same folder, so the git hooks and
agent tools of your projects use it from then on. Then, in each project:

```sh
agentready adapter update
agentready doctor
```

The first rewrites the agent tools' files where the new version changed them, and the second says when anything else needs
you.

If you installed with `--dir`, use the same folder again. After `go install`, run `go install` again.

If the program ends up in another folder, for example because you used `go install` before and the script now, your
projects still call the old copy. Run `agentready hooks repair` and `agentready adapter update` in each project, and
delete the old copy only after that. The script tells you when it finds another version on your `PATH`.

## Remove

Close your agent tools and editors first, then run this in a terminal:

```sh
agentready uninstall --global
```

It lists everything and changes nothing until you type the code it shows. With `--dry-run` it only lists. The command came
with version 1.2.0, so update first if yours is older. If updating still gives you 1.1.0, 1.2.0 is not out yet: keep the
program until then. Do not just delete the program: the git hooks in your projects call it and refuse to commit without
it, so that nobody gets around them by deleting a file.

The command is for a person at a terminal; an agent is refused, and so is a run with `sudo`, which would look at the
wrong account. On Windows use PowerShell or Windows Terminal: Git Bash's own window is no terminal to Windows programs.
After you typed the code, it

1. takes AgentReady out of every project it knows, as [`agentready uninstall`](vault.md#removing-agentready) does: the
   git hooks and the agent tools' files go, and what they replaced comes back;
2. takes back the `PATH` change, unless other programs are in that folder too;
3. deletes the program, including a copy from `go install`, but not one that you built in a source folder. Windows does
   not delete a program that is in use, so there the file is moved into your temporary folder, and the command names it
   for you to delete.

**What stays.** Your files, every project's `.agentready` folder (its plans, evidence and approvals) and your approval
key. If you install AgentReady again, `agentready init` in a project goes on where it was, and `agentready adapter
install` connects your agent tool again. `--delete-key`
also deletes the key and the records of the trusted remotes, after you type the key's path: nobody can check your
earlier approvals after that, and there is no copy.

**What stops it.** If a session is live, a task is held or a worktree of AgentReady is open in any project, the command
names them and changes nothing. It also stops, for you to read the list again, when something changed while it waited for
your answer, when git is not installed or cannot read a project's settings, and when a project runs the hooks of a shared
folder that call AgentReady and that no removal takes out. If one project fails, or still has a hook that calls AgentReady,
the program stays; run the command again once that is solved.

**Projects it does not know.** Read the list of projects before you type the code. It cannot know a project that you set up
with a version before 1.1.0 and did not use since, or a copy of a project's folder, and git would refuse every commit in
one of those afterwards. If one is missing, name the folder to look in:

```sh
agentready uninstall --global --search "$HOME/code"
```

It also lists projects that were there once and are not now, for example on a drive that is not connected.

**What it leaves to you.** A hook manager (husky, pre-commit, lefthook) or a hook of your own that calls AgentReady keeps
its own configuration, lines that you added to one of AgentReady's hooks are kept beside it, and a program in a folder that only
an administrator can change is named for you to delete. The command says so when that is the case.

### If the program is gone already

When commits stop with "AgentReady: engine not found at …", install it again and run `agentready uninstall` in that project.
Then remove the program with `agentready uninstall --global`.

By hand, in one project: delete the files in the project's hooks folder (`git rev-parse --git-path hooks` names it) whose
second line says "Generated by AgentReady". A file that ends in `.agentready-chained` is a hook of your own that was there
before; it works again once you take that ending off. Then take the entries that call `agentready` out of your agent
tool's settings in the project (for Claude Code `.claude/settings.local.json`), or the tool refuses its steps.
