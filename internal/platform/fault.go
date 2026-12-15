package platform

import "os"

// FaultEnv names the environment variable that selects a fault-injection point in tests.
const FaultEnv = "AGENTREADY_FAULT"

// faultExit is the exit code of an injected crash; tests recognise it.
const faultExit = 86

// Fault kills the process when the named point is selected by AGENTREADY_FAULT. The value may be "name" or
// "name#n" (crash at the n-th time the point is reached). It is how the crash suites prove crash-only recovery.
func Fault(name string) {
	v := os.Getenv(FaultEnv)
	if v == "" {
		return
	}
	want, nth := v, 1
	for i := len(v) - 1; i >= 0; i-- {
		if v[i] == '#' {
			want = v[:i]
			n := 0
			for _, c := range v[i+1:] {
				if c < '0' || c > '9' {
					n = -1
					break
				}
				n = n*10 + int(c-'0')
			}
			if n > 0 {
				nth = n
			}
			break
		}
	}
	if want != name {
		return
	}
	faultHits[name]++
	if faultHits[name] == nth {
		os.Exit(faultExit)
	}
}

var faultHits = map[string]int{}

// FaultPoints lists the named fault-injection points (crash suites iterate over them).
var FaultPoints = []string{
	"write.before", "write.mid", "write.after", "append.before", "append.after",
	"event.appended", "snapshot.written", "vault.committed", "merge.committed", "lock.acquired",
}
