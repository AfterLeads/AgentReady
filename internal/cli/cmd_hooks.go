package cli

import (
	"errors"
	"flag"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/approval"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/hooks"
	"github.com/afterleads/agentready/internal/platform"
)

func init() {
	Register(
		&Command{Path: "hooks install", Summary: "Install the git hooks",
			Help: "Writes a small shim for each of " + strings.Join(hooks.Names, ", ") + " into the repository's hooks " +
				"directory. Each shim calls this engine at its absolute path and never searches the PATH. A hook that is " +
				"already there is kept, backed up under state/backups/hooks/ and run first (chained). With husky, lefthook " +
				"or the pre-commit framework, the lines to add to the manager are printed; AgentReady never edits tracked " +
				"files or core.hooksPath. The first installation records the protection base of every protected branch. " +
				"--replace (human channel) retires the existing hooks instead of chaining them and records the bases again.",
			Examples: []string{"agentready hooks install", "agentready hooks install --replace"},
			Who:      WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "replace", "retire the existing hooks instead of chaining them (human channel)")
			},
			Run: runHooksInstall},
		&Command{Path: "hooks status", Summary: "Show whether every git hook is installed and intact",
			Help: "Each hook is ok, missing, modified (not the shim AgentReady wrote) or engine-missing (the engine moved). " +
				"Also shows chained hooks, a core.hooksPath that takes precedence and the hook managers found.",
			Examples: []string{"agentready hooks status", "agentready hooks status --json"},
			Who:      WhoAny,
			Run:      runHooksStatus},
		&Command{Path: "hooks repair", Summary: "Restore missing or changed git hooks",
			Help:     "Rewrites every shim that is missing or changed, with the engine's current path. Protection bases do not move.",
			Examples: []string{"agentready hooks repair", "agentready hooks repair --json"},
			Who:      WhoAny, Mutates: true,
			Run: runHooksRepair},
		&Command{Path: "hook", Args: "<name> [git's arguments…]", Summary: "Run one git hook (called by the shims)",
			Help: "The entry point of the shims: runs the chained hook first, then AgentReady's checks. Blocking hooks exit " +
				"non-zero to refuse; post-commit never blocks.",
			Examples: []string{"agentready hook pre-commit", "agentready hook commit-msg .git/COMMIT_EDITMSG"},
			Who:      WhoInternal, Hidden: true,
			Run: runHook},
	)
}

func printHooks(c *Ctx, st *engine.HooksStatus) {
	c.Printf("hooks directory  %s\nengine           %s\n", st.Dir, st.Engine)
	for _, h := range st.Hooks {
		line := "  " + pad(h.Name, 22) + h.State
		if h.Chained {
			line += "  (chained: runs " + h.Name + hooks.ChainedSuffix + " first)"
		}
		if h.State != "ok" && h.Detail != "" {
			line += "  " + h.Detail
		}
		c.Printf("%s\n", line)
	}
	names := make([]string, 0, len(st.Bases))
	for b := range st.Bases {
		names = append(names, b)
	}
	sort.Strings(names)
	for _, b := range names {
		c.Printf("protection base  %s at %s\n", b, st.Bases[b])
	}
	for _, r := range st.Remotes {
		c.Printf("remote           %s  %s  (%s)\n", approval.Printable(r.Name), approval.Printable(r.URL), r.State)
	}
	for _, w := range st.Warnings {
		c.Warn("AR-W0950", w)
	}
	for _, s := range st.Snippets {
		c.Printf("\n%s\n", s)
	}
	switch {
	case !st.Installed:
		c.Printf("\nNot installed. Next: agentready hooks install\n")
	case !st.Healthy:
		c.Printf("\nNext: agentready hooks repair\n")
	}
}

func pad(s string, n int) string {
	if len(s) >= n {
		return s + " "
	}
	return s + strings.Repeat(" ", n-len(s))
}

