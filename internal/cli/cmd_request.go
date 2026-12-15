package cli

import (
	"flag"
	"strings"

	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/request"
)

func init() {
	filing := func(kind, args, summary, help string, examples []string, who Who) *Command {
		return &Command{Path: "request " + kind, Args: args, Summary: summary, Help: help + " It executes nothing: the human " +
			"decides in their own terminal ('agentready approve <RQ>' or 'agentready deny <RQ>'), and an approved request is " +
			"used exactly once.", Examples: examples, Who: who, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "reason", "", "why the action is needed (required)")
				c.StrFlag(fs, "task", "", "the task it serves (default: the one this session holds)")
			},
			Run: func(c *Ctx) (any, error) { return runRequestFile(c, kind) }}
	}
	Register(
		&Command{Path: "request", Args: "<kind>", Summary: "Ask the human for an action the agent may not take alone",
			Help: "Kinds: " + request.KindList() + ". Each prints a card with the exact effect, the exact command, the risk and the " +
				"reason; nothing runs before the human approves. See 'agentready request <kind> --help'.",
			Examples: []string{"agentready request delete-file old/report.csv --reason \"replaced by reports/\"", "agentready request list"},
			Who:      WhoAny,
			Run:      runRequestUnknown},
		filing(request.DeleteFile, "<path>…", "Ask to delete files",
			"Records each path with its content hash and whether git tracks it. After approval, 'request run' stages a tracked "+
				"path for deletion (git rm), which your next commit with the task trailer uses up, and moves an untracked path "+
				"into the vault's state/backups/, which uses the request up at once.",
			[]string{"agentready request delete-file docs/old.md --reason \"superseded by docs/new.md\"", "agentready request delete-file tmp/a.log tmp/b.log --reason \"stale logs\" --json"}, WhoBoth),
		filing(request.DeleteBranch, "<branch>", "Ask to delete a branch",
			"Records the branch and its tip. After approval, 'request run' keeps the tip as the tag archive/<branch> and deletes "+
				"the branch behind a one-time token. A protected branch cannot be requested.",
			[]string{"agentready request delete-branch feat/spike --reason \"the spike is merged\"", "agentready request delete-branch old/try --reason \"abandoned\" --json"}, WhoBoth),
		filing(request.DeleteTag, "<tag>", "Ask to delete a tag",
			"Records the tag's name, target and message. After approval, 'request run' deletes the tag behind a one-time token; "+
				"the request keeps what is needed to recreate it.",
			[]string{"agentready request delete-tag v0.0.1-rc --reason \"wrong commit\"", "agentready request delete-tag tmp --reason \"test tag\" --json"}, WhoBoth),
		filing(request.Command, "-- <command…>", "Ask to run a command",
			"Records the exact argument vector and directory. After approval, 'request run' runs it once, unchanged and without a "+
				"shell, and records it like 'agentready run'.",
			[]string{"agentready request command --reason \"reset the test database\" -- make db-reset", "agentready request command --reason \"publish the docs\" -- npm run docs:publish"}, WhoBoth),
		filing(request.Policy, "", "Ask to make a weaker config.yaml the approved policy",
			"config.yaml is checked against the approved policy at every changing command: a stricter policy is adopted at once, "+
				"a weaker one refuses every changing command (exit 1) until the human approves this request. The card lists "+
				"every weakening. It is decided only in a terminal and becomes the policy at the next changing command.",
			[]string{"agentready request policy --reason \"the coverage floor blocks generated code\"", "agentready request policy --reason \"allow npm installs\" --json"}, WhoAny),
		waiverCommand(filing(request.Waiver, "", "Ask to skip one gate once, for a task or a feature at its head",
			"Names one gate (--gate) and one task (--task, default the one this session holds) or one feature (--feature), bound "+
				"to the branch head now. After approval the next 'task done' of that task, or 'feature verify' of that feature, "+
				"runs without that gate and records the waiver in its run; 'task done' or the merge that relies on the run uses "+
				"the waiver up. A new commit voids it.",
			[]string{"agentready request waiver --gate lint --task AR-TASK-0042 --reason \"the linter crashes on generated code\"", "agentready request waiver --gate e2e --feature AR-FEAT-0007 --reason \"the staging browser farm is down\" --json"}, WhoImplementer)),
		scopeCmd(filing(request.Scope, "<pattern>…", "Ask to add paths to a feature's scope",
			"Names path patterns relative to the project root (such as src/report/** or docs/report.md) and the feature "+
				"(--feature, default the feature of the task this session holds). After approval the patterns count as inside "+
				"that feature's scope for the guard and for the pre-commit hook until the feature is merged; nothing has to be run.",
			[]string{"agentready request scope 'src/report/**' --reason \"the export needs a new report module\"", "agentready request scope docs/report.md --feature AR-FEAT-0007 --reason \"document the report\" --json"}, WhoImplementer)),
		dependencyCommand(filing(request.Dependency, "", "Ask to add or change a dependency",
			"Names one dependency (--name, --version and --licence, which must be on deps.licences) or the exact content of one "+
				"manifest or lockfile (--file), for a lock refresh or a manifest AgentReady cannot read. After approval the "+
				"pre-commit hook accepts commits that add that dependency at that version, or that stage exactly that content; "+
				"a name in deps.preapproved needs no request.",
			[]string{"agentready request dependency --name github.com/google/uuid --version v1.6.0 --licence BSD-3-Clause --reason \"stable ids for exports\"", "agentready request dependency --file package-lock.json --licence MIT --reason \"npm audit fix updated the lockfile\" --json"}, WhoBoth)),
		&Command{Path: "request list", Summary: "List the requests with the status that holds now",
			Help:     "Every request with its kind, target and the status that holds now: pending, approved, denied, expired, invalidated, cancelled or consumed.",
			Examples: []string{"agentready request list", "agentready request list --status approved --json"},
			Who:      WhoAny,
			Flags:    func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "status", "", "only requests with this status") },
			Run:      runRequestList},
		&Command{Path: "request show", Args: "<request>", Summary: "Show a request and its card",
			Help:     "The card, the status that holds now, the decision and what 'request run' did.",
			Examples: []string{"agentready request show AR-RQ-0001", "agentready request show AR-RQ-0002 --json"},
			Who:      WhoAny,
			Run:      runRequestShow},
		&Command{Path: "request run", Args: "<request>", Summary: "Carry out an approved request, once",
			Help: "Checks that the repository still matches what was approved (the file's content, the ref's position), then carries " +
				"the request out exactly once. Exit 5 while it is pending, 1 when it is denied, expired, cancelled or already used, " +
				"7 when the repository no longer matches.",
			Examples: []string{"agentready request run AR-RQ-0001", "agentready request run AR-RQ-0002 --json"},
			Who:      WhoImplementer, Mutates: true,
			Run: runRequestRun},
		&Command{Path: "request cancel", Args: "<request>", Summary: "Withdraw a request that has not run",
			Help:     "A pending or approved request that has not run is cancelled and can no longer be used.",
			Examples: []string{"agentready request cancel AR-RQ-0001", "agentready request cancel AR-RQ-0001 --note \"no longer needed\""},
			Who:      WhoBoth, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "note", "", "why") },
			Run:   runRequestCancel},
	)
}

