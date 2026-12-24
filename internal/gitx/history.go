package gitx

import (
	"bytes"
	"strconv"
	"strings"
)

// Commit is one commit of a range with the values of one trailer.
type Commit struct {
	Oid      string   `json:"oid"`
	Parents  []string `json:"parents"`
	Subject  string   `json:"subject"`
	Trailers []string `json:"trailers"` // the values of the requested trailer, split on commas and spaces
}

// Log lists the commits reachable from head and not from base, oldest first, with the values of the trailer key.
// An empty base lists every commit reachable from head.
func (r Repo) Log(base, head, trailer string) ([]Commit, error) {
	rng := head
	if base != "" {
		rng = base + ".." + head
	}
	format := "%H%x1f%P%x1f%s%x1f%(trailers:key=" + trailer + ",valueonly=true,separator=%x1d)%x1e"
	out, err := r.RunBytes(nil, "log", "--reverse", "--no-color", "--format="+format, rng, "--")
	if err != nil {
		return nil, Wrap(err)
	}
	var list []Commit
	for _, rec := range bytes.Split(out, []byte{0x1e}) {
		rec = bytes.TrimLeft(rec, "\n")
		if len(rec) == 0 {
			continue
		}
		f := strings.SplitN(string(rec), "\x1f", 4)
		if len(f) < 4 {
			continue
		}
		c := Commit{Oid: f[0], Parents: strings.Fields(f[1]), Subject: f[2], Trailers: []string{}}
		for _, v := range strings.Split(strings.TrimRight(f[3], "\n"), "\x1d") {
			c.Trailers = append(c.Trailers, strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' })...)
		}
		list = append(list, c)
	}
	return list, nil
}

// FileChange is one file a commit changed, with its line counts (both -1 for a binary file).
type FileChange struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
}

// CommitFiles lists the files a commit changed against its first parent (or the empty tree for a root commit).
func (r Repo) CommitFiles(oid string) ([]FileChange, error) {
	out, err := r.RunBytes(nil, "diff-tree", "-r", "--root", "--no-commit-id", "--no-renames", "--numstat", "-z", "-m", "--first-parent", oid)
	if err != nil {
		return nil, Wrap(err)
	}
	var list []FileChange
	for _, rec := range bytes.Split(out, []byte{0}) {
		f := strings.SplitN(string(rec), "\t", 3)
		if len(f) < 3 {
			continue
		}
		a, errA := strconv.Atoi(f[0])
		d, errD := strconv.Atoi(f[1])
		if errA != nil || errD != nil {
			a, d = -1, -1
		}
		list = append(list, FileChange{Path: f[2], Added: a, Deleted: d})
	}
	return list, nil
}

// AddedLine is one line a commit added.
type AddedLine struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Text string `json:"text"`
}

// AddedLines lists the lines a commit added against its first parent (binary files are skipped).
func (r Repo) AddedLines(oid string) ([]AddedLine, error) {
	out, err := r.RunBytes(nil, "-c", "core.quotePath=false", "diff-tree", "-p", "-U0", "-r", "--root", "--no-commit-id", "--no-renames", "--no-color",
		"--no-ext-diff", "-m", "--first-parent", oid)
	if err != nil {
		return nil, Wrap(err)
	}
	return ParseAddedLines(out), nil
}

// ParseAddedLines lists the added lines of a unified diff with their files and line numbers. Each hunk's lines are
// counted from its header, so an added line whose text starts with "++ " (it reads "+++ …") stays content.
func ParseAddedLines(out []byte) []AddedLine {
	var list []AddedLine
	file, line, left := "", 0, 0 // left: the lines the current hunk still adds; until then "+++ " is content
	for _, l := range strings.Split(string(out), "\n") {
		switch {
		case left > 0 && strings.HasPrefix(l, "+"):
			if file != "" {
				list = append(list, AddedLine{Path: file, Line: line, Text: l[1:]})
			}
			line++
			left--
		case left > 0 && strings.HasPrefix(l, " "): // a context line (none with -U0)
			line++
			left--
		case left > 0 && (strings.HasPrefix(l, "-") || strings.HasPrefix(l, "\\")):
		case strings.HasPrefix(l, "+++ "):
			file = strings.TrimPrefix(strings.TrimPrefix(l, "+++ "), "b/")
			if file == "/dev/null" {
				file = ""
			}
		case strings.HasPrefix(l, "@@ "):
			// @@ -a,b +c,d @@
			line, left = 0, 1
			if i := strings.Index(l, " +"); i >= 0 {
				rest := l[i+2:]
				if j := strings.IndexByte(rest, ' '); j >= 0 {
					rest = rest[:j]
				}
				start, count, hasCount := strings.Cut(rest, ",")
				line, _ = strconv.Atoi(start)
				if hasCount {
					left, _ = strconv.Atoi(count)
				}
			}
		default:
			left = 0
		}
	}
	return list
}

// MergeBase returns the best common ancestor of two commits.
func (r Repo) MergeBase(a, b string) (string, error) {
	out, err := r.Run("merge-base", a, b)
	return strings.TrimSpace(out), err
}

// ChangedFiles lists the paths that differ between two commits, sorted; renames count as a deletion and an addition.
func (r Repo) ChangedFiles(from, to string) ([]string, error) {
	out, err := r.RunBytes(nil, "-c", "core.quotePath=false", "diff", "--name-only", "-z", "--no-renames", from, to, "--")
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, p := range bytes.Split(out, []byte{0}) {
		if len(p) > 0 {
			files = append(files, string(p))
		}
	}
	return files, nil
}
