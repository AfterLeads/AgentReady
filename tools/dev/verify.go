package main

import (
	"fmt"
	"io"
)

// runVerify implements `tools/dev verify`: check and test, both run, non-zero when either fails
// (AR-TASK-00032). CI and the pre-review gate run this.
func runVerify(log io.Writer) int {
	return runVerifySteps(log,
		func() int { return checker{run: execRunner{}, root: "."}.runCheck(log) },
		func() int {
			t, code := newTester(log)
			if code != 0 {
				return code
			}
			return t.runTest(log)
		})
}

func runVerifySteps(log io.Writer, check, test func() int) int {
	c, t := check(), test()
	if c != 0 || t != 0 {
		fmt.Fprintln(log, "verify: FAILED")
		return 1
	}
	fmt.Fprintln(log, "verify: ok")
	return 0
}
