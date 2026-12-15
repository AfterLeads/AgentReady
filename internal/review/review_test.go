package review_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/review"
)

func lenses(rs []review.Reason) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Lens)
	}
	return strings.Join(out, ",")
}

func TestAR_AC_07021_RequiredLensesFollowFromTheDeclarationAndTheDiff(t *testing.T) {
	base := review.Selection{Defaults: []string{"spec", "tests"}, SecurityGlobs: []string{"**/auth/**", "**/*secret*"}}
	cases := []struct {
		name string
		mod  func(s *review.Selection)
		want string
	}{
		{"defaults only", func(s *review.Selection) { s.Files = []string{"internal/ui/button.go"} }, "spec,tests"},
		{"declared by the feature", func(s *review.Selection) { s.Declared = []string{"performance"} }, "spec,tests,performance"},
		{"a manifest change adds dependencies", func(s *review.Selection) { s.Files = []string{"web/package-lock.json"} }, "spec,tests,dependencies"},
		{"requirements files and project files are manifests", func(s *review.Selection) { s.Files = []string{"requirements-dev.txt", "src/App.csproj"} }, "spec,tests,dependencies"},
		{"a security glob adds security", func(s *review.Selection) { s.Files = []string{"internal/auth/token.go"} }, "spec,tests,security"},
		{"medium risk adds security", func(s *review.Selection) { s.Risk = "medium" }, "spec,tests,security"},
		{"low risk adds nothing", func(s *review.Selection) { s.Risk = "low" }, "spec,tests"},
		{"a path of another component adds architecture", func(s *review.Selection) {
			s.Files = []string{"internal/billing/invoice.go", "internal/ui/a.go"}
			s.Components = []string{"internal/ui/**"}
			s.AllComponents = []string{"internal/ui/**", "internal/billing/**"}
		}, "spec,tests,architecture"},
		{"paths inside the feature's components add nothing", func(s *review.Selection) {
			s.Files = []string{"internal/ui/a.go"}
			s.Components = []string{"internal/ui/**"}
			s.AllComponents = []string{"internal/ui/**", "internal/billing/**"}
		}, "spec,tests"},
		{"cited specification types", func(s *review.Selection) { s.SpecTypes = []string{"api", "data", "glossary"} }, "spec,tests,data,api"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := base
			c.mod(&s)
			if got := lenses(review.Required(s)); got != c.want {
				t.Fatalf("got %s want %s", got, c.want)
			}
		})
	}
	rs := review.Required(review.Selection{Files: []string{"go.mod", "internal/auth/a.go"}, SecurityGlobs: []string{"**/auth/**"}})
	if lenses(rs) != "security,dependencies" || rs[1].Why != "go.mod is a dependency manifest" || rs[0].Why != "internal/auth/a.go matches review.security_globs" {
		t.Fatalf("reasons: %v", rs)
	}
}

func TestReviewCatalog(t *testing.T) {
	if err := review.CatalogError(); err != nil {
		t.Fatal(err)
	}
	if len(review.AdversarialQuestions()) != 7 {
		t.Fatalf("adversarial questions: %d", len(review.AdversarialQuestions()))
	}
	if got := strings.Join(review.LensIDs(review.KindPlan), ","); got != "completeness,consistency,feasibility,testability,traceability,risk,simplicity" {
		t.Fatalf("plan lenses: %s", got)
	}
	for _, l := range append(review.FeatureLenses(), review.PlanLenses()...) {
		if l.Title == "" || len(l.Items) == 0 {
			t.Fatalf("lens %s has no title or items", l.ID)
		}
	}
	if !review.Blocking("major", "resolved") || review.Blocking("major", "confirmed") || review.Blocking("minor", "open") {
		t.Fatal("blocking")
	}
	if review.AnswerOK("fine") || !review.AnswerOK("the handler answers 503") {
		t.Fatal("answer length")
	}
}
