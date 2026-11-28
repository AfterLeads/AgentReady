package main

import (
	"fmt"
	"io"
)

// runGen implements `tools/dev gen`: regenerate everything generated (docs/reference, embedded
// assets). Nothing is generated yet; the generator arrives with the reference documentation feature
// and `check` verifies its outputs are current.
func runGen(log io.Writer) int {
	fmt.Fprintln(log, "gen: nothing to generate yet (no generator outputs defined)")
	return 0
}
