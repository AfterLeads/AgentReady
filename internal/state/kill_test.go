package state

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/eventlog"
)

// knownPoints are the fault-injection points of the worklog's and the projection's writes as they
// stand: seven durable writes, a point before and after each (02 §5). The suite must decide every
// one of them — and whatever is added later.
var knownPoints = []string{
	"eventlog.append.before", "eventlog.append.after",
	"eventlog.repair.tail.before", "eventlog.repair.tail.after",
	"eventlog.absorb.claim.before", "eventlog.absorb.claim.after",
	"eventlog.absorb.line.before", "eventlog.absorb.line.after",
	"eventlog.absorb.close.before", "eventlog.absorb.close.after",
	"eventlog.rechain.before", "eventlog.rechain.after",
	"state.snapshot.before", "state.snapshot.after",
}

// faultPointsOf returns every fault-injection point of the worklog's and the projection's writes,
// read from the source: a call of platform.Fault, platform.AtomicWritePoint or appendLine with a
// literal name stands for one durable write, and a point kills before and after it. Reading the
// points from the source is what keeps this suite deciding every point — a write added without
// its kill test fails here — where a list kept by hand fell behind the code twice.
func faultPointsOf(t *testing.T) []string {
	t.Helper()
	points := map[string]bool{}
	fset := token.NewFileSet()
	for _, dir := range []string{".", filepath.Join("..", "eventlog")} {
		sources, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, source := range sources {
			if strings.HasSuffix(source, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fset, source, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			ast.Inspect(file, func(node ast.Node) bool {
				call, ok := node.(*ast.CallExpr)
				if !ok || len(call.Args) == 0 {
					return true
				}
				var name string
				switch function := call.Fun.(type) {
				case *ast.SelectorExpr:
					name = function.Sel.Name
				case *ast.Ident:
					name = function.Name
				}
				if name != "Fault" && name != "AtomicWritePoint" && name != "appendLine" {
					return true
				}
				literal, ok := call.Args[0].(*ast.BasicLit)
				if !ok || literal.Kind != token.STRING {
					return true // a point passed on by name names nothing of its own
				}
				write, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				points[write+".before"] = true
				points[write+".after"] = true
				return true
			})
		}
	}
	var out []string
	for point := range points {
		out = append(out, point)
	}
	sort.Strings(out)
	return out
}

// TestKernelKillChild is the child: one command — append an event, then load and save the
// projection — under a fault point. The process dies at the named write.
func TestKernelKillChild(t *testing.T) {
	if os.Getenv("AR_KILL_TEST") != "1" {
		t.Skip("child process only")
	}
	root := os.Getenv("AR_KILL_VAULT")
	store := &eventlog.Store{Dir: root, ProjectDir: filepath.Dir(root)}
	// The shape of the event the vault lock writes (internal/vault/lock.go).
	event, err := store.Append(eventlog.Event{Type: "lock.takeover", Key: os.Getenv("AR_KILL_KEY"),
		Data: map[string]any{"stolen_pid": 4242}})
	if err != nil {
		fmt.Fprintln(os.Stderr, "append:", err)
		os.Exit(3)
	}
	if event.Seq == 0 {
		fmt.Fprintln(os.Stderr, "append: the event carries no sequence")
		os.Exit(3)
	}
	if _, err := New(root, DefaultReducers()).Load(store); err != nil {
		fmt.Fprintln(os.Stderr, "load:", err)
		os.Exit(3)
	}
	os.Exit(0)
}

// AR-AC-05111: killing the kernel at every fault-injection point of append and snapshot leaves a
// state from which the next command succeeds — and no event is lost or duplicated.
func TestAR_AC_05111_KillAtEveryFaultPointLeavesAHealthyState(t *testing.T) {
	points := faultPointsOf(t)
	for _, known := range knownPoints {
		if !slices.Contains(points, known) {
			t.Fatalf("the source no longer has the fault point %s; the suite must know every point it reads: %v", known, points)
		}
	}
	for _, point := range points {
		point := point
		t.Run(point, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "proj", ".agentready")
			now := core.SystemClock{}.Now()
			store := &eventlog.Store{Dir: root, ProjectDir: filepath.Dir(root), Clock: fixedClock{now}}
			file := seedKillScenario(t, store, root, now)

			// The command dies at the point: the scenario reaches every write.
			err := runKillChild(root, point, "killed")
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 9 {
				t.Fatalf("the child must die at %s (exit 9), got %v", point, err)
			}

			// The next command succeeds from whatever state survived: load, append, projection.
			next := &eventlog.Store{Dir: root, ProjectDir: filepath.Dir(root)}
			state := New(root, DefaultReducers())
			if _, err := state.Load(next); err != nil {
				t.Fatalf("the next load must succeed after a kill at %s: %v", point, err)
			}
			if _, err := next.Append(eventlog.Event{Type: "lock.takeover", Key: "after",
				Data: map[string]any{"stolen_pid": 4242}}); err != nil {
				t.Fatalf("the next append must succeed after a kill at %s: %v", point, err)
			}
			snap, err := state.Load(next)
			if err != nil {
				t.Fatalf("the final load must succeed after a kill at %s: %v", point, err)
			}
			events := assertHealthyLog(t, next, file, point)

			// The snapshot sits at the log's head and counts what happened — each takeover once.
			if snap.LastSeq != events[len(events)-1].Seq || snap.LastHash != events[len(events)-1].Hash {
				t.Fatalf("the snapshot must sit at the log's head after a kill at %s: %+v", point, snap)
			}
			want := int64(3) // the two moved takeovers and the next command's own
			if eventWasWritten(point) {
				want++ // the killed command's event made it into the log
			}
			if takeovers(snap) != want {
				t.Fatalf("after a kill at %s the snapshot must count %d takeovers, got %d", point, want, takeovers(snap))
			}
		})
	}
}

