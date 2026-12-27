//go:build windows

package cli_test

import (
	"errors"
	"os"
	"strconv"
	"testing"

	"golang.org/x/sys/windows/registry"

	"github.com/afterleads/agentready/internal/platform"
)

// testPathKey holds the number of the process, because the parts of these tests run side by side.
var testPathKey = `Software\AgentReady-Test-cli-` + strconv.Itoa(os.Getpid())

// setUserPath gives the test a registry key of its own in the place of the user's PATH.
func setUserPath(t *testing.T, value string) {
	t.Helper()
	k, _, err := registry.CreateKey(registry.CURRENT_USER, testPathKey, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = k.Close() }()
	if err := k.SetExpandStringValue("Path", value); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(platform.NameUserPathKey(testPathKey))
	t.Cleanup(func() { _ = registry.DeleteKey(registry.CURRENT_USER, testPathKey) })
}

func userPath(t *testing.T) string {
	t.Helper()
	k, err := registry.OpenKey(registry.CURRENT_USER, testPathKey, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer func() { _ = k.Close() }()
	v, kind, err := k.GetStringValue("Path")
	if errors.Is(err, registry.ErrNotExist) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	if kind == registry.EXPAND_SZ {
		return "[expand] " + v
	}
	return "[text] " + v
}
