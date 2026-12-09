package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/AfterLeads/AgentReady/internal/brand"
	"github.com/AfterLeads/AgentReady/internal/config"
	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/eventlog"
	"github.com/AfterLeads/AgentReady/internal/platform"
	"github.com/AfterLeads/AgentReady/internal/session"
	"github.com/AfterLeads/AgentReady/internal/state"
	"github.com/AfterLeads/AgentReady/internal/vault"
)

// The codes of the catalog init names itself.
const (
	codeOtherMode        = "AR-E2005"
	codeVaultNotMade     = "AR-E4003"
	codeUncommittedFiles = "AR-E5002"
)

// making is what a step of making the vault returned. A failure the engine can name stays as it
// is; anything else is an environment problem — a folder or a file that could not be made or
// written — and is named as such, never reported as a defect of the engine.
func making(err error) error {
	var named *core.Error
	if errors.As(err, &named) {
		return err
	}
	return core.Fail(core.ExitEnvironment, codeVaultNotMade, "make the vault", err.Error(), nil)
}

// initData is what init reports (04 §3.1): the mode and the default branch, the folder of the
// vault, what was written — or would be, with --dry-run — and what to do next.
type initData struct {
	Mode    string         `json:"mode"` // new | existing
	Branch  string         `json:"branch"`
	Vault   string         `json:"vault"`
	DryRun  bool           `json:"dry_run"`
	Changed bool           `json:"changed"` // false: nothing was written — no changes
	Writes  []vault.Change `json:"writes"`
	Next    []string       `json:"next"`
}

// initCommand is init (04 §2, 04 §3.1). The root commit, the hooks and the adapters arrive with
// their features; until then init makes the repository when there is none, the vault and its
// commit.
var initCommand = &Command{
	Path:    []string{"init"},
	Purpose: "Make this folder a project of the engine: its vault, and a repository when it has none.",
	Help: "It makes the vault of this project next to the repository and keeps everything that is already there: a configuration and memory files stay as they are, and a root file with other content is copied to state/backups before it is replaced. " +
		"A folder with files that no commit holds stops it with exit 5: the owner commits first. Run it again at any time; it makes only what is missing.",
	StateChanging: true,
	Flags: func(s *FlagSet) {
		s.Bool("dry-run", "list everything init would write, and write nothing")
		s.String("mode", "the mode the project must be in: new or existing")
	},
	Examples: []Example{
		{Args: "init --dry-run", What: "see everything init would write, and write nothing"},
		{Args: "init", What: "make the vault of this project"},
		{Args: "init --mode existing --json", What: "a project with a history, and the answer is the JSON envelope"},
	},
	Data: initData{},
	Run:  initProject,
}