// seedKillScenario is the state a command can be killed in: an event in today's segment with a
// torn final line after it (a crash between the write and the flush), and a takeover file the
// vault lock wrote in its own layout (Q-006) — two lines, so that a kill between them interrupts
// the migration half way. It returns the takeover file's path.
func seedKillScenario(t *testing.T, store *eventlog.Store, root string, now time.Time) string {
	t.Helper()
	if _, err := store.Append(eventlog.Event{Type: "task.step.completed", Key: "seed"}); err != nil {
		t.Fatal(err)
	}
	segment := filepath.Join(root, "state", "events", now.Format("2006"), now.Format("01"), now.Format("02")+".jsonl")
	f, err := os.OpenFile(segment, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"v":1,"seq":9,"ts":"tor`); err != nil { // no newline, no valid JSON
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	// Where the lock puts it: state/events/YYYY/MM/DD/YYYY-MM-DD.jsonl.
	name := filepath.Join(filepath.Dir(segment), now.Format("02"), now.Format("2006-01-02")+".jsonl")
	if err := os.MkdirAll(filepath.Dir(name), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(takeoverLine(4242, now)+"\n"+takeoverLine(5151, now.Add(time.Second))+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// eventWasWritten reports whether the killed command got its own event into the log before it
// died: after the append's write, and at the snapshot's points.
func eventWasWritten(point string) bool {
	return point == "eventlog.append.after" || strings.HasPrefix(point, "state.snapshot.")
}

// assertHealthyLog checks the log after the next command and returns its events: every event is
// in it exactly once and in order — the seed, the two moved takeovers, the killed command's event
// if it was written, then the next command's — the chain verifies, no torn line is left, and the
// takeover file lives on as exactly one audit copy.
func assertHealthyLog(t *testing.T, store *eventlog.Store, file, point string) []eventlog.Event {
	t.Helper()
	events, repaired, err := store.ReadAll()
	if err != nil {
		t.Fatalf("the log must read after a kill at %s: %v", point, err)
	}
	if repaired {
		t.Fatalf("a torn line must be repaired by the next write after a kill at %s", point)
	}
	want := []string{"seed", "legacy:*", "legacy:*"}
	if eventWasWritten(point) {
		want = append(want, "killed")
	}
	want = append(want, "after")
	if len(events) != len(want) {
		t.Fatalf("after a kill at %s the log must hold %d events, got %d: %+v", point, len(want), len(events), events)
	}
	for i, e := range events {
		if want[i] == "legacy:*" {
			if !strings.HasPrefix(e.Key, "legacy:") {
				t.Fatalf("after a kill at %s event %d must be a moved takeover line, got %+v", point, i+1, e)
			}
		} else if e.Key != want[i] {
			t.Fatalf("after a kill at %s event %d must be %q, got %+v", point, i+1, want[i], e)
		}
		if e.Seq != int64(i+1) {
			t.Fatalf("after a kill at %s the chain must number the events in order, got %+v", point, events)
		}
	}
	// The two moved lines are two takeovers, not one twice.
	if first, second := events[1].Data["stolen_pid"], events[2].Data["stolen_pid"]; first == second {
		t.Fatalf("after a kill at %s both takeover lines must be in the log, got %v and %v", point, first, second)
	}
	if err := store.Verify(); err != nil {
		t.Fatalf("the chain must verify after a kill at %s: %v", point, err)
	}
	// The takeover file is gone from the lock's path and kept as one audit copy; nothing is left
	// claimed half way.
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("after a kill at %s the takeover file must have been renamed aside, stat returned %v", point, err)
	}
	day := filepath.Dir(file)
	if copies, err := filepath.Glob(filepath.Join(day, filepath.Base(file)+".migrated*")); err != nil || len(copies) != 1 {
		t.Fatalf("after a kill at %s exactly one audit copy must remain, got %v %v", point, copies, err)
	}
	if claimed, err := filepath.Glob(filepath.Join(day, "*.migrating*")); err != nil || len(claimed) != 0 {
		t.Fatalf("after a kill at %s no claimed file may remain, got %v %v", point, claimed, err)
	}
	return events
}

// runKillChild runs one command of the kernel in a child process that dies at the fault point.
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