func runRequestUnknown(c *Ctx) (any, error) {
	kind, err := c.Arg(0, "<kind>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	_, err = e.FileRequest(engine.RequestOptions{Kind: kind}) // reports a kind that comes later, or an unknown one
	return nil, err
}

func runRequestFile(c *Ctx, kind string) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	o := engine.RequestOptions{Kind: kind, Reason: c.String("reason"), Task: c.String("task")}
	switch kind {
	case request.DeleteFile:
		o.Paths = c.Args
	case request.DeleteBranch, request.DeleteTag:
		if len(c.Args) > 0 {
			o.Name = c.Args[0]
		}
	case request.Command:
		o.Argv = c.Args
	case request.Waiver:
		o.Gate, o.Feature = c.String("gate"), c.String("feature")
	case request.Scope:
		o.Paths, o.Feature = c.Args, c.String("feature")
	case request.Dependency:
		o.Dep = engine.DependencyOptions{Name: c.String("name"), Version: c.String("version"), Licence: c.String("licence"), File: c.String("file")}
	}
	v, err := e.FileRequest(o)
	if err != nil {
		return nil, err
	}
	c.Printf("%s", v.Card)
	if v.Next != "" {
		c.Printf("\nNext    : %s\n", v.Next)
	}
	return v, nil
}

func runRequestList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	vs, err := e.RequestList(c.String("status"))
	if err != nil {
		return nil, err
	}
	if len(vs) == 0 {
		c.Printf("No requests.\n")
	}
	for _, v := range vs {
		line := v.ID + "  " + v.Request.Kind + "  " + requestTarget(v) + "  " + v.Effective
		if v.Problem != "" {
			line += "  (" + v.Problem + ")"
		}
		c.Printf("%s\n", line)
	}
	return vs, nil
}

