package state

import (
	"testing"

	"github.com/AfterLeads/AgentReady/internal/eventlog"
)

// The events of init fold into the snapshot (03 §6, 04 §3.1): the vault is initialised with its
// mode and the branch `auto` protects at a time, and every step after it that was completed, with
// its time. An initialised event that carries neither — as written before init recorded them —
// still says the vault is initialised.
func TestInitEventsFoldIntoTheInitialisationOfTheVault(t *testing.T) {
	st, s, _ := newFixture(t)
	made, err := st.Append(eventlog.Event{Type: "vault.initialised", Key: "vault.initialised",
		Data: map[string]any{"mode": "new", "default_branch": "trunk"}})
	if err != nil {
		t.Fatal(err)
	}
	snap, err := s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	got := Initialised(snap)
	if !got.Done || got.Mode != "new" || got.DefaultBranch != "trunk" || got.At != made.Ts || got.Steps == nil || len(got.Steps) != 0 {
		t.Fatalf("the vault is initialised in the new mode on trunk, got %+v", got)
	}
	var steps []eventlog.Event
	for _, step := range []string{"exclude", "root-file", "memory"} {
		e, err := st.Append(eventlog.Event{Type: "init.step.completed", Key: "init.step.completed:" + step,
			Subject: map[string]any{"step": step}, Data: map[string]any{"step": step}})
		if err != nil {
			t.Fatal(err)
		}
		steps = append(steps, e)
	}
	snap, err = s.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	got = Initialised(snap)
	want := map[string]string{"exclude": steps[0].Ts, "root-file": steps[1].Ts, "memory": steps[2].Ts}
	if !got.Done || got.Mode != "new" || got.DefaultBranch != "trunk" || got.At != made.Ts {
		t.Fatalf("the steps change nothing of what was recorded first, got %+v", got)
	}
	for step, at := range want {
		if got.Steps[step] != at {
			t.Errorf("the step %s is completed at %s, got %q", step, at, got.Steps[step])
		}
	}
	if len(got.Steps) != len(want) {
		t.Errorf("three steps completed, got %v", got.Steps)
	}
	// Without a mode and a branch the event still says the vault is initialised.
	other, s2, _ := newFixture(t)
	if _, err := other.Append(eventlog.Event{Type: "vault.initialised", Key: "init"}); err != nil {
		t.Fatal(err)
	}
	snap, err = s2.Load(other)
	if err != nil {
		t.Fatal(err)
	}
	if snap.Data["initialised"] != true {
		t.Fatalf("the initialised reducer must set the flag, got %v", snap.Data["initialised"])
	}
	if got := Initialised(snap); !got.Done || got.Mode != "" || got.DefaultBranch != "" || got.Steps == nil {
		t.Fatalf("initialised, with nothing else recorded, got %+v", got)
	}
}
