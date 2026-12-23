package cli

import (
	"flag"
	"strconv"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "adopt import", Args: "<file…>", Summary: "Import the requirement and criteria tables of existing plan documents",
			Help: "Reads Markdown tables from documents a project already has (a PRD, a requirements list, a test plan). A table with an " +
				"identifier column becomes requirements; a table that also has a parent column (requirement, parent, story) becomes " +
				"criteria of those requirements. Each row becomes a draft item whose aliases keep the source identifier, so links and " +
				"conversations that use the old identifiers still resolve. Rows already adopted are skipped, so the command can be " +
				"repeated. Then the loss check runs: every identifier in the documents must be carried by an item or dropped with a " +
				"reason; the report is written to analysis/adoption.md. Identifiers that start with AR- are this tool's own and are " +
				"never imported. Plans written with GitHub Spec Kit (specs/<NNN-feature>/spec.md) and OpenSpec " +
				"(openspec/specs/<capability>/spec.md, and change deltas) are read as their lists: a Spec Kit user story becomes a " +
				"requirement with its acceptance scenarios as criteria, each FR- and SC- item a requirement, with identifiers that " +
				"carry the feature's number (SK003-FR-001); an OpenSpec requirement becomes a requirement with its scenarios as " +
				"criteria (OS-<CAPABILITY>-<n>), and those a change removes are left out. Each [NEEDS CLARIFICATION] is listed, " +
				"to ask the person.",
			Examples: []string{"agentready adopt import docs/requirements.md docs/acceptance.md",
				"agentready adopt import docs/prd.md --ids \"PRD-[0-9]+\" --dry-run --json",
				"agentready adopt import specs/001-sign-in/spec.md openspec/specs/billing/spec.md"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "ids", "", "the pattern of source identifiers (RE2; default: PREFIX-123 style)")
				c.BoolFlag(fs, "dry-run", "show what would be imported and change nothing")
			},
			Run: runAdoptImport},
		&Command{Path: "adopt check", Args: "[file…]", Summary: "Check that no source identifier was lost",
			Help: "Lists every identifier of the source documents (by default those adoption read) with the item that carries it, or its " +
				"reason for being dropped, and compares the counts of requirements and criteria with the vault. Exits 1 while any " +
				"identifier is unmapped and names its file and line. Rewrites analysis/adoption.md.",
			Examples: []string{"agentready adopt check", "agentready adopt check docs/requirements.md --json"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "ids", "", "the pattern of source identifiers (default: the one used at import)")
			},
			Run: runAdoptCheck},
		&Command{Path: "adopt drop", Args: "<ID>", Summary: "Leave a source identifier out on purpose",
			Help: "Records that a source identifier is not adopted, with the reason, for example a requirement the project abandoned. " +
				"The loss check then counts it as dropped, not lost.",
			Examples: []string{"agentready adopt drop PRD-17 --reason \"replaced by PRD-23\"",
				"agentready adopt drop US-4 --reason \"out of scope since 2026\" --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "reason", "", "why it is not adopted (required)")
			},
			Run: runAdoptDrop},
	)
}

func runAdoptImport(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	rep, err := e.AdoptImport(c.Args, c.String("ids"), c.Bool("dry-run"))
	if rep != nil {
		n := 0
		for _, x := range rep.Created {
			if x.Kind == "requirement" {
				n++
			}
		}
		verb := "Imported"
		if rep.DryRun {
			verb = "Would import"
		}
		c.Printf("%s %d requirements and %d criteria\n", verb, n, len(rep.Created)-n)
		for _, x := range rep.Created {
			if x.ID != "" {
				c.Printf("  %s → %s\n", x.Source, x.ID)
			} else {
				c.Printf("  %s (%s)\n", x.Source, x.Kind)
			}
		}
		printAdoption(c, rep)
	}
	return rep, err
}

func runAdoptCheck(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	rep, err := e.AdoptCheck(c.Args, c.String("ids"))
	if rep != nil {
		printAdoption(c, rep)
	}
	return rep, err
}

func runAdoptDrop(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	if len(c.Args) == 0 {
		return nil, core.M("AR-E0709", "{what}", "adopt drop", "{need}", "the source identifier", "{why}", "a drop names one identifier", "{do}", "run 'agentready adopt drop <ID> --reason …'")
	}
	rep, err := e.AdoptDrop(c.Args[0], c.String("reason"))
	if rep != nil {
		c.Printf("Dropped %s\n", c.Args[0])
		printAdoption(c, rep)
	}
	return rep, err
}

func printAdoption(c *Ctx, r *engine.AdoptReport) {
	k := r.Counts
	c.Printf("Source: %d requirements, %d criteria, %d identifiers\n", k.SourceRequirements, k.SourceCriteria, k.SourceIDs)
	c.Printf("Vault:  %d requirements, %d criteria carry them; %d mapped, %d dropped, %d unmapped\n",
		k.Requirements, k.Criteria, k.Mapped, k.Dropped, len(r.Unmapped))
	for _, x := range r.Unmapped {
		c.Printf("  unmapped %s (%s:%s): %s\n", x.ID, x.File, strconv.Itoa(x.Line), x.Why)
	}
	for _, f := range r.Sources {
		if fm := r.Formats[f]; fm != "" && fm != "tables" {
			c.Printf("  %s read as %s\n", f, fm)
		}
	}
	for _, q := range r.Clarifications {
		c.Printf("  open question: %s (ask it with 'agentready interview ask')\n", q)
	}
	for _, x := range r.Removed {
		c.Printf("  removed by the change, left out: %s\n", x)
	}
	if r.Report != "" {
		c.Printf("Report: %s\n", r.Report)
	}
}
