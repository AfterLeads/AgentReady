package vault

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/afterleads/agentready/internal/core"
)

// tree reads every file below dir except the repository, as slash path to content.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		b, err := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(t *testing.T, step string, got, want map[string]string) {
	t.Helper()
	var keys []string
	for k := range want {
		keys = append(keys, k)
	}
	for k := range got {
		if _, ok := want[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		if got[k] != want[k] {
			t.Errorf("%s: %s is %q, golden %q", step, k, got[k], want[k])
		}
	}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	for rel, text := range tree(t, from) {
		p := filepath.Join(to, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAR_AC_01121_ANewerVaultIsRefusedAndAnOlderOneIsMigratedStepByStepAfterABackup runs two test steps over the
// golden vaults in testdata/migrate: after each step the vault equals the golden folder of that format, and the
// backup tag holds the vault as it was.
func TestAR_AC_01121_ANewerVaultIsRefusedAndAnOlderOneIsMigratedStepByStepAfterABackup(t *testing.T) {
	steps := []Migration{
		{From: 1, Name: "rename plan.yaml to roadmap.yaml", Apply: func(v *Vault) error {
			return os.Rename(v.Path("plans", "plan.yaml"), v.Path("plans", "roadmap.yaml"))
		}},
		{From: 2, Name: "add the schema line", Apply: func(v *Vault) error {
			b, err := os.ReadFile(v.Path("plans", "roadmap.yaml"))
			if err != nil {
				return err
			}
			return os.WriteFile(v.Path("plans", "roadmap.yaml"), append([]byte("schema: 3\n"), b...), 0o644)
		}},
	}
	golden := filepath.Join("testdata", "migrate")
	for target := 2; target <= 3; target++ {
		v := newVault(t)
		copyTree(t, filepath.Join(golden, "format-1"), v.Dir)
		if err := v.InitRepo(); err != nil {
			t.Fatal(err)
		}
		backup, done, err := v.MigrateTo(target, steps, time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		if len(done) != target-1 || backup != "backup/format-1-20261214T090000Z" {
			t.Fatalf("to %d: steps %v, backup %q", target, done, backup)
		}
		sameTree(t, "format "+string(rune('0'+target)), tree(t, v.Dir), tree(t, filepath.Join(golden, "format-"+string(rune('0'+target)))))
		if old, ok, err := v.Show(backup, "plans/plan.yaml"); err != nil || !ok || string(old) != "title: v1\n" {
			t.Fatalf("the backup does not hold the old vault: %q %v %v", old, ok, err)
		}
		log, _ := v.Repo().Run("log", "--format=%s")
		if n := strings.Count(log, "migrate: format"); n != target-1 {
			t.Fatalf("each step is its own commit:\n%s", log)
		}
		// Running again changes nothing.
		if _, again, err := v.MigrateTo(target, steps, time.Now()); err != nil || len(again) != 0 {
			t.Fatalf("a second run: %v %v", again, err)
		}
	}

	// A vault newer than the engine is refused with the invalid exit code; a missing step changes nothing.
	v := newVault(t)
	copyTree(t, filepath.Join(golden, "format-3"), v.Dir)
	if _, _, err := v.MigrateTo(2, steps, time.Now()); core.As(err) == nil || core.As(err).Code != "AR-E0103" || core.As(err).Category.ExitCode() != 3 {
		t.Fatalf("a newer vault: %v", err)
	}
	if err := v.CheckVersion(); core.As(err) == nil || core.As(err).Code != "AR-E0103" {
		t.Fatalf("opening a newer vault: %v", err)
	}
	v = newVault(t)
	copyTree(t, filepath.Join(golden, "format-1"), v.Dir)
	if err := v.InitRepo(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.MigrateTo(3, steps[:1], time.Now()); core.As(err) == nil || core.As(err).Code != "AR-E0120" {
		t.Fatalf("a missing step: %v", err)
	}
	sameTree(t, "after a refused migration", tree(t, v.Dir), tree(t, filepath.Join(golden, "format-1")))
}
