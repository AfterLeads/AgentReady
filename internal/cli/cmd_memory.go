package cli

import (
	"flag"
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/memory"
)

func init() {
	Register(
		&Command{Path: "memory add", Summary: "Write a memory entry with its provenance and confidence",
			Help: "Memory is plain Markdown under the vault's memory/ folder, readable by any agent or tool without AgentReady. " +
				"An entry gets an identifier (AR-MEM-…), the date, the session and tool that established it, its source and its " +
				"confidence class: verified (checked against code or a command), instruction (the user said so), decision (a " +
				"decision record), assumption or uncertain. Entries are short (memory.budgets.entry_chars); a secret is refused. " +
				"A new components/<name>.md or integrations/<name>.md file is created and listed in memory/INDEX.md.",
			Examples: []string{"agentready memory add --file CONVENTIONS.md --section Code --title \"Use pnpm, never npm\" " +
				"--body \"All package operations use pnpm 9.\" --conf verified --src code:package.json --tags build,deps --key build.package_manager",
				"agentready memory add --file components/billing.md --title \"Invoices are immutable\" --body \"Corrections are credit notes.\" " +
					"--conf instruction --src user:kickoff-2026-11 --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "file", "", "the memory file, e.g. CONVENTIONS.md or components/auth.md (required)")
				c.StrFlag(fs, "section", "", "a '## ' section of the file (default: the end of the file)")
				c.StrFlag(fs, "title", "", "the entry's title, one line (required)")
				c.StrFlag(fs, "body", "", "the entry's text, a few sentences")
				c.StrFlag(fs, "conf", "", "confidence: "+strings.Join(memory.Confidences, ", ")+" (required)")
				c.StrFlag(fs, "src", "", "source: code:<path>, user:<ref>, doc:<path>, run:<id>, adr:<id> or session (required)")
				c.ListFlag(fs, "tags", "comma-separated tags for the loading map and search")
				c.StrFlag(fs, "key", "", "name of a single-valued fact, e.g. build.package_manager")
				c.StrFlag(fs, "review", "", "date to revalidate the entry (YYYY-MM-DD)")
				c.StrFlag(fs, "expires", "", "date after which a temporary fact no longer holds (YYYY-MM-DD)")
			},
			Run: runMemoryAdd},
		&Command{Path: "memory list", Summary: "List memory entries",
			Help:     "Lists the entries of every memory file, or of one, with their confidence and source. Filters combine.",
			Examples: []string{"agentready memory list", "agentready memory list --file CONVENTIONS.md --conf verified --json"},
			Who:      WhoAny,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "file", "", "only this file")
				c.StrFlag(fs, "tag", "", "only entries with this tag")
				c.StrFlag(fs, "conf", "", "only entries with this confidence class")
			},
			Run: runMemoryList},
		&Command{Path: "memory lint", Summary: "Check memory entries and the index",
			Help: "Checks every entry's heading and metadata line, unique identifiers, provenance (src, at, by) and confidence class; " +
				"that memory/INDEX.md lists every memory file and holds the loading map; contradictions (two live entries with one key " +
				"and different text), duplicate titles, paths and identifiers that no longer exist or are deprecated, broken links, " +
				"tags outside the vocabulary, and the budgets (lines per file, characters per entry, lines of the index). Exits 1 with " +
				"the list of problems. Entries due for review or expired are listed without failing.",
			Examples: []string{"agentready memory lint", "agentready memory lint --json"},
			Who:      WhoAny,
			Run:      runMemoryLint},
		&Command{Path: "memory stats", Summary: "Show the size of the memory against its budgets",
			Help: "Lists every memory file with its lines, its entries and its limit (memory.budgets.file_lines, index_lines), the " +
				"entries per confidence class, the files over budget and the number of entries due for review or expired.",
			Examples: []string{"agentready memory stats", "agentready memory stats --json"},
			Who:      WhoAny,
			Run:      runMemoryStats},
		&Command{Path: "memory seed", Summary: "Seed memory with verified facts about an existing project",
			Help: "Writes verified entries that cite the project's own paths: the languages and project type to PROJECT.md, the " +
				"package manager, the checks and the commit style to CONVENTIONS.md, and one components/<name>.md file per " +
				"existing or partial inventory capability whose evidence paths exist. Facts already in memory (by key) are " +
				"skipped, so seeding can be repeated after the inventory grows.",
			Examples: []string{"agentready memory seed --dry-run", "agentready memory seed --json"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.BoolFlag(fs, "dry-run", "show the entries and write nothing")
			},
			Run: runMemorySeed},
	)
}

