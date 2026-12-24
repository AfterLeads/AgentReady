package engine

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/state"
)

// Roles the access matrix always has: someone not signed in, and, when several customers share the product, a
// user of another customer, who must be denied everything.
const (
	RoleLoggedOut   = "logged-out"
	RoleOtherTenant = "other-tenant"
)

// The bar items that only the access matrix can meet under Lazy mode.
var matrixItems = map[string]bool{"PB-ACCESS": true, "PB-TENANT": true}

// CellRow is one cell of the access matrix and how it stands.
type CellRow struct {
	Cell   string `json:"cell"`
	Expect string `json:"expect,omitempty"`
	Test   string `json:"test,omitempty"`
	Found  bool   `json:"found"` // the test's name appears in the code at the work tree's head
}

// MatrixView is the access matrix: every cell, those without an outcome or a test, and tests not found in the code.
type MatrixView struct {
	Roles     []string  `json:"roles"`
	Resources []string  `json:"resources"`
	Actions   []string  `json:"actions"`
	Cells     []CellRow `json:"cells"`
	Undecided []string  `json:"undecided"`
	NotFound  []string  `json:"not_found"`
	Wrong     []string  `json:"wrong"` // cells that break a fixed rule: another customer's user is denied everything
	Complete  bool      `json:"complete"`
}

