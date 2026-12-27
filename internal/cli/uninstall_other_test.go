//go:build !windows

package cli_test

import "testing"

func setUserPath(*testing.T, string) {}

func userPath(*testing.T) string { return "" }
