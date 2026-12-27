package cli

import (
	"flag"
	"fmt"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/platform"
)

func init() {
	Register(
		&Command{Path: "vault log", Summary: "List the vault repository's commits and tagged states",
			Help: "Every changing command commits the vault with a message that names it; plan baselines and phase closures " +
				"are annotated tags. --tags lists only the tagged states, which 'report progress --since' compares.",
			Examples: []string{"agentready vault log", "agentready vault log --limit 50", "agentready vault log --tags --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.IntFlag(fs, "limit", 20, "show at most this many commits (0: all)")
				c.BoolFlag(fs, "tags", "list the tagged states only")
			},
			Run: runVaultLog},
		&Command{Path: "vault export", Args: "<file>", Summary: "Save the whole vault to one bundle file",
			Help: "Writes the vault repository (every commit, the worklog, the records and the tags) to a git bundle, for a " +
				"backup or to move the vault to another machine. The file must not exist yet and must be outside the vault. " +
				"The export waits for any running command, so the bundle is always a complete state.",
			Examples: []string{"agentready vault export ../backup/project-vault.bundle", "agentready vault export ~/backups/project-2026-12-12.bundle --json"},
			Who:      WhoAny,
			Run:      runVaultExport},
		&Command{Path: "vault import", Args: "<file>", Summary: "Restore or bring the vault up to date from a bundle (human channel)",
			Help: "In a project without a vault (a fresh clone), restores the vault exactly as it was exported. In a project " +
				"with a vault, takes the bundle only when it continues this vault's history; a bundle that has diverged, " +
				"or that uses this vault's identifiers for other work, is refused and nothing changes. Hooks are not part " +
				"of the vault: install them after a restore.",
			Examples: []string{"agentready vault import ../backup/project-vault.bundle", "agentready vault import /media/usb/project-vault.bundle"},
			Who:      WhoHuman, Mutates: true,
			Run: runVaultImport},
		&Command{Path: "report progress", Summary: "Show what changed between two tagged states of the vault",
			Help: "Compares the state at --since (a tag such as plan/AR-PLAN-0001/r0001, or a vault commit) with the state " +
				"at --to, or with the current state: plans, phases, features and tasks that moved, criteria newly verified " +
				"and items created. 'agentready vault log --tags' lists the states.",
			Examples: []string{"agentready report progress --since plan/AR-PLAN-0001/r0001",
				"agentready report progress --since phase/AR-PHASE-0001 --to phase/AR-PHASE-0002 --json"},
			Who: WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "since", "", "the earlier state: a tag or a vault commit (required)")
				c.StrFlag(fs, "to", "", "the later state (default: now)")
			},
			Run: runReportProgress},
		&Command{Path: "report view", Summary: "Write the progress page, in English or Arabic, and print where it is",
			Help: "Writes views/PROGRESS.html in the vault: one self-contained page with the task counts, what waits for " +
				"you, what is blocked, every plan, phase and feature with a progress bar, a feature filter, the recent " +
				"activity, the gates with their latest results, the branches in flight with the files they share and the " +
				"rules in effect. It needs no network and runs only its own code. Open it in any browser. The switch in the top " +
				"corner changes between English and Arabic and stays in the same place in both; the browser remembers the " +
				"choice. --lang sets the language the page opens in, and later regenerations (every 'status') keep it.",
			Examples: []string{"agentready report view", "agentready report view --lang ar", "agentready report view --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "lang", "", "the language the page opens in: en or ar (default: the page's current one, or en)")
			},
			Run: runReportView},
		&Command{Path: "uninstall", Summary: "Remove AgentReady from the project, or with --global from this computer (human channel)",
			Help: "Removes the git hook shims (a hook that was there before gets its name back), the adapter files (what they " +
				"replaced is restored) and the exclude entries AgentReady wrote, except the vault's own. The vault and the " +
				"key stay, so a later 'agentready init' continues where it was. Refused while a session is live, a task " +
				"lease is held or a worktree created by AgentReady exists. In a project that AgentReady cannot open any more, only the " +
				"hooks go. --purge also moves the vault out of the project, " +
				"beside it, after you type its path; it is never deleted.\n" +
				"--global removes AgentReady from this computer: it does the above in every project it knows, takes back the " +
				"PATH change of the installer and deletes the program. It lists everything first and asks once. Every project " +
				"keeps its files and its vault, and your approval key stays unless you add --delete-key. It does not know a " +
				"project that was set up by a version before 1.1.0 and not used since, or a copy of a project's folder: " +
				"--search looks for them in a folder.",
			Examples: []string{"agentready uninstall", "agentready uninstall --purge", "agentready uninstall --global --dry-run", "agentready uninstall --global --search ~/code"},
			Who:      WhoHuman, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "purge", "also move the vault out of the project")
				c.BoolFlag(fs, "global", "remove AgentReady from this computer: every project's hooks and tool files, the PATH change and the program")
				c.BoolFlag(fs, "dry-run", "with --global: show what would be removed and change nothing")
				c.MultiFlag(fs, "search", "with --global: also look for projects below this folder, and for those that links in it lead to (repeatable)")
				c.BoolFlag(fs, "delete-key", "with --global: also delete the approval key, after you type its path; approvals made with it can then no longer be checked")
			},
			Run: runUninstall},
	)
}

