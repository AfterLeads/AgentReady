package cli

import (
	"flag"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/core"
)

func writeHelp(w io.Writer, c *Command, fs *flag.FlagSet) {
	fmt.Fprintf(w, "%s %s %s\n\n%s\n", brand.Binary, c.Path, c.Args, c.Summary)
	if c.Help != "" {
		fmt.Fprintf(w, "\n%s\n", wrap(c.Help, 100))
	}
	var flags []string
	fs.VisitAll(func(f *flag.Flag) {
		name := "--" + f.Name
		if f.DefValue != "" && f.DefValue != "false" {
			name += " (default " + f.DefValue + ")"
		}
		flags = append(flags, fmt.Sprintf("  %-28s %s", name, f.Usage))
	})
	if len(flags) > 0 {
		fmt.Fprintf(w, "\nFlags:\n%s\n", strings.Join(flags, "\n"))
	}
	fmt.Fprintf(w, "\nGlobal flags: --json  --vault <path>  --session <id>  --quiet  --no-color  -v  -h\n")
	if len(c.Examples) > 0 {
		fmt.Fprintf(w, "\nExamples:\n")
		for _, e := range c.Examples {
			fmt.Fprintf(w, "  %s\n", e)
		}
	}
	switch c.Who {
	case WhoHuman:
		fmt.Fprintf(w, "\nHuman only: works only in your own interactive terminal, never from an agent.\n")
	case WhoInternal:
		fmt.Fprintf(w, "\nInternal entry point, called by git hooks and tool adapters.\n")
	}
}

// writeGroupHelp lists the commands of a group, for "agentready review --help".
func writeGroupHelp(w io.Writer, group string, subs []*Command) {
	fmt.Fprintf(w, "%s %s <command>\n\nThe commands of %s (%s help %s <command> for details):\n", brand.Binary, group, group, brand.Binary, group)
	for _, c := range subs {
		marker := ""
		if c.Who == WhoHuman {
			marker = "  [human]"
		}
		fmt.Fprintf(w, "  %-26s %s%s\n", c.Path, c.Summary, marker)
	}
	fmt.Fprintln(w)
}

func wrap(s string, width int) string {
	var out []string
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		line := ""
		for _, wd := range words {
			if line != "" && len(line)+1+len(wd) > width {
				out = append(out, line)
				line = wd
				continue
			}
			if line == "" {
				line = wd
			} else {
				line += " " + wd
			}
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// groups orders the overview of 'help'.
var groups = []struct{ title, prefix string }{
	{"Getting started", "init|version|doctor|status|next|help|explain|detect|env|config|import|ui"},
	{"Sessions and recovery", "session|resume|checkpoint|undo|stop|context"},
	{"Planning", "new|lint|plan|trace|spec|impact|question|assumption|risk|pcr|adopt"},
	{"Features and tasks", "feature|task|step|run|verify|check|evidence|scope|finding|tests"},
	{"Review, approval and merge", "review|approval|approve|deny|resolve|request|merge|overlap|push|pr|phase|release|rollback|worktree|remote"},
	{"Lazy mode", "lazy|mandate|interview|production"},
	{"Memory and kit", "memory|secrets|deps|adapter|mcp|kit"},
	{"Maintenance", "hooks|hook|log|state|migrate|vault|report|uninstall|key|ci"},
}

func init() {
	Register(&Command{
		Path: "help", Args: "[command]", Who: WhoAny,
		Summary:  "List the commands, or explain one",
		Help:     "Without an argument, prints the command tree grouped by purpose. With a command, prints its help.",
		Examples: []string{"agentready help", "agentready help task done"},
		Run: func(c *Ctx) (any, error) {
			if len(c.Args) > 0 {
				if cmd, _ := lookup(c.Args); cmd != nil {
					fs := flag.NewFlagSet(cmd.Path, flag.ContinueOnError)
					sub := &Ctx{vals: map[string]any{}}
					if cmd.Flags != nil {
						cmd.Flags(fs, sub)
					}
					writeHelp(c.Out, cmd, fs)
					return map[string]any{"command": cmd.Path, "summary": cmd.Summary, "examples": cmd.Examples}, nil
				}
				asked := strings.Join(c.Args, " ")
				if group, subs := groupOf(c.Args); len(subs) > 0 {
					writeGroupHelp(c.Out, group, subs)
					if group != asked {
						return nil, core.M("AR-E0001", "{cmd}", asked)
					}
					paths := make([]string, 0, len(subs))
					for _, s := range subs {
						paths = append(paths, s.Path)
					}
					return map[string]any{"group": group, "commands": paths}, nil
				}
				return nil, core.M("AR-E0001", "{cmd}", asked)
			}
			type entry struct {
				Path, Summary string
				Who           Who
			}
			var list []entry
			fmt.Fprintf(c.Out, "%s %s — %s\n", brand.Product, brand.Version,
				"a private planning, evidence and approval engine for AI coding agents")
			fmt.Fprintf(c.Out, "\nUsage: %s <command> [flags]   (%s help <command> for details)\n", brand.Binary, brand.Binary)
			used := map[string]bool{}
			for _, g := range groups {
				var lines []string
				for _, cmd := range Commands() {
					if cmd.Hidden || used[cmd.Path] {
						continue
					}
					first := strings.Fields(cmd.Path)[0]
					if !matchAny(first, g.prefix) {
						continue
					}
					used[cmd.Path] = true
					marker := ""
					if cmd.Who == WhoHuman {
						marker = "  [human]"
					}
					lines = append(lines, fmt.Sprintf("  %-26s %s%s", cmd.Path, cmd.Summary, marker))
					list = append(list, entry{cmd.Path, cmd.Summary, cmd.Who})
				}
				if len(lines) > 0 {
					fmt.Fprintf(c.Out, "\n%s:\n%s\n", g.title, strings.Join(lines, "\n"))
				}
			}
			sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
			return map[string]any{"commands": list}, nil
		},
	}, &Command{
		Path: "version", Who: WhoAny,
		Summary:  "Print the version and build facts",
		Help:     "Prints the engine version, the commit it was built from, the Go version and the platform. 'agentready --version' does the same.",
		Examples: []string{"agentready version", "agentready --version", "agentready version --json"},
		Run: func(c *Ctx) (any, error) {
			info := versionInfo()
			fmt.Fprintf(c.Out, "%s %s\n", brand.Binary, info["version"])
			if info["commit"] != "" {
				fmt.Fprintf(c.Out, "commit  %s\n", info["commit"])
			}
			fmt.Fprintf(c.Out, "go      %s\nplatform %s\n", info["go"], info["platform"])
			return info, nil
		},
	})
}

func matchAny(word, alternatives string) bool {
	for _, a := range strings.Split(alternatives, "|") {
		if word == a {
			return true
		}
	}
	return false
}

func versionInfo() map[string]string {
	commit, date := brand.Commit, brand.Date
	if bi, ok := debug.ReadBuildInfo(); ok && commit == "" {
		for _, s := range bi.Settings {
			switch s.Key {
			case "vcs.revision":
				commit = s.Value
			case "vcs.time":
				date = s.Value
			}
		}
	}
	return map[string]string{
		"version": brand.Version, "commit": commit, "date": date,
		"go": runtime.Version(), "platform": runtime.GOOS + "/" + runtime.GOARCH,
	}
}
