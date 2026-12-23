package cli

import (
	"flag"
	"strings"

	"github.com/afterleads/agentready/internal/engine"
)

func init() {
	Register(
		&Command{Path: "production matrix", Summary: "Set out or show the access matrix: who may do what to which resource",
			Help: "With --roles, --resources and --actions (comma lists) it sets out the matrix; logged-out is always a role, " +
				"and other-tenant too once the interview recorded that several customers share the product. Every cell " +
				"role:resource:action then needs its outcome and a named test ('production cell'). Under profile lazy the " +
				"access and tenant items of the production bar are met only by a complete matrix whose tests appear in the " +
				"code, and another customer's user must be denied every cell. Without flags it shows the matrix. Setting it " +
				"out again starts every cell anew.",
			Examples: []string{"agentready production matrix --roles admin,member --resources invoice,profile --actions read,change",
				"agentready production matrix --json"},
			Who: WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "roles", "", "the roles, comma separated")
				c.StrFlag(fs, "resources", "", "the resources, comma separated")
				c.StrFlag(fs, "actions", "", "the actions, comma separated")
			},
			Run: runProductionMatrix},
		&Command{Path: "production cell", Args: "<role:resource:action>", Summary: "Give a cell of the access matrix its outcome and its test",
			Help: "--expect allow or deny, and --test the name of the test that tries it; the name must appear in the code " +
				"for the cell to count.",
			Examples: []string{"agentready production cell member:invoice:change --expect deny --test TestMemberCannotChangeAnInvoice",
				"agentready production cell logged-out:profile:read --expect deny --test test_profile_needs_sign_in"},
			Who: WhoAny, Mutates: true,
			Flags: func(fs *flag.FlagSet, c *Ctx) {
				c.StrFlag(fs, "expect", "", "allow or deny")
				c.StrFlag(fs, "test", "", "the name of the test that tries it")
			},
			Run: runProductionCell},
	)
}

func runProductionMatrix(c *Ctx) (any, error) {
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	var v *engine.MatrixView
	if c.String("roles")+c.String("resources")+c.String("actions") == "" {
		v = e.Matrix()
	} else if v, err = e.ProductionMatrix([]string{c.String("roles")}, []string{c.String("resources")}, []string{c.String("actions")}); err != nil {
		return nil, err
	}
	printMatrix(c, v)
	return v, nil
}

func runProductionCell(c *Ctx) (any, error) {
	cell, err := c.Arg(0, "<role:resource:action>")
	if err != nil {
		return nil, err
	}
	e, err := c.Engine()
	if err != nil {
		return nil, err
	}
	v, err := e.ProductionCell(cell, c.String("expect"), c.String("test"))
	if err != nil {
		return nil, err
	}
	printMatrix(c, v)
	return v, nil
}

func printMatrix(c *Ctx, v *engine.MatrixView) {
	if len(v.Cells) == 0 {
		c.Printf("No access matrix is set out yet ('agentready production matrix --roles … --resources … --actions …').\n")
		return
	}
	state := "complete"
	if !v.Complete {
		state = "not complete"
	}
	c.Printf("Access matrix: %d cells, %s\n  roles: %s\n  resources: %s\n  actions: %s\n", len(v.Cells), state,
		strings.Join(v.Roles, ", "), strings.Join(v.Resources, ", "), strings.Join(v.Actions, ", "))
	for _, w := range v.Wrong {
		c.Printf("  wrong: %s is allowed to another customer's user\n", w)
	}
	for _, n := range v.NotFound {
		c.Printf("  test not found in the code: %s\n", n)
	}
	if n := len(v.Undecided); n > 0 {
		shown := v.Undecided
		if n > 6 {
			shown = shown[:6]
		}
		c.Printf("  %d cells without an outcome or a test: %s", n, strings.Join(shown, ", "))
		if n > 6 {
			c.Printf(", …")
		}
		c.Printf("\n")
	}
}
