package testkit_test

import (
	"fmt"
	"testing"

	"github.com/afterleads/agentready/internal/testkit"
)

// Every test lands in exactly one part, whatever the number of parts, and a test's subtests stay with it.
func TestEveryTestRunsInExactlyOnePart(t *testing.T) {
	names := []string{"TestA", "TestAR_AC_01001_Something", "TestB/sub", "TestZ"}
	for n := 1; n <= 5; n++ {
		for _, name := range names {
			hits := 0
			for k := 1; k <= n; k++ {
				t.Setenv(testkit.ShardEnv, fmt.Sprintf("%d/%d", k, n))
				if testkit.InShard(name) {
					hits++
					if !testkit.InShard(name + "/child") {
						t.Fatalf("%s/child left its test in part %d/%d", name, k, n)
					}
				}
			}
			if hits != 1 {
				t.Fatalf("%s runs in %d of %d parts", name, hits, n)
			}
		}
	}
	for _, v := range []string{"", "0/4", "5/4", "x", "1/0"} {
		t.Setenv(testkit.ShardEnv, v)
		if !testkit.InShard("TestA") {
			t.Fatalf("%q must run every test", v)
		}
	}
}
