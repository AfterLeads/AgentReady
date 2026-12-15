// Package request describes action requests: the kinds an agent may file, what each does when a human has
// approved it, and the exact command line shown on the card. Filing executes nothing; an approved request is carried
// out once by `request run`.
package request

import (
	"sort"
	"strings"
)

// Kinds filed by `request <kind>`.
const (
	DeleteFile   = "delete-file"
	DeleteBranch = "delete-branch"
	DeleteTag    = "delete-tag"
	Command      = "command"
	Policy       = "policy"
	Waiver       = "waiver"
	Scope        = "scope"
	Dependency   = "dependency"
	// WorktreeRemove is filed by `worktree retire` when worktrees.cleanup is request, never by `request <kind>`.
	WorktreeRemove = "worktree-remove"
	// RemoteProtect is filed by `remote protect --apply`, never by `request <kind>`.
	RemoteProtect = "remote-protect"
	// Rollback is filed by `rollback plan`, never by `request <kind>`.
	Rollback = "rollback"
)

// Kinds lists the kinds this version files.
var Kinds = []string{DeleteFile, DeleteBranch, DeleteTag, Command, Policy, Waiver, Scope, Dependency}

// Later names the request kinds that arrive with a later feature, and what files them then.
var Later = map[string]string{}

// Internal names the kinds another command files, and which one.
var Internal = map[string]string{
	WorktreeRemove: "worktree-remove requests are filed by 'agentready worktree retire' when worktrees.cleanup is request",
	RemoteProtect:  "remote-protect requests are filed by 'agentready remote protect --apply'",
	Rollback:       "rollback requests are filed by 'agentready rollback plan <feature>', which names the merge commit to revert",
}

// Known reports whether kind can be filed now.
func Known(kind string) bool {
	for _, k := range Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// Risk is the risk line of the card.
func Risk(kind string, tracked bool) string {
	switch kind {
	case DeleteFile:
		if tracked {
			return "low: the file stays in the history; the deletion is staged for your next commit"
		}
		return "medium: the file is not in git; it is moved to state/backups/ in the vault, where it stays readable"
	case DeleteBranch:
		return "low: the branch tip is kept as the tag archive/<branch>; the branch can be recreated from it"
	case DeleteTag:
		return "low: the tag's name, target and message are kept in the request record"
	case Command:
		return "as high as the command: it runs exactly as shown, once, without a shell"
	case Policy:
		return "high: the project's safety settings become weaker for all later work"
	case RemoteProtect:
		return "medium: GitHub then refuses force pushes and deletions of the branch, for administrators too; the settings can be changed back in the repository settings"
	case Dependency:
		if tracked {
			return "medium: the named version of a new dependency may enter the project; its own dependencies come with it, and the record never runs out"
		}
		return "medium: the manifest or lockfile may change to exactly this content, which can bring in or upgrade any dependency it lists"
	case Scope:
		return "low: the feature may also change the named paths; the guard and the pre-commit hook still check everything else"
	case Waiver:
		return "medium: one named gate does not run for one task done or one feature verify at the recorded head; everything else is checked as usual"
	case Rollback:
		return "medium: the revert undoes the feature's changes once it is merged; it is a new commit, so the feature can be merged again later"
	case WorktreeRemove:
		return "low: only a clean worktree whose head is merged is removed, without --force; the branch and every commit stay"
	}
	return "unknown"
}

// Shell renders an argument vector as a POSIX shell command line, quoting where needed.
func Shell(argv []string) string {
	out := make([]string, len(argv))
	for i, a := range argv {
		out[i] = quote(a)
	}
	return strings.Join(out, " ")
}

// plain reports a character that needs no quoting in a POSIX shell word.
func plain(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./:=@%+,", r)
}

func quote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for _, r := range s {
		if !plain(r) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// KindList is the sorted list of every kind, for messages.
func KindList() string {
	all := append([]string{}, Kinds...)
	for k := range Later {
		all = append(all, k)
	}
	for k := range Internal {
		all = append(all, k)
	}
	sort.Strings(all)
	return strings.Join(all, ", ")
}
