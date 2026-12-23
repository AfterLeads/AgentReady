package lazy

import (
	"slices"
	"testing"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/detect"
)

func ids(items []BarItem) []string {
	var out []string
	for _, b := range items {
		out = append(out, b.ID)
	}
	return out
}

func TestProductionBarFollowsTheProduct(t *testing.T) {
	shop := ProductionBar([]string{"website", "api"}, Data{Accounts: true, PersonalData: true, Payments: true, Public: true, MultiTenant: true})
	for _, want := range []string{"PB-ACCESS", "PB-TENANT", "PB-AUTH", "PB-SECRETS", "PB-BACKUP", "PB-PAY", "PB-RATE", "PB-DEPLOY", "PB-WEB"} {
		if !slices.Contains(ids(shop), want) {
			t.Errorf("a public multi-tenant shop needs %s; got %v", want, ids(shop))
		}
	}
	lib := ProductionBar([]string{"library"}, Data{})
	if slices.Contains(ids(lib), "PB-ACCESS") || slices.Contains(ids(lib), "PB-DEPLOY") || !slices.Contains(ids(lib), "PB-SEMVER") {
		t.Errorf("a library gets no access or deploy items, and gets the API snapshot: %v", ids(lib))
	}
	for _, b := range append(shop, lib...) {
		if b.Plain == "" || b.Check == "" {
			t.Errorf("%s must say what it means and how it is checked", b.ID)
		}
	}
	// Every item a product can need is in the catalogue under a unique id.
	seen := map[string]bool{}
	for _, b := range bar {
		if seen[b.ID] {
			t.Errorf("duplicate id %s", b.ID)
		}
		seen[b.ID] = true
	}
}

func TestReadinessOnThisRepository(t *testing.T) {
	r := detect.Detect("../..") // AgentReady itself: Go, so detection proposes vet and test gates
	if got := Readiness(r, true, true); len(got) != 0 {
		t.Errorf("AgentReady's own repository should be ready: %v (gates %v)", got, r.Gates)
	}
	if got := Readiness(detect.Result{Gates: []config.Gate{{ID: "files"}}}, false, false); len(got) != 4 {
		t.Errorf("a project with only hygiene checks lacks four things, got %v", got)
	}
}

func TestEarnedAutonomy(t *testing.T) {
	m := Mandate{}
	l := Ledger{Level: Standard}
	if l.AutoTier(m) != T1 {
		t.Fatalf("standard starts at T1")
	}
	for i := 0; i < UpAfter-1; i++ {
		l = l.Record(Accepted)
	}
	if l.Level != Standard {
		t.Fatalf("not yet trusted after %d", UpAfter-1)
	}
	l = l.Record(Accepted)
	if l.Level != Trusted || l.AutoTier(m) != T2 {
		t.Fatalf("trusted after %d clean features: %+v", UpAfter, l)
	}
	if l.Record(TurnedDown).Level != Standard {
		t.Errorf("a turned-down feature drops one level")
	}
	if l.Record(Escaped).AutoTier(m) != T0 {
		t.Errorf("an escaped defect drops to watched")
	}
	if (Ledger{Level: Trusted}).AutoTier(Mandate{AutoTier: T1, CheckpointTier: T1}) != T1 {
		t.Errorf("the mandate caps what trust can reach")
	}
	// T3 is never reachable, however long the streak.
	for i := 0; i < 100; i++ {
		l = l.Record(Accepted)
	}
	if l.AutoTier(m) > T2 {
		t.Errorf("T3 must never run unattended")
	}
}

func TestQuestionsBlockOnlyWhatIsCostlyToChange(t *testing.T) {
	cases := []struct {
		q     Question
		block bool
	}{
		{Question{Topic: TopicCopy, Recommended: "Shorten", Tasks: []string{"T1"}, DuringBuild: true}, false},
		{Question{Topic: TopicVisual, Recommended: "dark mode later", Tasks: []string{"T2"}, DuringBuild: true}, false},
		{Question{Topic: TopicDataModel, Recommended: "one table per tenant", Tasks: []string{"T3"}, DuringBuild: true}, true},
		{Question{Topic: TopicMoney, Recommended: "monthly", Tasks: []string{"T4"}, DuringBuild: true}, true},
		{Question{Topic: TopicBehaviour, Tasks: []string{"T5"}, DuringBuild: true}, true}, // no safe default
		{Question{Topic: TopicCopy, Recommended: "Shorten", Tasks: []string{"T6"}}, true}, // kickoff: always asked
	}
	for _, c := range cases {
		h := Handle(c.q)
		if (len(h.Blocks) > 0) != c.block || h.Default == c.block || h.Why == "" {
			t.Errorf("%s: %+v", c.q.Topic, h)
		}
	}
}

func TestInterviewEndsWhenUnderstoodNotAtACount(t *testing.T) {
	all := func(as []Area) map[Area]bool {
		m := map[Area]bool{}
		for _, a := range as {
			m[a] = true
		}
		return m
	}
	c := Coverage{Project: all(ProjectAreas), Features: map[string]map[Area]bool{"shorten": all(FeatureAreas)}, Rounds: []int{5, 5, 4, 2}}
	if c.Done() {
		t.Errorf("the last round still found questions")
	}
	c.Rounds = append(c.Rounds, 0)
	if !c.Done() {
		t.Errorf("no gap and a quiet round: done, after %d questions", 16)
	}
	delete(c.Features["shorten"], "errors")
	c.Features["stats"] = map[Area]bool{}
	if c.Done() || len(c.Gaps()) != 1+len(FeatureAreas) {
		t.Errorf("open areas keep the interview going: %v", c.Gaps())
	}
}

func TestTrustClimbsSlowerWithOneModel(t *testing.T) {
	l := Ledger{Level: Standard, Up: UpAfterOneModel}
	for i := 0; i < UpAfter; i++ {
		l = l.Record(Accepted)
	}
	if l.Level != Standard {
		t.Fatalf("one model: not trusted after %d", UpAfter)
	}
	for i := UpAfter; i < UpAfterOneModel; i++ {
		l = l.Record(Accepted)
	}
	if l.Level != Trusted {
		t.Fatalf("one model: trusted after %d", UpAfterOneModel)
	}
}
