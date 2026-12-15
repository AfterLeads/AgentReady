package cli_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/afterleads/agentready/internal/platform"
)

// runBin runs the real binary in the project, as an agent's shell would, with an optional fault point.
func runBin(t *testing.T, dir, fault string, args ...string) (int, string) {
	t.Helper()
	cmd := exec.Command(os.Getenv("AGENTREADY_ENGINE"), args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	if fault != "" {
		cmd.Env = append(cmd.Env, platform.FaultEnv+"="+fault)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("cannot run %v: %v", args, err)
	}
	return code, out.String()
}

// The write points of a state-changing command, in the order a command reaches them. file.written and
// event.appended are reached once per file and per event, so the suite crashes at each occurrence in turn.
var faultPoints = []string{"lock.acquired", "file.written", "event.appended", "snapshot.written", "vault.committed"}

const crashExit = 86

func TestAR_AC_05111_AR_AC_05112_AR_AC_00061_EveryCommandSurvivesAKillAtEveryWritePoint(t *testing.T) {
	if testing.Short() {
		t.Skip("the crash suite runs the binary a few hundred times")
	}
	p := newProject(t, true)
	dir := p.dir
	sequence := [][]string{
		{"session", "start", "--tool", "crash-suite", "--model", "none", "--role", "implementer"},
		{"feature", "start", p.feat},
		{"task", "start", p.task},
		{"step", "done", p.task, "S1"},
		{"checkpoint", "--note", "halfway through S2"},
		{"run", "--", "git", "status", "--short"},
		{"question", "add", "--question", "Which token lifetime?"},
		{"resume"},
		{"session", "end", "--note", "S2 next"},
	}
	crashes := 0
	for _, args := range sequence {
		name := strings.Join(args[:min(2, len(args))], " ")
		for _, point := range faultPoints {
			for n := 1; n <= 40; n++ {
				before := readEvents(t, dir)
				code, out := runBin(t, dir, fmt.Sprintf("%s#%d", point, n), args...)
				if code != crashExit {
					break // the command ran past its n-th visit of the point, or refused because an earlier crash did its work
				}
				crashes++
				after := readEvents(t, dir)
				// No event is lost or duplicated: the events before the crash are unchanged and the log is a chain.
				if len(after) < len(before) {
					t.Fatalf("%s at %s#%d lost events: %d before, %d after", name, point, n, len(before), len(after))
				}
				for i := range before {
					if before[i]["hash"] != after[i]["hash"] {
						t.Fatalf("%s at %s#%d changed event %d", name, point, n, i+1)
					}
				}
				for i, ev := range after {
					if ev["seq"].(float64) != float64(i+1) {
						t.Fatalf("%s at %s#%d: event %d has seq %v", name, point, n, i+1, ev["seq"])
					}
				}
				// The next command succeeds without a manual repair.
				for _, next := range [][]string{{"log", "verify"}, {"status"}} {
					if c, o := runBin(t, dir, "", next...); c != 0 {
						t.Fatalf("after %s crashed at %s#%d, %v exits %d:\n%s\n(crash output: %s)", name, point, n, next, c, o, out)
					}
				}
			}
		}
		// The command now completes, or names the work an earlier crash already finished.
		// A session that a crash already ended is no longer in use.
		ended := name == "session end"
		code, out := runBin(t, dir, "", args...)
		finished := code == 0 || strings.Contains(out, "already") || (ended && strings.Contains(out, "AR-E0504"))
		if !finished {
			t.Fatalf("%s after its crashes: exit %d\n%s", name, code, out)
		}
	}
	if crashes < 40 {
		t.Fatalf("only %d crashes were injected; the write points are not reached", crashes)
	}
	// Everything left is consistent once resume has repaired what is mechanical.
	runBin(t, dir, "", "resume")
	if code, out := runBin(t, dir, "", "resume", "--check"); code != 0 {
		t.Fatalf("after %d crashes the project is not consistent:\n%s", crashes, out)
	}
	t.Logf("%d crashes injected", crashes)
}

func TestAR_AC_00071_EightProcessesContendingForTheLockLeaveAValidChain(t *testing.T) {
	p := newProject(t, true)
	const procs, each = 8, 4
	var wg sync.WaitGroup
	errs := make(chan string, procs*each)
	for i := 0; i < procs; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < each; j++ {
				if code, out := runBin(t, p.dir, "", "question", "add", "--question", fmt.Sprintf("Question %d.%d?", i, j)); code != 0 {
					errs <- fmt.Sprintf("process %d, call %d: exit %d\n%s", i, j, code, out)
				}
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal(e)
	}
	if code, out := runBin(t, p.dir, "", "log", "verify"); code != 0 {
		t.Fatalf("log verify: %s", out)
	}
	if code, out := runBin(t, p.dir, "", "resume", "--check"); code != 0 {
		t.Fatalf("the snapshot or the chain is not consistent:\n%s", out)
	}
	_, out := runBin(t, p.dir, "", "question", "list", "--json")
	ids := map[string]bool{}
	for _, m := range regexpAll(`"id": "(AR-Q-\d+)"`, out) {
		if ids[m] {
			t.Fatalf("identifier %s was given twice", m)
		}
		ids[m] = true
	}
	if len(ids) != procs*each {
		t.Fatalf("%d questions recorded, want %d:\n%s", len(ids), procs*each, out)
	}
}

func regexpAll(pattern, s string) []string {
	var out []string
	for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(s, -1) {
		out = append(out, m[1])
	}
	return out
}
