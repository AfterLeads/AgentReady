// Package detect reads a project's files and reports its languages, project types, tools and the gates to propose.
// It never runs project code: every fact comes from file names and file contents.
package detect

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/platform"
)

// Result is what detect found.
type Result struct {
	Languages      []string      `json:"languages"`
	Types          []string      `json:"types"`
	PackageManager string        `json:"package_manager,omitempty"`
	CI             bool          `json:"ci"`
	HookManager    string        `json:"hook_manager,omitempty"`
	AgentConfig    []string      `json:"agent_config"`
	Gates          []config.Gate `json:"gates"`
	Evidence       []string      `json:"evidence"`
	Signatures     []string      `json:"signatures"` // the catalog signatures that matched
	History        *History      `json:"history,omitempty"`
}

type set map[string]bool

func (s set) list() []string {
	out := make([]string, 0, len(s))
	for k := range s {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func exists(root, rel string) bool {
	return platform.Exists(filepath.Join(root, filepath.FromSlash(rel)))
}

// globMatches returns the paths under root, relative and with forward slashes, that pattern matches. Only the pattern
// is a pattern: a project folder whose name holds [, * or ? is matched as it is written.
func globMatches(root, pattern string) []string {
	m, _ := fs.Glob(os.DirFS(root), filepath.ToSlash(pattern))
	return m
}

func glob(root, pattern string) bool { return len(globMatches(root, pattern)) > 0 }

func read(root, rel string) string {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if err != nil || len(b) > 1<<20 {
		return ""
	}
	return string(b)
}

// Detect inspects the project at root with the signature catalog.
func Detect(root string) Result {
	return DetectWith(root, Catalog())
}

// DetectWith inspects the project at root with the given signatures.
func DetectWith(root string, sigs []Signature) Result {
	r := Result{AgentConfig: []string{}, Gates: []config.Gate{}, Evidence: []string{}, Signatures: []string{}}
	langs, types := set{}, set{}
	var matched []Signature
	for _, sg := range sigs {
		ev, ok := sg.match(root)
		if !ok {
			continue
		}
		matched = append(matched, sg)
		r.Signatures = append(r.Signatures, sg.ID)
		f := sg.Facts
		for _, l := range f.Languages {
			langs[l] = true
		}
		for _, t := range f.Types {
			types[t] = true
		}
		if f.PackageManager != "" && r.PackageManager == "" {
			r.PackageManager = f.PackageManager
		}
		if f.CI {
			r.CI = true
		}
		if f.HookManager != "" && r.HookManager == "" {
			r.HookManager = f.HookManager
		}
		if f.AgentConfig {
			r.AgentConfig = append(r.AgentConfig, sg.present(root)...)
		}
		if sg.Kind == "stack" && len(f.Languages) > 0 && !contains(r.Evidence, ev) {
			r.Evidence = append(r.Evidence, ev)
		}
	}
	// Gates come second, once the package manager is known.
	have := map[string]bool{}
	scripts := packageScripts(root)
	for _, sg := range matched {
		for _, gs := range sg.Gates {
			if have[gs.ID] || (gs.Script != "" && !scripts[gs.Script]) {
				continue
			}
			have[gs.ID] = true
			g := gs.Gate
			g.Run = strings.ReplaceAll(g.Run, "{pm}", r.PackageManager)
			if g.Timeout == 0 {
				g.Timeout = 600
			}
			if g.Parser == "" {
				g.Parser = "none"
			}
			if g.Env == nil {
				g.Env = map[string]string{}
			}
			g.Confirm = true
			r.Gates = append(r.Gates, g)
		}
	}
	// The two types decided from the rest (types.yaml explains them).
	if len(langs) > 0 && len(types) == 0 {
		types["library"] = true
	}
	if len(langs) == 0 && len(types) == 0 && glob(root, "*.md") {
		types["documentation"] = true
	}
	r.Languages = langs.list()
	r.Types = types.list()
	return r
}

func packageScripts(root string) map[string]bool {
	out := map[string]bool{}
	var pkg struct {
		Scripts map[string]any `json:"scripts"`
	}
	if json.Unmarshal([]byte(read(root, "package.json")), &pkg) == nil {
		for k := range pkg.Scripts {
			out[k] = true
		}
	}
	return out
}

// Profiles proposes gate profiles from the detected gates: tasks run fast gates, merges run all.
func Profiles(gates []config.Gate) config.GateProfiles {
	p := config.GateProfiles{Task: []string{}, Feature: []string{}, Merge: []string{}, Phase: []string{}, Stop: []string{}}
	for _, g := range gates {
		all := []*[]string{&p.Feature, &p.Merge, &p.Phase}
		for _, l := range all {
			*l = append(*l, g.ID)
		}
		if !contains(g.Tags, "e2e") && !contains(g.Tags, "integration") {
			p.Task = append(p.Task, g.ID)
		}
	}
	return p
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}