// initProject is init (04 §3.1): detect → preview → the repository → the vault, step by step.
func initProject(ctx *Context) error {
	if err := ctx.NoArguments(); err != nil {
		return err
	}
	asserted, _ := ctx.Str("mode")
	if asserted != "" && asserted != vault.ModeNew && asserted != vault.ModeExisting {
		return core.Fail(core.ExitUsage, codeInvalidArgument, "run init",
			"the mode must be "+vault.ModeNew+" or "+vault.ModeExisting+", not "+strconv.Quote(asserted),
			map[string]any{"help": ctx.call.usage + " --help"})
	}
	// 1. The repository, the mode and the default branch.
	dir, err := os.Getwd()
	if err != nil {
		return err
	}
	repo, err := vault.Inspect(dir, nil)
	if err != nil {
		return err
	}
	if repo.Uncommitted() {
		// The engine never commits the files of the owner: the owner commits first.
		return core.Fail(core.ExitHuman, codeUncommittedFiles, "run init",
			"the folder "+repo.Root+" holds files that no commit holds", nil)
	}
	vaultDir := filepath.Join(repo.Root, vault.VaultDirName)
	// The vault lives next to the repository (AR-REQ-0101): --vault is read, and it can only name
	// the folder where init makes the vault.
	if named := ctx.Vault; named != "" {
		if named, err = filepath.Abs(named); err != nil {
			return err
		}
		if !sameVaultTarget(named, vaultDir) {
			return core.Fail(core.ExitUsage, codeInvalidArgument, "run init",
				"init makes the vault in "+vaultDir+", not in "+named, map[string]any{"help": ctx.call.usage + " --help"})
		}
	}
	maker := vault.Maker{Root: repo.Root}
	recorded := state.Initialisation{Steps: map[string]string{}}
	if vault.IsVault(vaultDir) {
		snap, err := session.Snapshot(session.Vault{Dir: vaultDir, ProjectDir: repo.Root})
		if err != nil {
			return err
		}
		// A repeated init keeps the recorded mode and the default branch.
		recorded = state.Initialised(snap)
	}
	mode, branch := repo.Mode(), ""
	if recorded.Done {
		mode, branch = recorded.Mode, recorded.DefaultBranch
	} else {
		if branch, err = repo.DefaultBranch(remoteOf(vaultDir), nil); err != nil {
			return err
		}
	}
	if asserted != "" && asserted != mode {
		return core.Fail(core.ExitUsage, codeOtherMode, "run init", "",
			map[string]any{"expected": asserted, "detected": mode})
	}
	data := initData{Mode: mode, Branch: branch, Vault: vaultDir, Writes: []vault.Change{}, Next: []string{}}
	// 2. The preview — where --dry-run stops, with nothing written, not even the repository.
	if !repo.Exists {
		data.Writes = append(data.Writes, vault.Change{Path: ".git", Action: vault.ActionCreate})
	}
	steps := maker.Steps()
	for _, step := range steps {
		changes, err := step.Preview()
		if err != nil {
			return making(err)
		}
		data.Writes = append(data.Writes, changes...)
	}
	if ctx.Bool("dry-run") {
		data.DryRun = true
		data.Next = []string{brand.Binary() + " init"}
		return ctx.Output(data, renderInit(data, ctx))
	}
	// 3. The repository of the project.
	data.Writes = []vault.Change{}
	if !repo.Exists {
		platform.Fault("init.repository", "before")
		if err := vault.InitRepository(repo.Root, branch, nil); err != nil {
			return err
		}
		platform.Fault("init.repository", "after")
		data.Writes = append(data.Writes, vault.Change{Path: ".git", Action: vault.ActionCreate})
	}
	// 4. The vault, step by step. Every step after the vault exists is recorded.
	var v *opened
	for _, step := range steps {
		platform.Fault("init.step."+step.Name, "before")
		written, err := step.Apply()
		if err != nil {
			return making(err)
		}
		platform.Fault("init.step."+step.Name, "after")
		data.Writes = append(data.Writes, written...)
		if step.Name == vault.StepDirectory {
			continue // the vault does not exist yet
		}
		if v == nil {
			if !ctx.sessionFlag {
				ctx.Session = ""
			}
			if v, err = ctx.openAt(vaultDir); err != nil {
				return err
			}
		}
		var event eventlog.Event
		switch {
		case step.Name == vault.StepRepository && !recorded.Done:
			event = eventlog.Event{Type: "vault.initialised", Key: "vault.initialised",
				Data: map[string]any{"mode": mode, "default_branch": branch}}
		case step.Name == vault.StepRepository:
			continue // the vault is recorded already
		default:
			event = eventlog.Event{Type: "init.step.completed", Key: "init.step.completed:" + step.Name,
				Subject: map[string]any{"step": step.Name}, Data: map[string]any{"step": step.Name}}
		}
		if err := v.change(func(_ state.Snapshot, store *eventlog.Store) error {
			_, err := v.record(store, event)
			return err
		}); err != nil {
			return err
		}
	}
	data.Changed = len(data.Writes) > 0
	data.Next = []string{brand.Binary() + " status", brand.Binary() + " session start --tool <tool> --model <model> --role implementer"}
	// The vault is committed after the command — with what an interrupted earlier run left
	// uncommitted, should there be any.
	ctx.Changed("in " + repo.Root)
	return ctx.Output(data, renderInit(data, ctx))
}

// remoteOf names the remote whose HEAD points at the default branch: the one the configuration
// of the vault names; none readable, origin.
func remoteOf(vaultDir string) string {
	if cfg, err := config.Load(filepath.Join(vaultDir, "config.yaml")); err == nil && cfg.Git.Remote != "" {
		return cfg.Git.Remote
	}
	return "origin"
}

// renderInit is init for a person. Quiet, it prints the paths it wrote — or would write — and
// nothing else.
func renderInit(data initData, ctx *Context) func(io.Writer) error {
	return func(w io.Writer) error {
		if ctx.Quiet {
			for _, c := range data.Writes {
				if _, err := fmt.Fprintln(w, c.Path); err != nil {
					return err
				}
			}
			return nil
		}
		title := brand.DisplayName() + " · init"
		if data.DryRun {
			title += " · dry run: nothing is written"
		}
		if _, err := fmt.Fprintf(w, "%s\nMode    : %s · default branch %s\nVault   : %s\n", title, data.Mode, data.Branch, data.Vault); err != nil {
			return err
		}
		var err error
		switch {
		case data.DryRun:
			_, err = fmt.Fprintln(w, "Would write:")
		case len(data.Writes) == 0:
			_, err = fmt.Fprintln(w, "No changes")
		default:
			_, err = fmt.Fprintf(w, "Wrote   : %d paths\n", len(data.Writes))
		}
		for _, c := range data.Writes {
			if err != nil {
				break
			}
			note := ""
			switch {
			case c.Path == ".git":
				note = " — the repository, on " + data.Branch
			case c.Action == vault.ActionReplace:
				note = " — the other content is in " + c.Backup
			}
			_, err = fmt.Fprintf(w, "  %-7s %s%s\n", c.Action, c.Path, note)
		}
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(w, "Next    : "+strings.Join(data.Next, " · "))
		return err
	}
}
