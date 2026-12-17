package hooks

import (
	"strconv"
	"strings"

	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
)

// IdentityAllowed reports whether name and email match one entry of git.commit.identity.allowed: "Name <email>"
// (both must match), "email", or "*@domain". Email addresses compare without regard to case. An empty list allows
// everyone.
func IdentityAllowed(allowed []string, name, email string) bool {
	if len(allowed) == 0 {
		return true
	}
	email = strings.ToLower(strings.TrimSpace(email))
	for _, a := range allowed {
		wantName, wantEmail := "", a
		if lt := strings.IndexByte(a, '<'); lt >= 0 && strings.HasSuffix(a, ">") {
			wantName, wantEmail = strings.TrimSpace(a[:lt]), a[lt+1:len(a)-1]
		}
		wantEmail = strings.ToLower(strings.TrimSpace(wantEmail))
		ok := wantEmail == email
		if domain, wild := strings.CutPrefix(wantEmail, "*@"); wild {
			ok = strings.HasSuffix(email, "@"+domain)
		}
		if ok && (wantName == "" || wantName == strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}

// NumstatLine is one line of 'git diff --numstat': lines added and removed (-1 for a binary file) and the path.
type NumstatLine struct {
	Added, Removed int
	Path           string
}

// ParseNumstat reads 'git diff --numstat -z --no-renames'.
func ParseNumstat(out []byte) []NumstatLine {
	var lines []NumstatLine
	for _, rec := range strings.Split(strings.TrimRight(string(out), "\x00"), "\x00") {
		f := strings.SplitN(rec, "\t", 3)
		if len(f) != 3 {
			continue
		}
		a, aerr := strconv.Atoi(f[0])
		r, rerr := strconv.Atoi(f[1])
		if aerr != nil || rerr != nil { // "-" for a binary file
			a, r = -1, -1
		}
		lines = append(lines, NumstatLine{Added: a, Removed: r, Path: f[2]})
	}
	return lines
}

// CheckSize applies git.commit.atomic's limits to the staged changes. It returns one problem per limit passed.
func CheckSize(a config.Atomic, staged []NumstatLine) []string {
	files, lines := 0, 0
	for _, l := range staged {
		if core.GlobAny(a.Ignore, l.Path) {
			continue
		}
		files++
		if l.Added > 0 {
			lines += l.Added
		}
		if l.Removed > 0 {
			lines += l.Removed
		}
	}
	var bad []string
	if a.MaxFiles > 0 && files > a.MaxFiles {
		bad = append(bad, strconv.Itoa(files)+" files change, more than git.commit.atomic.max_files ("+strconv.Itoa(a.MaxFiles)+")")
	}
	if a.MaxLines > 0 && lines > a.MaxLines {
		bad = append(bad, strconv.Itoa(lines)+" lines change, more than git.commit.atomic.max_lines ("+strconv.Itoa(a.MaxLines)+")")
	}
	return bad
}

// docsPath and testPath decide what a docs or test commit may touch.
func docsPath(p string) bool {
	l := strings.ToLower(p)
	for _, ext := range []string{".md", ".mdx", ".rst", ".txt", ".adoc"} {
		if strings.HasSuffix(l, ext) {
			return true
		}
	}
	base := l[strings.LastIndexByte(l, '/')+1:]
	return strings.HasPrefix(l, "docs/") || strings.Contains(l, "/docs/") || strings.HasPrefix(base, "license") ||
		strings.HasPrefix(base, "copying")
}

func testPath(p string) bool {
	l := strings.ToLower(p)
	for _, part := range []string{"test", "spec", "fixture", "testdata", "__snapshots__"} {
		if strings.Contains(l, part) {
			return true
		}
	}
	return false
}

// CheckTypeMatches checks, for a conventional-commit message, that a docs commit changes only documentation and a
// test commit only tests: the type is the reviewer's first clue to what a commit does.
func CheckTypeMatches(msg string, paths []string) []string {
	header, _, _ := strings.Cut(CleanMessage(msg), "\n")
	m := conventional.FindStringSubmatch(header)
	if m == nil {
		return nil
	}
	var fits func(string) bool
	switch m[1] {
	case "docs":
		fits = docsPath
	case "test":
		fits = testPath
	default:
		return nil
	}
	var off []string
	for _, p := range paths {
		if !fits(p) {
			off = append(off, p)
		}
	}
	if len(off) == 0 {
		return nil
	}
	what := map[string]string{"docs": "documentation", "test": "tests"}[m[1]]
	list := strings.Join(off, ", ")
	if len(off) > 3 {
		list = strings.Join(off[:3], ", ") + " and " + strconv.Itoa(len(off)-3) + " more"
	}
	return []string{"a " + m[1] + " commit changes only " + what + ", but this one also changes " + list}
}

// SigningProblem reports why git will not sign the next commit as git.commit.signing asks ("any", "ssh" or
// "gpg"), from the values of commit.gpgsign, gpg.format and user.signingkey. "" when it will.
func SigningProblem(want, gpgsign, format, key string) string {
	if want == "" || want == "off" {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(gpgsign)) {
	case "true", "yes", "on", "1":
	default:
		return "commit.gpgsign is not set, so the commit will not be signed"
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		format = "openpgp"
	}
	wanted := map[string]string{"ssh": "ssh", "gpg": "openpgp"}[want]
	if wanted != "" && format != wanted {
		return "gpg.format is " + format + ", but git.commit.signing asks for " + want + " signatures"
	}
	if format == "ssh" && strings.TrimSpace(key) == "" { // gpg can find a key from the committer's address; ssh cannot
		return "gpg.format is ssh but user.signingkey is empty"
	}
	return ""
}
