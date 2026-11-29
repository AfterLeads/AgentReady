package state

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/AfterLeads/AgentReady/internal/eventlog"
)

// faultPoints enumerates every fault-injection point of the kernel's append and snapshot writes
// (02 §5, AR-REQ-0511).
var faultPoints = []string{
	"eventlog.append.before",
	"eventlog.append.after",
	"eventlog.repair.tail.before",
	"eventlog.repair.tail.after",
	"state.snapshot.before",
	"state.snapshot.after",
}

// TestKernelKillChild is the child: it runs one command (append an event, load and save the
// projection) with a fault point active — the process dies mid-write at the named point.
func TestKernelKillChild(t *testing.T) {
	if os.Getenv("AR_KILL_TEST") != "1" {
		t.Skip("child process only")
	}
	root := os.Getenv("AR_KILL_VAULT")
	st := &eventlog.Store{Dir: root}
	if _, err := st.Append(eventlog.Event{Type: "lock.takeover", Key: os.Getenv("AR_KILL_KEY"),
		Subject: map[string]any{"lock": "vault"}}); err != nil {
		fmt.Fprintln(os.Stderr, "append:", err)
		os.Exit(3)
	}
	s := New(root, DefaultReducers())
	if _, err := s.Load(st); err != nil {
		fmt.Fprintln(os.Stderr, "load:", err)
		os.Exit(3)
	}
	os.Exit(0)
}

// AR-AC-05111: killing the kernel at every fault-injection point of append and snapshot leaves a
// state from which the next command succeeds.
func TestAR_AC_05111_KillAtEveryFaultPointLeavesAHealthyState(t *testing.T) {
	for _, point := range faultPoints {
		point := point
		t.Run(point, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "proj", ".agentready")
			if err := os.MkdirAll(filepath.Join(root, "state", "events"), 0o700); err != nil {
				t.Fatal(err)
			}
			// First command: killed at the named point (exit 9) or finished without reaching it —
			// both are acceptable; anything else is a real child failure.
			if err := runKillChild(root, point, "killed"); err != nil {
				var ee *exec.ExitError
				if !errors.As(err, &ee) || ee.ExitCode() != 9 {
					t.Fatalf("the child must die at the fault point or finish: %v", err)
				}
			}
			// The next command: everything must succeed from whatever state survived.
			st := &eventlog.Store{Dir: root}
			s := New(root, DefaultReducers())
			if _, err := s.Load(st); err != nil {
				t.Fatalf("the next load must succeed after a kill at %s: %v", point, err)
			}
			if _, err := st.Append(eventlog.Event{Type: "lock.takeover", Key: "after",
				Subject: map[string]any{"lock": "vault"}}); err != nil {
				t.Fatalf("the next append must succeed after a kill at %s: %v", point, err)
			}
			snap, err := s.Load(st)
			if err != nil {
				t.Fatalf("the final load must succeed after a kill at %s: %v", point, err)
			}
			events, _, err := st.ReadAll()
			if err != nil {
				t.Fatal(err)
			}
			if snap.LastSeq != events[len(events)-1].Seq {
				t.Fatalf("the snapshot must sit at the log's head: %+v vs %d events", snap, len(events))
			}
			if err := st.Verify(); err != nil {
				t.Fatalf("the chain must verify after a kill at %s: %v", point, err)
			}
		})
	}
}

func runKillChild(root, point, key string) error {
	exe := os.Args[0]
	if runtime.GOOS == "windows" && !strings.HasSuffix(exe, ".exe") {
		exe += ".exe"
	}
	cmd := exec.Command(exe, "-test.run", "^TestKernelKillChild$")
	cmd.Env = append(os.Environ(), "AR_KILL_TEST=1", "AR_KILL_VAULT="+root,
		"AR_KILL_KEY="+key, "AGENTREADY_FAULT="+point)
	return cmd.Run()
}
