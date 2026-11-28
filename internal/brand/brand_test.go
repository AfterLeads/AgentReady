package brand

import "testing"

// AR-AC-01171: building with an alternate brand definition changes the binary name, vault directory,
// skill prefix, environment prefix and ref namespace in every generated output.
func TestAR_AC_01171_AlternateBrandChangesAllGeneratedOutputs(t *testing.T) {
	if Binary() != "agentready" || VaultDir() != ".agentready" || SkillPrefix() != "agentready-" ||
		EnvPrefix() != "AGENTREADY_" || RefNamespace() != "agentready" ||
		DisplayName() != "AgentReady" || Email() != "agentready@localhost" {
		t.Fatalf("default brand outputs wrong: %q %q %q %q %q %q %q",
			Binary(), VaultDir(), SkillPrefix(), EnvPrefix(), RefNamespace(), DisplayName(), Email())
	}
	name = "other" // what -ldflags "-X …brand.name=other" does at build time
	defer func() { name = "agentready" }()
	if Binary() != "other" || VaultDir() != ".other" || SkillPrefix() != "other-" ||
		EnvPrefix() != "OTHER_" || RefNamespace() != "other" {
		t.Fatalf("alternate brand did not change every generated output: %q %q %q %q %q",
			Binary(), VaultDir(), SkillPrefix(), EnvPrefix(), RefNamespace())
	}
}
