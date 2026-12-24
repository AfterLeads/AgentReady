package engine

import (
	"testing"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/lazy"
)

// TestStricterTakesTheNarrowerValueOfEachKey: config.yaml can narrow a sealed mandate key by key, never widen it.
func TestStricterTakesTheNarrowerValueOfEachKey(t *testing.T) {
	sealed := config.Defaults().Lazy // T1, T2, auto, 2 reviewers, 80%, 8 unseen, 3 / 15 denials
	wide := config.Lazy{AutoTier: "T2", CheckpointTier: "T2", Independence: "session", ReviewersT2: 1, MutationMin: 0, MaxUnseenMerges: 50,
		Tripwires: config.LazyTripwires{DenialsInARow: 9, DenialsTotal: 99}}
	if got := Stricter(sealed, wide); got != sealed {
		t.Fatalf("a wider config.yaml changed the mandate: %+v", got)
	}
	narrow := config.Lazy{AutoTier: "T0", CheckpointTier: "T1", Independence: "family", ReviewersT2: 3, MutationMin: 90, MaxUnseenMerges: 4,
		Tripwires: config.LazyTripwires{DenialsInARow: 2, DenialsTotal: 10}}
	if got := Stricter(sealed, narrow); got != narrow {
		t.Fatalf("a narrower config.yaml: %+v", got)
	}
	// auto accepts one model, so it ranks as session: model is stricter than auto, and auto no stricter than session.
	if got := Stricter(config.Lazy{Independence: "auto"}, config.Lazy{Independence: "model"}); got.Independence != "model" {
		t.Fatalf("model over auto: %s", got.Independence)
	}
	if got := Stricter(config.Lazy{Independence: "auto"}, config.Lazy{Independence: "session"}); got.Independence != "auto" {
		t.Fatalf("session over auto: %s", got.Independence)
	}
	// The tiers stay in order after narrowing only the checkpoint tier.
	if got := Stricter(config.Lazy{AutoTier: "T2", CheckpointTier: "T2"}, config.Lazy{AutoTier: "T2", CheckpointTier: "T1"}); got.AutoTier != "T1" || got.CheckpointTier != "T1" {
		t.Fatalf("tiers out of order: %+v", got)
	}
}

// TestTrustMovesTheAutoTierWithinTheMandate: watched narrows to T0, standard keeps the grant, trusted widens to the
// checkpoint tier and no further.
func TestTrustMovesTheAutoTierWithinTheMandate(t *testing.T) {
	m := mandateFor(config.Defaults().Lazy) // T1, T2
	for _, c := range []struct {
		level lazy.Level
		want  lazy.Tier
	}{{lazy.Watched, lazy.T0}, {lazy.Standard, lazy.T1}, {lazy.Trusted, lazy.T2}} {
		if got := trustedAutoTier(c.level, m); got != c.want {
			t.Errorf("%d: %s, want %s", c.level, got, c.want)
		}
	}
	m.CheckpointTier = lazy.T1
	if got := trustedAutoTier(lazy.Trusted, m); got != lazy.T1 {
		t.Errorf("trusted under a T1 checkpoint tier: %s", got)
	}
	m.AutoTier, m.CheckpointTier = lazy.T2, lazy.T2
	if got := trustedAutoTier(lazy.Standard, m); got != lazy.T2 {
		t.Errorf("standard keeps a T2 grant: %s", got)
	}
}

// TestSealHashIgnoresLineEndings: a test sealed from a Windows working tree (CRLF with core.autocrlf) matches the
// same file in the commit (LF); any other change does not.
func TestSealHashIgnoresLineEndings(t *testing.T) {
	lf := []byte("package x\n\nfunc TestA(t *testing.T) {}\n")
	crlf := []byte("package x\r\n\r\nfunc TestA(t *testing.T) {}\r\n")
	if sealHash(lf) != sealHash(crlf) {
		t.Fatal("line endings changed the seal")
	}
	if sealHash(lf) == sealHash([]byte("package x\n\nfunc TestB(t *testing.T) {}\n")) {
		t.Fatal("a changed test kept the seal")
	}
}
