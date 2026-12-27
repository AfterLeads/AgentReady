//go:build !windows

package platform

import (
	"os"
	"os/user"
	"path/filepath"
	"testing"
)

// TestAdminOfNamesWhoeverTypedSudo: only root can be that administrator, so the test needs root to say more.
func TestAdminOfNamesWhoeverTypedSudo(t *testing.T) {
	home := t.TempDir()
	env := func(who string) func(string) string {
		return func(k string) string {
			if k == "SUDO_USER" {
				return who
			}
			return ""
		}
	}
	sam, err := user.Lookup("nobody")
	if err != nil || sam.Uid == "0" {
		t.Skip("this computer has no user called nobody")
	}
	if name, _ := AdminOf(home, env("")); name != "" {
		t.Errorf("an ordinary run: %s", name)
	}
	if os.Geteuid() != 0 {
		if name, _ := AdminOf(home, env(sam.Username)); name != "" {
			t.Errorf("without administrator rights: %s", name)
		}
		return
	}
	if name, dir := AdminOf(home, env(sam.Username)); name != sam.Username || dir != sam.HomeDir {
		t.Errorf("sudo: %s %s", name, dir)
	}
	if name, _ := AdminOf(home, env("root")); name != "" {
		t.Errorf("root for root: %s", name)
	}
	if err := os.Chown(home, 65534, 65534); err != nil {
		t.Skip(err)
	}
	if name, dir := AdminOf(home, env("")); name == "" || dir != home {
		t.Errorf("root in somebody else's home folder: %s %s", name, dir)
	}
	if name, _ := AdminOf(filepath.Join(home, "missing"), env("")); name != "" {
		t.Errorf("a home folder that is not there: %s", name)
	}
}
