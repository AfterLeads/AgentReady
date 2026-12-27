package engine

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/platform"
)

// A terminal opens in the person's home folder, so a first 'agentready init' is easily typed there. The home folder is
// no project: as one, everything a person keeps in it would go into a git repository, keys and letters too.

// personalFolders are the folders in a home folder that hold a person's own things, by their names on disk.
var personalFolders = []string{"Desktop", "Documents", "Downloads", "Pictures", "Music", "Videos", "Movies", "Library", "Public"}

// place is what a folder is that cannot simply become a project.
type place int

const (
	projectPlace  place = iota
	systemPlace         // above the home folders, the top of a drive, a folder of Windows
	personalPlace       // Desktop, Documents and the like: some people make a repository of one on purpose
	homePlace
)

// notAProject says what a folder is when it cannot simply become a project.
func notAProject(dir string, getenv func(string) string) (what string, kind place) {
	dir = platform.Canonical(dir)
	const drive, windows, above = "the top of a drive", "a folder of Windows", "a folder that holds home folders"
	if filepath.Dir(dir) == dir {
		return drive, systemPlace
	}
	var homes []string
	add := func(home string) {
		if home != "" && platform.IsDir(home) {
			homes = append(homes, home)
		}
	}
	add(homeDir(getenv))
	if runtime.GOOS == "windows" {
		if w := getenv("SystemRoot"); w != "" && platform.Within(w, dir) { // where a window of an administrator opens
			return windows, systemPlace
		}
		add(getenv("HOME")) // Git Bash opens there
	} else {
		_, theirs := AdminOf(homeDir(getenv), getenv) // with sudo, the home folder is the administrator's
		add(theirs)
		letter, below := windowsDrive(dir)
		switch {
		case !letter:
		case len(below) == 0:
			return drive, systemPlace
		case strings.EqualFold(below[0], "Windows"):
			return windows, systemPlace
		case strings.EqualFold(below[0], "Users") && len(below) == 1:
			return above, systemPlace
		case strings.EqualFold(below[0], "Users"): // typing wsl in a window of Windows opens there
			add(filepath.Join("/", "mnt", strings.Split(dir, "/")[2], below[0], below[1]))
		}
	}
	list := platform.PersonalFolders()
	for _, home := range homes {
		if platform.SameFile(dir, home) {
			return "your home folder", homePlace
		}
	}
	for _, home := range homes {
		if platform.Within(dir, platform.Canonical(home)) {
			return above, systemPlace
		}
		list = append(list, userDirs(home, getenv)...)
		tops := []string{home}
		for _, name := range platform.ListedNames(home) { // Windows moves Desktop and Documents into "OneDrive - <company>"
			if name == "OneDrive" || strings.HasPrefix(name, "OneDrive - ") {
				tops = append(tops, filepath.Join(home, name))
				list = append(list, filepath.Join(home, name))
			}
		}
		for _, top := range tops {
			for _, name := range personalFolders {
				list = append(list, filepath.Join(top, name))
			}
		}
	}
	for _, d := range list {
		if platform.SameFile(dir, d) {
			return "your " + filepath.Base(d) + " folder", personalPlace
		}
	}
	return "", projectPlace
}

// windowsDrive reports whether a folder is on a drive of Windows as Linux sees it there (/mnt/c), and names the folders
// on the way to it.
func windowsDrive(dir string) (yes bool, below []string) {
	parts := strings.Split(filepath.ToSlash(dir), "/")
	if len(parts) < 3 || parts[0] != "" || parts[1] != "mnt" || len(parts[2]) != 1 || parts[2] < "a" || parts[2] > "z" {
		return false, nil
	}
	return true, parts[3:]
}

// userDirs reads the names a Linux desktop gives those folders in the person's language.
func userDirs(home string, getenv func(string) string) []string {
	config := getenv("XDG_CONFIG_HOME")
	if config == "" {
		config = filepath.Join(home, ".config")
	}
	b, err := platform.ReadFile(filepath.Join(config, "user-dirs.dirs"), 1<<16)
	if err != nil {
		return nil
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok || !strings.HasPrefix(name, "XDG_") || !strings.HasSuffix(name, "_DIR") {
			continue
		}
		value = strings.Trim(value, `"`)
		if rest, ok := strings.CutPrefix(value, "$HOME/"); ok {
			value = filepath.Join(home, rest)
		}
		if filepath.IsAbs(value) && !platform.SameFile(value, home) { // a folder that is switched off is "$HOME/"
			out = append(out, value)
		}
	}
	return out
}

// checkPlace refuses to set a project up in a folder that is none. asked is true when the person named the mode, which
// they do for a repository that they mean, such as one of their settings files.
func checkPlace(env Env, root string, repo, asked bool) error {
	getenv := env.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	what, kind := notAProject(root, getenv)
	if kind == projectPlace {
		return nil
	}
	committed := false
	if repo {
		head, err := gitx.Repo{Dir: root}.Head()
		if err != nil {
			return err
		}
		committed = head != ""
	}
	inside := repo && !platform.SameFile(root, env.Cwd)
	switch {
	case committed && (asked || kind == systemPlace || kind == personalPlace && !inside):
		return nil
	case inside:
		return core.M("AR-E0311", "{path}", root, "{what}", what)
	}
	steps := []string{"mkdir my-project", "cd my-project", "agentready init"}
	if repo { // or the new folder would be a part of this repository
		steps = []string{"mkdir my-project", "cd my-project", "git init", "agentready init"}
	}
	// In the top of a drive of Windows everybody can make a folder; in the others only an administrator can or should.
	if home := homeDir(getenv); kind == systemPlace && home != "" && (runtime.GOOS != "windows" || filepath.Dir(root) != root) {
		if strings.Contains(home, " ") {
			home = `"` + home + `"`
		}
		steps = append([]string{"cd " + home}, steps...)
	}
	code := "AR-E0310"
	if committed {
		code = "AR-E0312"
	}
	return core.M(code, "{path}", root, "{what}", what, "{steps}", "'"+strings.Join(steps, "', '")+"'")
}
