package core

import "strings"

// ShellArg quotes a value for the command line of a shell when it holds anything but plain characters, for a command
// that a message tells a person to run.
func ShellArg(v string) string {
	if v != "" && strings.Trim(v, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_.,:/@=+") == "" {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'"'"'`) + "'"
}
