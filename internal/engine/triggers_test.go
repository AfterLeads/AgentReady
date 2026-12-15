package engine

import (
	"reflect"
	"testing"

	"github.com/afterleads/agentready/internal/config"
)

func TestAR_AC_10091_HumanTriggersComeFromConfigurationAndEachYieldsAnItem(t *testing.T) {
	if got, want := config.Defaults().Triggers, HumanTriggers; !reflect.DeepEqual(got, want) {
		t.Fatalf("the default triggers are every trigger: %v, want %v", got, want)
	}
	items := []HumanItem{{"", "answer question Q-1"}}
	for _, tr := range HumanTriggers {
		items = append(items, HumanItem{tr, "item for " + tr})
	}
	// Every trigger on: every item, in order.
	if got := HumanItems(HumanTriggers, items); len(got) != len(items) || got[0] != "answer question Q-1" || got[len(got)-1] != "item for environment" {
		t.Fatalf("all triggers: %v", got)
	}
	// Each trigger alone produces exactly its own item, and open questions always show.
	for _, tr := range HumanTriggers {
		got := HumanItems([]string{tr}, items)
		if want := []string{"answer question Q-1", "item for " + tr}; !reflect.DeepEqual(got, want) {
			t.Fatalf("trigger %s alone: %v, want %v", tr, got, want)
		}
	}
	// No triggers: only the questions.
	if got := HumanItems(nil, items); !reflect.DeepEqual(got, []string{"answer question Q-1"}) {
		t.Fatalf("no triggers: %v", got)
	}
	// An unknown trigger is refused by validation.
	c := config.Defaults()
	c.Triggers = []string{"approval", "pager"}
	if err := c.Validate(); err == nil {
		t.Fatal("an unknown trigger is refused")
	}
}