func runHooksInstall(c *Ctx) (any, error) {
	var e *engine.Engine
	var err error
	if c.Bool("replace") {
		e, err = human(c, func(*engine.Engine) (string, error) {
			return "Replace the existing git hooks: they are moved to the vault's state/backups/hooks/ and no longer run, " +
				"and the protection base of every protected branch is recorded at its current tip.", nil
		})
	} else {
		e, err = mutating(c)
	}
	if err != nil {
		return nil, err
	}
	st, err := e.HooksInstall(c.Bool("replace"))
	if err != nil {
		return nil, err
	}
	printHooks(c, st)
	return st, nil
}

func runHooksStatus(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	st, err := e.HooksStatus()
	if err != nil {
		return nil, err
	}
	printHooks(c, st)
	return st, nil
}

func runHooksRepair(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	st, err := e.HooksRepair()
	if err != nil {
		return nil, err
	}
	printHooks(c, st)
	return st, nil
}

// runHook is what the shims execute. Blocking hooks fail closed: anything that keeps the check from deciding
// refuses the operation (GR-14).
func runHook(c *Ctx) (any, error) {
	name, err := c.Arg(0, "<name>")
	if err != nil {
		return nil, err
	}
	if !hooks.Known(name) {
		return nil, core.M("AR-E0940", "{kind}", "hook", "{need}", "one of "+strings.Join(hooks.Names, ", "), "{why}", name+" is not a hook AgentReady installs", "{do}", "agentready hooks repair")
	}
	args := c.Args[1:]
	blocking := hooks.Blocking(name)
	fail := func(reason error) (any, error) {
		if !blocking {
			c.Warn("AR-W0951", "the "+name+" hook could not record the commit: "+reason.Error())
			return nil, nil
		}
		var ce *core.Error
		if errors.As(reason, &ce) && ce.Category != core.CatInternal {
			return nil, reason
		}
		return nil, core.M("AR-E0959", "{hook}", name, "{reason}", reason.Error(), "{null}", platform.NullDevice())
	}
	var stdin []byte
	if name == "reference-transaction" || name == "pre-push" {
		if stdin, err = io.ReadAll(c.IO.Stdin); err != nil {
			return fail(core.Internal(err))
		}
	}
	cwd := c.IO.Cwd
	if cwd == "" {
		if cwd, err = platform.Getwd(); err != nil {
			return fail(core.Internal(err))
		}
	}
	prepared := name != "reference-transaction" || (len(args) > 0 && args[0] == "prepared")
	code, path, err := engine.RunChained(cwd, name, args, stdin, c.IO.Stderr, c.IO.Stderr)
	if err != nil {
		return fail(err)
	}
	if code != 0 && blocking && prepared {
		return nil, core.M("AR-E0960", "{hook}", name, "{code}", strconv.Itoa(code), "{path}", path)
	}
	var updates []hooks.RefUpdate
	if name == "reference-transaction" {
		updates = hooks.ParseRefUpdates(stdin)
		if !prepared || !engine.HookTouchesGuardedRefs(updates) {
			return nil, nil // the fast path: nothing a guard looks at
		}
	}
	if c.getenv("AGENTREADY_VAULT") != "" && engine.HasOwnVault(cwd) {
		c.vaultEnvOff = true // AGENTREADY_VAULT given to one git command must not put another vault's rules in place
	}
	e, err := c.Engine()
	if err != nil {
		return fail(err)
	}
	e.InHook = true
	if err := e.HookInRepo(); err != nil {
		return fail(err)
	}
	switch name {
	case "pre-commit":
		err = e.HookPreCommit()
	case "commit-msg":
		file := ""
		if len(args) > 0 {
			file = args[0]
		}
		err = e.HookCommitMsg(file)
	case "pre-merge-commit":
		err = e.HookPreMergeCommit()
	case "reference-transaction":
		err = e.HookRefTx(updates)
	case "pre-push":
		remote := ""
		if len(args) > 0 {
			remote = args[0]
		}
		err = e.HookPrePush(remote, hooks.ParsePush(stdin))
	case "post-commit":
		err = e.HookPostCommit()
	}
	if err == nil {
		return nil, nil
	}
	var ce *core.Error
	if blocking && errors.As(err, &ce) && (ce.Category == core.CatBlocked || ce.Category == core.CatHuman) {
		e.RecordHookBlock(name, err)
	}
	return fail(err)
}
