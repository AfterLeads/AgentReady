package items_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/items"
)

func TestEditsKeepCommentsAndLayout(t *testing.T) {
	plan := "# the plan\nid: AR-PLAN-0001 # inline\nroadmap:\n  - phase: AR-PHASE-0001\n    title: One\n    exit_criteria: [\"x\"]\n    epics:\n      - {epic: AR-EPIC-0001, title: E, features: []}\n"
	out, err := items.AddFeature([]byte(plan), "AR-EPIC-0001", "AR-FEAT-0001")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(out), "# the plan") || !strings.Contains(string(out), "# inline") || !strings.Contains(string(out), "features: [AR-FEAT-0001]") {
		t.Fatalf("comments or layout lost:\n%s", out)
	}
	if _, err := items.AddFeature(out, "AR-EPIC-0009", "AR-FEAT-0002"); !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("missing epic: %v", err)
	}
	out, err = items.AddPhase(out, items.Phase{Phase: "AR-PHASE-0002", Title: "Two: more", ExitCriteria: []string{"y"}})
	if err != nil {
		t.Fatal(err)
	}
	out, err = items.AddEpic(out, "AR-PHASE-0002", items.Epic{Epic: "AR-EPIC-0002", Title: "123"})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`title: "Two: more"`, `- "y"`, `{epic: AR-EPIC-0002, title: "123", features: []}`} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("missing %q:\n%s", want, out)
		}
	}
	if _, err := items.AddEpic(out, "AR-PHASE-0009", items.Epic{Epic: "AR-EPIC-0003"}); !errors.Is(err, items.ErrNotFound) {
		t.Fatal("missing phase")
	}
	if _, err := items.AddPhase([]byte("a: [b"), items.Phase{}); err == nil {
		t.Fatal("broken YAML must be refused")
	}

	reg, err := items.AppendEntry(nil, items.Risk{ID: "AR-RISK-0001", Description: "d", Status: "open"})
	if err != nil {
		t.Fatal(err)
	}
	reg = append([]byte("# risks\n"), reg...)
	reg, err = items.UpdateEntry(reg, "AR-RISK-0001", map[string]any{"status": "closed", "tags": []string{"a"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(reg), "# risks") || !strings.Contains(string(reg), "status: closed") {
		t.Fatalf("register edit:\n%s", reg)
	}
	if _, err := items.UpdateEntry(reg, "AR-RISK-0002", map[string]any{"status": "x"}); !errors.Is(err, items.ErrNotFound) {
		t.Fatal("missing entry")
	}
	if _, err := items.AppendEntry([]byte("a: b\n"), items.Risk{}); err == nil {
		t.Fatal("a register that is not a list must be refused")
	}
}
