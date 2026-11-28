package config

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/core"
)

// AR-AC-01071: a configuration with an unknown key or an invalid value exits 3 with file, line and
// column; omitted keys take their defaults; config explain matches the golden text.
func TestAR_AC_01071_UnknownKeyAndInvalidValueCarryLineColumn(t *testing.T) {
	var ce *core.Error

	_, err := Decode([]byte("schema_version: 1\nprofile: guarded\nbogus_key: 1\n"))
	if err == nil || !errors.As(err, &ce) || ce.ExitCode() != core.ExitConfigInvalid {
		t.Fatalf("an unknown key must fail with exit 3, got %v", err)
	}
	if ce.Line != 3 || ce.Col != 1 || !strings.Contains(ce.Msg, "bogus_key") {
		t.Fatalf("the diagnostic must name the key at line 3 column 1, got %d:%d %q", ce.Line, ce.Col, ce.Msg)
	}

	_, err = Decode([]byte("limits:\n  lock_wait_seconds: thirty\n"))
	if err == nil || !errors.As(err, &ce) || ce.ExitCode() != core.ExitConfigInvalid {
		t.Fatalf("an invalid value must fail with exit 3, got %v", err)
	}
	if ce.Line != 2 || ce.Col <= 1 || !strings.Contains(ce.Msg, "an integer") {
		t.Fatalf("the diagnostic must carry the value position, got %d:%d %q", ce.Line, ce.Col, ce.Msg)
	}
}

func TestOmittedKeysTakeTheirDefaults(t *testing.T) {
	for _, body := range []string{"", "schema_version: 1\n", "profile: phase-gated\n"} {
		cfg, err := Decode([]byte(body))
		if err != nil {
			t.Fatalf("%q: %v", body, err)
		}
		if cfg.SchemaVersion != 1 || cfg.Limits.LockWaitSeconds != 30 || cfg.Profile == "" {
			t.Fatalf("defaults must survive decoding %q: %+v", body, cfg)
		}
	}
	cfg, err := Decode([]byte("limits:\n  lock_wait_seconds: 45\n"))
	if err != nil {
		t.Fatal(err)
	}
	want := Defaults()
	want.Limits.LockWaitSeconds = 45
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("a set key must override exactly its default, got %+v", cfg)
	}
}

func TestKnownKeysDecodeOntoDefaults(t *testing.T) {
	body := strings.Join([]string{
		"schema_version: 1",
		"project:",
		"  name: ready",
		"git:",
		"  push: manual",
		"  commit:",
		"    signoff: true",
		"gates:",
		"  - id: test",
		"    run: go test ./...",
		"    tags: [unit]",
		"    env:",
		"      GOTOOLCHAIN: local",
		"approval:",
		"  channels: [tty, prompt-hook]",
	}, "\n") + "\n"
	cfg, err := Decode([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Project.Name != "ready" || cfg.Git.Push != "manual" || !cfg.Git.Commit.Signoff {
		t.Fatalf("known keys must decode: %+v", cfg)
	}
	if len(cfg.Gates) != 1 || cfg.Gates[0].ID != "test" || cfg.Gates[0].Env["GOTOOLCHAIN"] != "local" {
		t.Fatalf("gate objects and their mapping values must decode: %+v", cfg.Gates)
	}
	if len(cfg.Approval.Channels) != 2 {
		t.Fatalf("lists must replace the default: %+v", cfg.Approval.Channels)
	}
	// Untouched keys keep their defaults.
	if cfg.Limits.ReviewRounds != 3 || cfg.Review.ModelDiversity != "warn" {
		t.Fatalf("omitted siblings must keep their defaults: %+v", cfg)
	}
}
