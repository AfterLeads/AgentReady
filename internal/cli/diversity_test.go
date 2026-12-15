package cli_test

import (
	"strings"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

func TestAR_AC_07101_ModelDiversityWarnsOrRefusesAccordingToItsSetting(t *testing.T) {
	p := newReviewProject(t, "")
	id := p.request(t)
	sameModel := func() *testkit.Runner {
		r := &testkit.Runner{Dir: p.dir, Clock: p.clock}
		res := r.Must(t, "session", "start", "--tool", "t3", "--model", "M", "--role", "reviewer", "--json")
		return p.runner(data(t, res)["session"].(string))
	}

	// A reviewer on another model gets no warning (the implementer ran on "m").
	d := data(t, p.rev.Must(t, "review", "start", id, "--lens", "spec", "--json"))
	if d["warnings"] != nil {
		t.Fatalf("no warning for a different model: %v", d["warnings"])
	}

	// warn (the default): the same model, in any case, starts with a warning.
	res := sameModel().Must(t, "review", "start", id, "--lens", "tests")
	if !strings.Contains(res.Stdout, "Warning  : model diversity:") || !strings.Contains(res.Stdout, "the model of") {
		t.Fatalf("warn names the shared model:\n%s", res.Stdout)
	}

	// require: the same model is refused, and the refusal says what to do.
	cfg := vaultFile(t, p.dir, "config.yaml")
	if !strings.Contains(cfg, "model_diversity: warn") {
		t.Fatalf("the default is warn:\n%s", cfg)
	}
	writeVault(t, p.dir, "config.yaml", strings.Replace(cfg, "model_diversity: warn", "model_diversity: require", 1))
	code, msg := errOf(t, sameModel().Run("review", "start", id, "--lens", "quality", "--json"))
	if code != "AR-E0917" || !strings.Contains(msg, "the model of") {
		t.Fatalf("require refuses the same model: %s %s", code, msg)
	}
}