func runVaultLog(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	if c.Bool("tags") {
		tags, err := e.V.Tags()
		if err != nil {
			return nil, err
		}
		if len(tags) == 0 {
			c.Printf("No tagged states yet. A plan revision or a phase closure creates one.\n")
		}
		for _, t := range tags {
			c.Printf("%-32s %s  %s\n", t.Name, t.At, t.Message)
		}
		if tags == nil {
			return []any{}, nil
		}
		return tags, nil
	}
	list, err := e.V.Log(c.Int("limit"))
	if err != nil {
		return nil, err
	}
	for _, en := range list {
		tag := ""
		if len(en.Tags) > 0 {
			tag = "  [" + strings.Join(en.Tags, ", ") + "]"
		}
		c.Printf("%s %s  %s%s\n", en.Commit[:12], en.At, en.Subject, tag)
	}
	if list == nil {
		return []any{}, nil
	}
	return list, nil
}

func runVaultExport(c *Ctx) (any, error) {
	file, err := c.Arg(0, "<file>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	res, err := e.VaultExport(file)
	if err != nil {
		return nil, err
	}
	c.Printf("Exported the vault (%d events, %d tags) to %s\nRestore it with: agentready vault import %s\n", res.Events, len(res.Tags), res.File, res.File)
	return res, nil
}

func runVaultImport(c *Ctx) (any, error) {
	file, err := c.Arg(0, "<file>")
	if err != nil {
		return nil, err
	}
	env, err := c.EngineEnv()
	if err != nil {
		return nil, err
	}
	var res *engine.ImportResult
	e, oerr := c.Engine()
	switch {
	case oerr == nil:
		if _, err := human(c, func(*engine.Engine) (string, error) {
			return "Import " + file + " into the vault " + e.V.Dir + ": it is taken only if it continues this vault's history.", nil
		}); err != nil {
			return nil, err
		}
		res, err = e.VaultImport(file)
	case core.As(oerr).Code == "AR-E0101":
		if err := c.HumanChannel("Restore the vault of this project from " + file + "."); err != nil {
			return nil, err
		}
		res, err = engine.RestoreVault(env, file)
	default:
		return nil, oerr
	}
	if err != nil {
		return nil, err
	}
	switch res.Outcome {
	case "restored":
		c.Printf("Restored the vault (%d events) at %s\n", res.Events, res.Restored)
	case "fast-forwarded":
		c.Printf("Brought the vault up to date from %s (%d events)\n", res.File, res.Events)
	case "up-to-date":
		c.Printf("The vault already equals %s; nothing changed\n", res.File)
	case "already-contained":
		c.Printf("The vault already contains everything in %s; nothing changed\n", res.File)
	}
	for _, n := range res.Next {
		c.Printf("Next: %s\n", n)
	}
	return res, nil
}

func runReportProgress(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	since := c.String("since")
	if since == "" {
		hint := "a tag from 'agentready vault log --tags'"
		if tags, _ := e.V.Tags(); len(tags) > 0 {
			hint = tags[len(tags)-1].Name + " (see 'agentready vault log --tags')"
		}
		return nil, core.M("AR-E0005", "{value}", "nothing", "{name}", "--since", "{reason}", "the comparison needs an earlier state", "{allowed}", hint)
	}
	d, err := e.ProgressSince(since, c.String("to"))
	if err != nil {
		return nil, err
	}
	c.Printf("From %s (event %d) to %s (event %d): %d events\n", d.From.Rev, d.From.Event, d.To.Rev, d.To.Event, d.Events)
	if len(d.Changes) == 0 {
		c.Printf("Nothing moved.\n")
	}
	kind := ""
	for _, ch := range d.Changes {
		if ch.Kind != kind {
			kind = ch.Kind
			c.Printf("\n%s (%d)\n", plural(kind), d.Counts[kind])
		}
		c.Printf("  %-22s %s → %s\n", ch.ID, ch.From, ch.To)
	}
	return d, nil
}

// ViewData is the result of 'report view'.
type ViewData struct {
	Path     string `json:"path"`
	Language string `json:"language"`
}

func runReportView(c *Ctx) (any, error) {
	lang := c.String("lang")
	if lang != "" && lang != "en" && lang != "ar" {
		return nil, core.M("AR-E0005", "{value}", lang, "{name}", "--lang", "{reason}", "the page is written in English or Arabic", "{allowed}", "en, ar")
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	p, err := e.BuildProgress()
	if err != nil {
		return nil, err
	}
	if err := e.WriteProgressViews(p, lang); err != nil {
		return nil, err
	}
	path := e.V.Path("views", "PROGRESS.html")
	d := ViewData{Path: path, Language: e.PageLanguage()}
	c.Printf("The progress page is ready. Open it in a browser:\n  %s\n", path)
	return d, nil
}

func plural(kind string) string {
	if strings.HasSuffix(kind, "y") {
		return strings.ToUpper(kind[:1]) + kind[1:len(kind)-1] + "ies"
	}
	return strings.ToUpper(kind[:1]) + kind[1:] + "s"
}

func runUninstall(c *Ctx) (any, error) {
	if len(c.Args) > 0 { // a project's path beside --global must not read as "only this one"
		return nil, core.M("AR-E0004", "{arg}", c.Args[0], "{cmd}", "uninstall")
	}
	purge := c.Bool("purge")
	if c.Bool("global") {
		if purge {
			return nil, core.M("AR-E0005", "{value}", "--purge", "{name}", "--global", "{reason}", "it moves the vault of one project", "{allowed}", "--dry-run, --search, --delete-key")
		}
		return runUninstallGlobal(c)
	}
	for _, f := range []string{"dry-run", "delete-key"} {
		if c.Bool(f) {
			return nil, globalOnly("--" + f)
		}
	}
	if len(c.List("search")) > 0 {
		return nil, globalOnly("--search")
	}
	cmd := "uninstall"
	if purge {
		cmd += " --purge"
	}
	if _, err := c.Engine(); err != nil {
		env, eerr := c.EngineEnv()
		if eerr != nil || env.Vault != "" {
			return nil, err
		}
		if p := engine.StrayProject(env, err); p != nil && !purge {
			return runUninstallStray(c, p)
		}
		if core.As(err).Code == "AR-E0101" && !engine.HasHooks(env) {
			return nil, core.M("AR-E0127", "{path}", fmt.Sprint(core.As(err).Details["path"]))
		}
		return nil, err
	}
	e, err := human(c, func(e *engine.Engine) (string, error) {
		if b := e.UninstallBlockers(); len(b) > 0 {
			return "", core.M("AR-E0115", "{cmd}", cmd, "{cause}", strings.Join(b, "; "),
				"{why}", "removing AgentReady while work is under way would strand that work",
				"{do}", "end the sessions (agentready session end), let the leases lapse and finish or remove the worktrees, then run it again")
		}
		text := "Remove AgentReady from " + e.V.Root + ": the git hooks, the adapter files and the exclude entries go; the vault " + e.V.Dir + " stays."
		if purge {
			text = "Remove AgentReady from " + e.V.Root + " and move the vault " + e.V.Dir + " to " + e.PurgeTarget() + " (it is not deleted)."
		}
		return text, nil
	})
	if err != nil {
		return nil, err
	}
	if purge {
		if err := c.ConfirmTyped("Second confirmation: the vault "+e.V.Dir+" leaves the project.", e.V.Dir); err != nil {
			return nil, err
		}
	}
	res, err := e.Uninstall(purge)
	if err != nil {
		return nil, err
	}
	report := func(label string, list []string) {
		if len(list) > 0 {
			c.Printf("%-26s %s\n", label, strings.Join(list, ", "))
		}
	}
	report("Hooks removed", res.HooksRemoved)
	report("Hooks restored", res.HooksRestored)
	report("Adapters removed", res.Adapters)
	report("Files removed", res.FilesRemoved)
	report("Files restored", res.FilesRestored)
	report("Changed files backed up", res.FilesKept)
	report("Exclude entries removed", res.Excludes)
	if res.MovedTo != "" {
		c.Printf("The vault was moved to %s\nTo use it again, move it back to %s/%s and run: agentready init\n", res.MovedTo, e.V.Root, brand.VaultDir)
	} else {
		c.Printf("The vault stays at %s; 'agentready init' installs AgentReady again with it.\n", res.Vault)
	}
	c.Printf("%s", hookNotes(res))
	return res, nil
}

// ConfirmTyped asks the human, already proved at the terminal, to type expected back exactly (a second confirmation
// for what cannot be taken back in one step).
func (c *Ctx) ConfirmTyped(what, expected string) error {
	if !c.confirmTyped(what, expected) {
		return core.M("AR-E0116")
	}
	return nil
}

func (c *Ctx) confirmTyped(what, expected string) bool {
	fmt.Fprintf(c.IO.Stderr, "%s\nType %s to confirm: ", what, expected)
	line, _ := platform.ReadLine(c.IO.Stdin)
	return strings.TrimSpace(line) == expected
}
