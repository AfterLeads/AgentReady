package gitx

// WindowsRefuses and SetRefusesName let the tests check the rule and a snapshot that leaves names out on any system.
var WindowsRefuses = windowsRefuses

func SetRefusesName(f func(string) bool) (restore func()) {
	old := refusesName
	refusesName = f
	return func() { refusesName = old }
}
