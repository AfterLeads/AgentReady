package cli

import (
	"flag"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/memory"
)

func entryFlags(fs *flag.FlagSet, c *Ctx, fileHelp string) {
	c.StrFlag(fs, "file", "", fileHelp)
	c.StrFlag(fs, "section", "", "a '## ' section of the file")
	c.StrFlag(fs, "title", "", "the entry's title, one line")
	c.StrFlag(fs, "body", "", "the entry's text")
	c.StrFlag(fs, "conf", "", "confidence: "+strings.Join(memory.Confidences, ", ")+" (required)")
	c.StrFlag(fs, "src", "", "source: code:<path>, user:<ref>, doc:<path>, run:<id>, adr:<id> or session")
	c.ListFlag(fs, "tags", "comma-separated tags")
	c.StrFlag(fs, "key", "", "name of a single-valued fact")
	c.StrFlag(fs, "review", "", "date to revalidate the entry (YYYY-MM-DD)")
	c.StrFlag(fs, "expires", "", "date after which a temporary fact no longer holds (YYYY-MM-DD)")
}

func entryInput(c *Ctx) engine.MemoryInput {
	return engine.MemoryInput{File: c.String("file"), Section: c.String("section"), Title: c.String("title"), Body: c.String("body"),
		Conf: c.String("conf"), Src: c.String("src"), Tags: c.List("tags"), Key: c.String("key"), Review: c.String("review"),
		Expires: c.String("expires")}
}

func init() {
	Register(
		&Command{Path: "memory note", Args: "<text>", Summary: "Put a quick note in the memory inbox",
			Help: "Keeps an observation without deciding yet where it belongs or how sure it is. Notes wait in the inbox " +
				"(state/inbox.jsonl in the vault) until they are promoted to an entry or discarded; 'session end' reports the " +
				"notes still open. Gate runs add flaky-gate notes here too. A secret is refused.",
			Examples: []string{"agentready memory note \"the export test times out when the CI runner is busy\" --tags tests",
				"agentready memory note \"billing uses the EU Stripe account\" --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.ListFlag(fs, "tags", "comma-separated tags") },
			Run:   runMemoryNote},
		&Command{Path: "memory candidates", Summary: "List the inbox notes waiting for triage",
			Help:     "Lists the notes that are neither promoted nor discarded, oldest first, with their tags, session and time.",
			Examples: []string{"agentready memory candidates", "agentready memory candidates --json"},
			Who:      WhoAny,
			Run:      runMemoryCandidates},
		&Command{Path: "memory promote", Args: "<note>", Summary: "File an inbox note as a memory entry",
			Help: "Writes the note as an entry with provenance: by default its text as the body, its first words as the title, its " +
				"tags that the vocabulary knows, and the session and date that took the note. The confidence class is always " +
				"given by whoever promotes it, because that is the judgement promotion adds.",
			Examples: []string{"agentready memory promote NOTE-0003 --file KNOWN-ISSUES.md --conf verified --src run:AR-RUN-0042",
				"agentready memory promote NOTE-0004 --file integrations/stripe.md --title \"EU account\" --conf instruction --src user:standup --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { entryFlags(fs, c, "the memory file (required)") },
			Run:   runMemoryPromote},
		&Command{Path: "memory discard", Args: "<note>", Summary: "Close an inbox note without an entry",
			Help:     "Records why a note is not worth keeping, so the inbox empties and the reason stays in the vault history.",
			Examples: []string{"agentready memory discard NOTE-0002 --reason \"fixed in AR-TASK-0143\"", "agentready memory discard NOTE-0005 --reason duplicate --json"},
			Who:      WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) { c.StrFlag(fs, "reason", "", "why the note is not kept (required)") },
			Run:   runMemoryDiscard},
		&Command{Path: "memory supersede", Args: "<entry>", Summary: "Replace a memory entry and move the old one to the history",
			Help: "Either writes the new fact now (--title, --body, --conf, --src; by default in the old entry's file and section, " +
				"with its key and tags) or names an existing successor with --by. The old entry moves to " +
				"memory/history/superseded-YYYY.md with a line that links its successor, and the vault's history keeps both " +
				"versions. This is how a contradiction between two entries with one key is resolved.",
			Examples: []string{"agentready memory supersede AR-MEM-0042 --title \"Use pnpm 10\" --body \"Upgraded on 2026-12-01.\" --conf verified --src code:package.json",
				"agentready memory supersede AR-MEM-0007 --by AR-MEM-0031 --json"},
			Who: WhoImplementer, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				entryFlags(fs, c, "the successor's file (default: the old entry's)")
				c.StrFlag(fs, "by", "", "an existing entry that replaces it")
			},
			Run: runMemorySupersede},
	)
}

func runMemoryNote(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	n, err := e.MemoryNote(strings.Join(c.Args, " "), c.List("tags"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s added to the memory inbox\n", n.ID)
	return n, nil
}

func runMemoryCandidates(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	ns := e.UntriagedNotes()
	if ns == nil {
		ns = []memory.Note{}
	}
	if len(ns) == 0 {
		c.Printf("The inbox is empty\n")
	}
	for _, n := range ns {
		tags := ""
		if len(n.Tags) > 0 {
			tags = " [" + strings.Join(n.Tags, ", ") + "]"
		}
		c.Printf("%s  %s%s\n    %s, %s\n", n.ID, n.Text, tags, orDash(n.Session), orDash(n.At))
	}
	return map[string]any{"notes": ns}, nil
}

func runMemoryPromote(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	if len(c.Args) == 0 {
		return nil, core.M("AR-E0709", "{what}", "memory promote", "{need}", "the note", "{why}", "promotion files one note", "{do}", "run 'agentready memory candidates' and promote one of them")
	}
	if _, err := c.Need("file"); err != nil {
		return nil, err
	}
	res, err := e.MemoryPromote(engine.PromoteInput{Note: c.Args[0], MemoryInput: entryInput(c)})
	if err != nil {
		return nil, err
	}
	c.Printf("%s promoted to %s in memory/%s\n", res.Note, res.Entry.ID, res.Entry.File)
	if len(res.Dropped) > 0 {
		c.Printf("Tags outside the vocabulary were left out: %s\n", joinList(res.Dropped))
	}
	return res, nil
}

func runMemoryDiscard(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	if len(c.Args) == 0 {
		return nil, core.M("AR-E0709", "{what}", "memory discard", "{need}", "the note", "{why}", "a discard closes one note", "{do}", "run 'agentready memory discard NOTE-… --reason …'")
	}
	n, err := e.MemoryDiscard(c.Args[0], c.String("reason"))
	if err != nil {
		return nil, err
	}
	c.Printf("%s discarded\n", n.ID)
	return n, nil
}

func runMemorySupersede(c *Ctx) (any, error) {
	e, err := mutating(c)
	if err != nil {
		return nil, err
	}
	if len(c.Args) == 0 {
		return nil, core.M("AR-E0709", "{what}", "memory supersede", "{need}", "the entry to replace", "{why}", "supersede replaces one entry", "{do}", "run 'agentready memory supersede AR-MEM-… --by AR-MEM-…'")
	}
	res, err := e.MemorySupersede(c.Args[0], c.String("by"), entryInput(c))
	if err != nil {
		return nil, err
	}
	c.Printf("%s superseded by %s; the old entry is in memory/%s\n", res.Old, res.New, res.History)
	return res, nil
}