func requestTarget(v *engine.ApprovalView) string {
	q := v.Request
	switch {
	case len(q.Files) > 0:
		paths := make([]string, len(q.Files))
		for i, f := range q.Files {
			paths[i] = f.Path
		}
		return strings.Join(paths, ",")
	case q.Ref != "":
		return strings.TrimPrefix(strings.TrimPrefix(q.Ref, "refs/heads/"), "refs/tags/")
	case len(q.Argv) > 0:
		return q.Exact
	}
	return q.Policy
}

func runRequestShow(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<request>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.ApprovalShow(id)
	if err != nil {
		return nil, err
	}
	c.Printf("%s", v.Card)
	c.Printf("\nStatus  : %s", v.Effective)
	if v.Problem != "" {
		c.Printf(" — %s", v.Problem)
	}
	c.Printf("\n")
	if v.Request != nil && v.Request.Outcome != "" {
		c.Printf("Done    : %s (%s)\n", v.Request.Outcome, v.Request.RanAt)
	}
	return v, nil
}

func runRequestRun(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<request>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	stdout, stderr := c.IO.Stdout, c.IO.Stderr
	if c.G.JSON {
		stdout, stderr = nil, nil
	}
	res, err := e.RequestRun(id, c.IO.Stdin, stdout, stderr)
	if err != nil {
		return nil, err
	}
	c.Printf("%s %s: %s\n", res.ID, res.Status, res.Outcome)
	if res.Next != "" {
		c.Printf("Next: %s\n", res.Next)
	}
	if res.Run != nil && res.Run.ExitCode != 0 {
		c.ExitCode = res.Run.ExitCode
		if res.Run.ExitCode < 0 {
			c.ExitCode = 124
		}
	}
	return res, nil
}

func runRequestCancel(c *Ctx) (any, error) {
	id, err := c.Arg(0, "<request>")
	if err != nil {
		return nil, err
	}
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	v, err := e.RequestCancel(id, c.String("note"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s cancelled.\n", v.ID)
	return v, nil
}

// waiverCommand adds the waiver's own flags to the common filing flags.
func waiverCommand(c *Command) *Command {
	common := c.Flags
	c.Flags = func(fs *flag.FlagSet, ctx *Ctx) {
		common(fs, ctx)
		ctx.StrFlag(fs, "gate", "", "the gate to skip (required)")
		ctx.StrFlag(fs, "feature", "", "the feature whose verify skips the gate, instead of a task")
	}
	return c
}

// scopeAlias is 'scope request', the name the guard's advice and the plan use for 'request scope'.
func scopeAlias(c *Command) *Command {
	alias := *c
	alias.Path = "scope request"
	alias.Summary = "Ask to add paths to a feature's scope (the same as 'request scope')"
	alias.Examples = []string{"agentready scope request 'src/report/**' --reason \"the export needs a new report module\"", "agentready scope request docs/report.md --feature AR-FEAT-0007 --reason \"document the report\""}
	return &alias
}

// scopeCmd adds the --feature flag and registers the 'scope request' alias beside it.
func scopeCmd(c *Command) *Command {
	c = scopeCommand(c)
	c.Help = strings.Replace(c.Help, "and an approved request is used exactly once.", "and an approved scope request stays in force until the feature is merged.", 1)
	Register(scopeAlias(c))
	return c
}

func scopeCommand(c *Command) *Command {
	common := c.Flags
	c.Flags = func(fs *flag.FlagSet, ctx *Ctx) {
		common(fs, ctx)
		ctx.StrFlag(fs, "feature", "", "the feature whose scope grows (default: the feature of the task)")
	}
	return c
}

// dependencyCommand adds the dependency's own flags; an approved dependency record never runs out.
func dependencyCommand(c *Command) *Command {
	common := c.Flags
	c.Help = strings.Replace(c.Help, "and an approved request is used exactly once.", "and an approved dependency record stays valid for that version or that content.", 1)
	c.Flags = func(fs *flag.FlagSet, ctx *Ctx) {
		common(fs, ctx)
		ctx.StrFlag(fs, "name", "", "the dependency's name as the manifest writes it")
		ctx.StrFlag(fs, "version", "", "the version or range as the manifest writes it")
		ctx.StrFlag(fs, "licence", "", "its SPDX licence, which must be on deps.licences")
		ctx.StrFlag(fs, "file", "", "a manifest or lockfile whose exact current content is accepted, instead of --name and --version")
	}
	return c
}
