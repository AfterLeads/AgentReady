//go:build windows

package platform

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/windows/registry"
)

// TestUserPathDropKeepsTheOtherEntriesAndTheType runs on a registry key of its own.
func TestUserPathDropKeepsTheOtherEntriesAndTheType(t *testing.T) {
	name := `Software\AgentReady-Test-platform-` + strconv.Itoa(os.Getpid())
	k, _, err := registry.CreateKey(registry.CURRENT_USER, name, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer NameUserPathKey(name)()
	defer func() { _ = k.Close(); _ = registry.DeleteKey(registry.CURRENT_USER, name) }()

	dir := `C:\Users\me\agentready\bin`
	if has, err := UserPathHas(dir); has || err != nil {
		t.Fatalf("without a PATH: %v %v", has, err)
	}
	for _, c := range []struct {
		set        func(string, string) error
		kind       uint32
		value, get string
	}{
		{k.SetExpandStringValue, registry.EXPAND_SZ, dir + `\;%USERPROFILE%\bin;C:\a;`, `%USERPROFILE%\bin;C:\a;`},
		{k.SetStringValue, registry.SZ, `C:\a;` + dir + `;%X%`, `C:\a;%X%`},
	} {
		if err := c.set("Path", c.value); err != nil {
			t.Fatal(err)
		}
		if has, err := UserPathHas(dir); !has || err != nil {
			t.Fatalf("%s: %v %v", c.value, has, err)
		}
		if err := UserPathDrop(dir); err != nil {
			t.Fatal(err)
		}
		if got, kind, err := k.GetStringValue("Path"); got != c.get || kind != c.kind || err != nil {
			t.Fatalf("%s: got %s of type %d, %v", c.value, got, kind, err)
		}
	}
	if err := k.SetStringValue("Path", dir); err != nil {
		t.Fatal(err)
	}
	if err := UserPathDrop(dir); err != nil {
		t.Fatal(err)
	}
	if _, _, err := k.GetStringValue("Path"); !errors.Is(err, registry.ErrNotExist) {
		t.Fatalf("the only entry leaves no empty PATH: %v", err)
	}
	if err := k.SetStringsValue("Path", []string{dir}); err != nil {
		t.Fatal(err)
	}
	if has, err := UserPathHas(dir); has || err != nil {
		t.Fatalf("a PATH of another type is not touched: %v %v", has, err)
	}
}

// TestPersonalFolders: Windows keeps them wherever the person moved them, and OneDrive in the person's language.
func TestPersonalFolders(t *testing.T) {
	name := `Software\AgentReady-Test-folders-` + strconv.Itoa(os.Getpid())
	k, _, err := registry.CreateKey(registry.CURRENT_USER, name, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	was := shellFoldersKey
	defer func() {
		shellFoldersKey = was
		_ = k.Close()
		_ = registry.DeleteKey(registry.CURRENT_USER, name)
	}()
	shellFoldersKey = name
	t.Setenv("AGENTREADY_TEST_HOME", `C:\Users\me`)
	if err := errors.Join(k.SetExpandStringValue("Desktop", `%AGENTREADY_TEST_HOME%\OneDrive\سطح المكتب`), k.SetStringValue("Personal", `D:\Mine`),
		k.SetStringValue("My Music", ""), k.SetDWordValue("My Video", 1)); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(PersonalFolders(), "|"); got != `C:\Users\me\OneDrive\سطح المكتب|D:\Mine` {
		t.Errorf("got %s", got)
	}
	shellFoldersKey = name + "-missing"
	if got := PersonalFolders(); got != nil {
		t.Errorf("without the key: %v", got)
	}
}
