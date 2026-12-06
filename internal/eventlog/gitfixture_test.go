package eventlog

import (
	"os"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/platform"
)

// hermeticGit hides the developer's git settings from a git call a test makes: neither the global
// nor the system configuration is read (GIT_CONFIG_GLOBAL and GIT_CONFIG_NOSYSTEM, git(1),
// "Environment Variables"). A CI runner has no git user at all; a test must need none.
var hermeticGit = []string{"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"}

// ownIdentity gives a test's repository an author of its own, so that its commits take nothing
// from whoever runs the suite (the criterion is AR-AC-00082, decided in the vault package).
func ownIdentity(t *testing.T, repo string) {
	t.Helper()
	for _, setting := range [][2]string{{"user.name", "AgentReady Test"}, {"user.email", "test@example.invalid"}} {
		if out, err := platform.Run(repo, hermeticGit, "git", "config", setting[0], setting[1]); err != nil {
			t.Fatalf("git config %s: %s", setting[0], out)
		}
	}
}