func runMemoryAdd(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	file, err := c.Need("file")
	if err != nil {
		return nil, err
	}
	ent, err := e.MemoryAdd(engine.MemoryInput{File: file, Section: c.String("section"), Title: c.String("title"),
		Body: c.String("body"), Conf: c.String("conf"), Src: c.String("src"), Tags: c.List("tags"), Key: c.String("key"),
		Review: c.String("review"), Expires: c.String("expires")})
	if err != nil {
		return nil, err
	}
	c.Printf("%s added to memory/%s (%s, %s)\n", ent.ID, ent.File, ent.Conf, ent.Src)
	return ent, nil
}

func runMemoryList(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	es, err := e.MemoryList(engine.MemoryFilter{File: c.String("file"), Tag: c.String("tag"), Conf: c.String("conf")})
	if err != nil {
		return nil, err
	}
	if len(es) == 0 {
		c.Printf("No entries\n")
	}
	file := ""
	for _, x := range es {
		if x.File != file {
			file = x.File
			c.Printf("%s\n", file)
		}
		c.Printf("  %s  %-11s %s  (%s)\n", x.ID, x.Conf, x.Title, x.Src)
	}
	return map[string]any{"entries": es}, nil
}

func runMemoryLint(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	rep, err := e.MemoryLint()
	if rep != nil {
		for _, p := range rep.Problems {
			id := ""
			if p.ID != "" {
				id = " " + p.ID
			}
			c.Printf("memory/%s:%d %s%s: %s\n", p.File, p.Line, p.Rule, id, p.Msg)
		}
		for _, p := range rep.Due {
			c.Printf("memory/%s:%d %s %s: %s\n", p.File, p.Line, p.Rule, p.ID, p.Msg)
		}
		c.Printf("%s, %s, %s, %d due\n", core.Count(rep.Files, "file"), core.Count(rep.Entries, "entry"), core.Count(len(rep.Problems), "problem"), len(rep.Due))
	}
	return rep, err
}

func runMemorySeed(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	rep, err := e.MemorySeed(c.Bool("dry-run"))
	if err != nil {
		return nil, err
	}
	verb := "Added"
	if rep.DryRun {
		verb = "Would add"
	}
	c.Printf("%s %d verified entries\n", verb, len(rep.Added))
	for _, x := range rep.Added {
		c.Printf("  memory/%s: %s (%s)\n", x.File, x.Title, x.Src)
	}
	for _, s := range rep.Skipped {
		c.Printf("  skipped %s\n", s)
	}
	return rep, nil
}

func runMemoryStats(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	st, err := e.MemoryStats()
	if err != nil {
		return nil, err
	}
	for _, f := range st.Files {
		limit := ""
		if f.Limit > 0 {
			limit = " / " + strconv.Itoa(f.Limit)
		}
		c.Printf("  %-32s %4d lines%s  %3d entries\n", f.File, f.Lines, limit, f.Entries)
	}
	var conf []string
	for _, k := range memory.Confidences {
		if n := st.ByConf[k]; n > 0 {
			conf = append(conf, k+" "+strconv.Itoa(n))
		}
	}
	c.Printf("%s in %s (%s); %d due\n", core.Count(st.Entries, "entry"), core.Count(st.Lines, "line"), joinList(conf), st.Due)
	if len(st.Over) > 0 {
		c.Printf("Over budget: %s; consolidate them ('agentready memory lint' says how)\n", joinList(st.Over))
	}
	return st, nil
}
