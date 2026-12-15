package guard

// SetTestFault installs a function the guard calls before deciding, to provoke an internal error or a timeout.
func SetTestFault(f func()) { testFault.Store(&f) }

// SetWindowsPaths makes the path guard read paths as it does on Windows (case ignored, Git Bash drive paths), or as
// on Linux, and returns a function that puts back what it was.
func SetWindowsPaths(on bool) func() {
	f, m := foldCase, msysPaths
	foldCase, msysPaths = on, on
	return func() { foldCase, msysPaths = f, m }
}
