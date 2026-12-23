package lazy

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func git(t *testing.T, args ...string) string {
	out, err := exec.Command("git", append([]string{"-C", "../.."}, args...)...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// TestReplayMainHistory replays the tiers and the test-integrity check over every merge on main: what Lazy mode would have decided.
func TestReplayMainHistory(t *testing.T) {
	if os.Getenv("LAZY_REPLAY") == "" {
		t.Skip("set LAZY_REPLAY=1")
	}
	r := Rules{SecurityGlobs: []string{"**/auth/**", "**/crypto/**", "**/*secret*", "**/*token*"}, DocGlobs: []string{"docs/**", "README.md", "CHANGELOG.md"}}
	count := map[Tier]int{}
	alarms := 0
	for _, line := range strings.Split(strings.TrimSpace(git(t, "log", "--first-parent", "--merges", "--format=%H %s", "origin/main")), "\n") {
		sha, subj, _ := strings.Cut(line, " ")
		base := sha + "^1"
		var c Change
		num := map[string][2]int{}
		for _, l := range strings.Split(strings.TrimSpace(git(t, "diff", "--numstat", base, sha)), "\n") {
			f := strings.Split(l, "\t")
			if len(f) == 3 {
				a, _ := strconv.Atoi(f[0])
				d, _ := strconv.Atoi(f[1])
				num[f[2]] = [2]int{a, d}
			}
		}
		var tests []TestFile
		for _, l := range strings.Split(strings.TrimSpace(git(t, "diff", "--name-status", "--no-renames", base, sha)), "\n") {
			f := strings.Split(l, "\t")
			if len(f) < 2 {
				continue
			}
			p := f[len(f)-1]
			st := f[0][0]
			c.Files = append(c.Files, File{Path: p, Status: st, Added: num[p][0], Removed: num[p][1], Existed: st != 'A'})
			if p == "go.mod" || p == "go.sum" {
				c.DepsChanged = true
			}
			if strings.HasSuffix(p, "_test.go") {
				tf := TestFile{Path: p}
				if st != 'A' {
					tf.Base = git(t, "show", base+":"+p)
				}
				if st != 'D' {
					tf.Head = git(t, "show", sha+":"+p)
				}
				tests = append(tests, tf)
			}
		}
		tier, why := Classify(c, r)
		count[tier]++
		in := CheckTests(tests)
		flag := ""
		if !in.Clean() {
			alarms++
			flag = fmt.Sprintf(" INTEGRITY removed=%d skips=%d weakened=%d deleted=%d", len(in.RemovedTests), len(in.NewSkips), len(in.Weakened), len(in.DeletedFiles))
		}
		top := ""
		for _, w := range why {
			if w.Tier == tier {
				top = w.Why
				break
			}
		}
		fmt.Printf("%s %s %-60.60s | %s%s\n", sha[:7], tier, subj, top, flag)
		if !in.Clean() && os.Getenv("LAZY_DETAIL") != "" {
			for _, x := range in.Findings() {
				fmt.Println("     ", x)
			}
		}
	}
	fmt.Println("tiers:", count, "integrity alarms:", alarms)
}
