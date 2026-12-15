package plan

import (
	"sort"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/items"
)

// Graph is the dependency graph over tasks, features, phases and plans. An edge a → b means a waits for b.
// A phase waits for its own features (it closes when they are merged), so a feature that depends on its own phase
// is a cycle.
type Graph struct {
	s     *items.Set
	Edges map[string][]string
	refs  []items.Diag
}

// NewGraph builds the graph from the items.
func NewGraph(s *items.Set) *Graph {
	g := &Graph{s: s, Edges: map[string][]string{}}
	edge := func(from, to, file, key string) {
		to = s.Resolve(to)
		if !s.Exists(to) {
			g.refs = append(g.refs, items.Diag{Rule: "GRF-REF", Severity: items.Error, File: file, Item: from,
				Message: from + " " + key + " " + to + ", which does not exist"})
			return
		}
		g.Edges[from] = append(g.Edges[from], to)
	}
	for _, id := range sortedKeys(s.Tasks) {
		for _, d := range s.Tasks[id].DependsOn {
			edge(id, d, s.Tasks[id].File, "depends on")
		}
	}
	for _, id := range sortedKeys(s.Features) {
		for _, d := range s.Features[id].DependsOn {
			edge(id, d, s.Features[id].File, "depends on")
		}
	}
	for _, id := range sortedKeys(s.Plans) {
		p := s.Plans[id]
		for _, d := range p.DependsOn {
			edge(id, d, p.File, "depends on")
		}
		for _, ph := range p.Roadmap {
			for _, ep := range ph.Epics {
				for _, f := range ep.Features {
					if s.Features[s.Resolve(f)] != nil {
						g.Edges[ph.Phase] = append(g.Edges[ph.Phase], s.Resolve(f))
					}
				}
			}
		}
	}
	return g
}

// Validate returns missing references and every dependency cycle, naming its members in order.
func (g *Graph) Validate() []items.Diag {
	out := append([]items.Diag(nil), g.refs...)
	const (
		white = iota
		grey
		black
	)
	colour := map[string]int{}
	var stack []string
	seen := map[string]bool{}
	var visit func(n string)
	visit = func(n string) {
		colour[n] = grey
		stack = append(stack, n)
		for _, m := range g.Edges[n] {
			switch colour[m] {
			case white:
				visit(m)
			case grey:
				i := len(stack) - 1
				for i > 0 && stack[i] != m {
					i--
				}
				cycle := append(append([]string(nil), stack[i:]...), m)
				key := canonical(cycle[:len(cycle)-1])
				if !seen[key] {
					seen[key] = true
					out = append(out, items.Diag{Rule: "GRF-CYCLE", Severity: items.Error, File: g.file(cycle[0]), Item: cycle[0],
						Message: "dependency cycle: " + strings.Join(cycle, " → ")})
				}
			}
		}
		stack = stack[:len(stack)-1]
		colour[n] = black
	}
	nodes := sortedKeys(g.Edges)
	for _, n := range nodes {
		if colour[n] == white {
			visit(n)
		}
	}
	return out
}

// canonical names a cycle independently of where it was entered.
func canonical(c []string) string {
	min := 0
	for i := range c {
		if c[i] < c[min] {
			min = i
		}
	}
	return strings.Join(append(append([]string(nil), c[min:]...), c[:min]...), ",")
}

func (g *Graph) file(id string) string {
	switch core.KindOf(id) {
	case core.KindTASK:
		if t := g.s.Tasks[id]; t != nil {
			return t.File
		}
	case core.KindFEAT:
		if f := g.s.Features[id]; f != nil {
			return f.File
		}
	case core.KindPHASE:
		if p := g.s.Plans[g.s.Phases[id]]; p != nil {
			return p.File
		}
	case core.KindPLAN:
		if p := g.s.Plans[id]; p != nil {
			return p.File
		}
	}
	return ""
}

// Reaches reports whether a waits for b, directly or through other nodes.
func (g *Graph) Reaches(a, b string) bool {
	seen := map[string]bool{}
	var walk func(n string) bool
	walk = func(n string) bool {
		if n == b {
			return true
		}
		if seen[n] {
			return false
		}
		seen[n] = true
		for _, m := range g.Edges[n] {
			if walk(m) {
				return true
			}
		}
		return false
	}
	for _, m := range g.Edges[a] {
		if walk(m) {
			return true
		}
	}
	return false
}

// TopoTasks orders the tasks of one feature so that dependencies come first; ties keep identifier order.
func (g *Graph) TopoTasks(tasks []string) []string {
	in := map[string]bool{}
	for _, t := range tasks {
		in[t] = true
	}
	sort.Strings(tasks)
	var out []string
	done := map[string]bool{}
	var place func(t string, depth int)
	place = func(t string, depth int) {
		if done[t] || depth > len(tasks) {
			return
		}
		for _, d := range g.Edges[t] {
			if in[d] {
				place(d, depth+1)
			}
		}
		if !done[t] {
			done[t] = true
			out = append(out, t)
		}
	}
	for _, t := range tasks {
		place(t, 0)
	}
	return out
}
