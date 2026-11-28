package platform

import "os/exec"

func testCommand(name string, args ...string) *exec.Cmd { return exec.Command(name, args...) }