func cleanNames(xs []string) []string {
	var out []string
	for _, x := range xs {
		for _, p := range strings.Split(x, ",") {
			if p = strings.TrimSpace(p); p != "" && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// ProductionMatrix sets out the access matrix from the product's roles, resources and actions. logged-out is always a
// role, and other-tenant too when several customers share the product. Setting it out again starts every cell anew.
func (e *Engine) ProductionMatrix(roles, resources, actions []string) (*MatrixView, error) {
	roles, resources, actions = cleanNames(roles), cleanNames(resources), cleanNames(actions)
	for name, xs := range map[string][]string{"--roles": roles, "--resources": resources, "--actions": actions} {
		if len(xs) == 0 {
			return nil, core.M("AR-E0002", "{arg}", name, "{cmd}", "production matrix")
		}
		for _, x := range xs {
			if strings.ContainsAny(x, ": ") {
				return nil, core.M("AR-E0005", "{value}", x, "{name}", name, "{reason}", "a name in a cell, without spaces or ':'", "{allowed}", "words joined by '-'")
			}
		}
	}
	all := []string{RoleLoggedOut}
	if pr := e.State.Production; pr != nil && pr.Data["multi_tenant"] {
		all = append(all, RoleOtherTenant)
	}
	for _, r := range roles {
		if !slices.Contains(all, r) {
			all = append(all, r)
		}
	}
	err := e.Mutate("production matrix", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "production.matrix", Data: map[string]any{"roles": all, "resources": resources, "actions": actions,
			"by": e.byWhom()}}); err != nil {
			return err
		}
		t.Commit("production: access matrix of " + core.Count(len(all)*len(resources)*len(actions), "cell"))
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.Matrix(), nil
}

// ProductionCell gives one cell its expected outcome and the test that tries it.
func (e *Engine) ProductionCell(cell, expect, test string) (*MatrixView, error) {
	m := e.State.Production
	if m == nil || m.Matrix == nil {
		return nil, core.M("AR-E0714", "{item}", "the cell", "{n}", "no access matrix is set out", "{why}", "a cell belongs to the matrix")
	}
	v := e.Matrix()
	var cells []string
	for _, c := range v.Cells {
		cells = append(cells, c.Cell)
	}
	if !slices.Contains(cells, cell) {
		return nil, core.M("AR-E0005", "{value}", cell, "{name}", "<cell>", "{reason}", "role:resource:action from the matrix", "{allowed}", strings.Join(firstN(cells, 8), ", "))
	}
	if expect != "allow" && expect != "deny" {
		return nil, core.M("AR-E0005", "{value}", expect, "{name}", "--expect", "{reason}", "the outcome the test checks", "{allowed}", "allow, deny")
	}
	if strings.TrimSpace(test) == "" {
		return nil, core.M("AR-E0002", "{arg}", "--test", "{cmd}", "production cell")
	}
	// The name is searched for as one fixed string: a line break would make it several patterns, any of which counts.
	if strings.IndexFunc(test, unicode.IsControl) >= 0 {
		return nil, core.M("AR-E0005", "{value}", strconv.Quote(test), "{name}", "--test", "{reason}", "the name of one test, on one line", "{allowed}", "a test name without line breaks or control characters")
	}
	err := e.Mutate("production cell", func(t *Tx) error {
		if err := t.Emit(eventlog.Event{Type: "production.cell", Data: map[string]any{"cell": cell, "expect": expect, "test": strings.TrimSpace(test),
			"by": e.byWhom()}}); err != nil {
			return err
		}
		t.Commit("production: access " + cell + " " + expect)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return e.Matrix(), nil
}

func (e *Engine) byWhom() string {
	if s := e.SessionID(); s != "" {
		return s
	}
	return "human"
}

// Matrix returns the access matrix with each cell's state; empty when none is set out. A test counts as found when
// its name appears, as a whole word, in a tracked file at the head of the work tree.
func (e *Engine) Matrix() *MatrixView {
	v := &MatrixView{Roles: []string{}, Resources: []string{}, Actions: []string{}, Cells: []CellRow{}, Undecided: []string{}, NotFound: []string{}, Wrong: []string{}}
	pr := e.State.Production
	if pr == nil || pr.Matrix == nil {
		return v
	}
	m := pr.Matrix
	v.Roles, v.Resources, v.Actions = m.Roles, m.Resources, m.Actions
	found := map[string]bool{}
	for _, r := range m.Roles {
		for _, res := range m.Resources {
			for _, a := range m.Actions {
				id := r + ":" + res + ":" + a
				row := CellRow{Cell: id}
				c := m.Cells[id]
				if c == nil {
					c = &state.AccessCell{}
				}
				row.Expect, row.Test = c.Expect, c.Test
				switch {
				case c.Expect == "" || c.Test == "":
					v.Undecided = append(v.Undecided, id)
				default:
					f, ok := found[c.Test]
					if !ok {
						_, err := e.Work.Run("grep", "-q", "-w", "-F", "-e", c.Test, "HEAD", "--")
						f = err == nil
						found[c.Test] = f
					}
					row.Found = f
					if !f {
						v.NotFound = append(v.NotFound, id+" ("+c.Test+")")
					}
				}
				if r == RoleOtherTenant && c.Expect == "allow" {
					v.Wrong = append(v.Wrong, id)
				}
				v.Cells = append(v.Cells, row)
			}
		}
	}
	v.Complete = len(v.Undecided) == 0 && len(v.NotFound) == 0 && len(v.Wrong) == 0
	return v
}

// matrixEvidence decides whether the access matrix may meet an item of the bar, and the note it adds.
func (e *Engine) matrixEvidence(item string) (string, error) {
	if !matrixItems[item] || !e.lazyOn() {
		return "", nil
	}
	v := e.Matrix()
	why := "under profile lazy the engine approves merges for the person, so access is proved cell by cell: every role, " +
		"logged out included, tried on every resource and action by a named test"
	switch {
	case len(v.Cells) == 0:
		return "", core.M("AR-E0714", "{item}", item, "{n}", "no access matrix is set out", "{why}", why)
	case len(v.Wrong) > 0:
		return "", core.M("AR-E0714", "{item}", item, "{n}", "another customer's user is allowed in "+strings.Join(firstN(v.Wrong, 4), ", "), "{why}", why)
	case len(v.Undecided) > 0:
		return "", core.M("AR-E0714", "{item}", item, "{n}", core.Count(len(v.Undecided), "cell")+" without an outcome or a test: "+strings.Join(firstN(v.Undecided, 4), ", "), "{why}", why)
	case len(v.NotFound) > 0:
		return "", core.M("AR-E0714", "{item}", item, "{n}", "tests not found in the code: "+strings.Join(firstN(v.NotFound, 4), ", "), "{why}", why)
	}
	if item == "PB-TENANT" && !slices.Contains(v.Roles, RoleOtherTenant) {
		return "", core.M("AR-E0714", "{item}", item, "{n}", "the matrix has no "+RoleOtherTenant+" role", "{why}",
			"set the matrix out again after recording that several customers share the product")
	}
	allow := 0
	for _, c := range v.Cells {
		if c.Expect == "allow" {
			allow++
		}
	}
	return "access matrix: " + core.Count(len(v.Cells), "cell") + " (" + itoa(allow) + " allowed, " + itoa(len(v.Cells)-allow) +
		" denied), each tried by a named test found in the code", nil
}
