package gitx

import (
	"errors"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

// How git reaches a remote is decided by settings that anyone who can write .git/config, or pass 'git -c', can change:
// the address itself, url.*.insteadOf, the ssh command, a proxy, switched-off certificate checks. RemoteAccess reads
// them once; what was read is compared with what a person trusted, and the remote is then asked with exactly what was
// read, so a change made in between has no effect.

// ConfigEntry is one configuration value git uses and the scope it comes from (system, global, local, worktree,
// command).
type ConfigEntry struct {
	Scope, Key, Value string
}

// RemoteAccess is how git reaches a remote.
type RemoteAccess struct {
	Name string
	URL  string // the address git contacts, url.*.insteadOf applied; it may hold a password and is never stored

	entries []ConfigEntry // the settings that matter to reach it, without its address and url.*
}

// configEntries lists the effective configuration, included files among it.
func (r Repo) configEntries() ([]ConfigEntry, error) {
	out, err := r.RunBytes(nil, "config", "--list", "-z", "--show-scope", "--includes")
	if err != nil {
		return nil, Wrap(err)
	}
	f := strings.Split(string(out), "\x00")
	var list []ConfigEntry
	for i := 0; i+1 < len(f); i += 2 {
		k, v, has := strings.Cut(f[i+1], "\n")
		if !has {
			v = "true" // a key without a value
		}
		list = append(list, ConfigEntry{Scope: f[i], Key: k, Value: v})
	}
	return list, nil
}

// splitKey splits section.subsection.name; the subsection may hold dots.
func splitKey(key string) (section, sub, name string) {
	section, rest, _ := strings.Cut(key, ".")
	i := strings.LastIndexByte(rest, '.')
	if i < 0 {
		return section, "", rest
	}
	return section, rest[:i], rest[i+1:]
}

// Remotes lists the configured remotes that have an address, sorted, with how git reaches each.
func (r Repo) Remotes() ([]RemoteAccess, error) {
	all, err := r.configEntries()
	if err != nil {
		return nil, err
	}
	urls := map[string]string{}
	var names []string
	for _, e := range all {
		section, sub, name := splitKey(e.Key)
		if section != "remote" || name != "url" || sub == "" || e.Value == "" {
			continue
		}
		if _, seen := urls[sub]; !seen { // git fetches from the first address
			urls[sub] = e.Value
			names = append(names, sub)
		}
	}
	sort.Strings(names)
	var out []RemoteAccess
	for _, n := range names {
		a := RemoteAccess{Name: n, URL: r.absolute(insteadOf(all, urls[n]))}
		for _, e := range all {
			if reaches(e, n) {
				a.entries = append(a.entries, e)
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// insteadOf applies url.<base>.insteadOf as git does: the longest matching prefix wins, once.
func insteadOf(all []ConfigEntry, url string) string {
	base, longest := "", ""
	for _, e := range all {
		section, sub, name := splitKey(e.Key)
		if section == "url" && name == "insteadof" && strings.HasPrefix(url, e.Value) && len(e.Value) > len(longest) {
			base, longest = sub, e.Value
		}
	}
	return base + url[len(longest):]
}

// absolute makes a relative path of a local remote absolute, since the remote is asked from another directory. A
// file:// address and a path from the root name the same place from everywhere: on Windows, where /c/app is no
// absolute path, git's own shell still reads it as C:/app. A path like \app there is one on the project's drive.
func (r Repo) absolute(url string) string {
	if transport(url) != "local" || schemeAddress.MatchString(url) || filepath.IsAbs(url) || strings.HasPrefix(url, "/") || strings.HasPrefix(url, "~") {
		return url
	}
	if runtime.GOOS == "windows" {
		if strings.HasPrefix(url, `\`) {
			return filepath.VolumeName(r.Dir) + url
		}
		if filepath.VolumeName(url) != "" { // C:app is relative to the folder open on that drive, which nothing records
			return url
		}
	}
	return filepath.Join(r.Dir, filepath.FromSlash(url))
}

// reaches reports whether git needs the setting to reach the remote. safe.* counts only outside the repository, as in
// git: the settings are passed on as if given on the command line, which git trusts more than a repository's file.
func reaches(e ConfigEntry, remote string) bool {
	section, sub, name := splitKey(e.Key)
	switch section {
	case "http", "credential", "ssh", "protocol":
		return true
	case "core":
		return name == "sshcommand" || name == "gitproxy" || name == "askpass"
	case "safe":
		return e.Scope != "local" && e.Scope != "worktree"
	case "remote":
		return sub == remote && (name == "uploadpack" || name == "vcs" || name == "proxy" || name == "proxyauthmethod" || name == "serveroption")
	}
	return false
}

var (
	helperAddress = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9+.-]*::`)
	schemeAddress = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9+.-]*)://([^/?#]*)(.*)$`)
)

// transport names how git talks to an address: https, http, ssh, git, local, or other (a remote helper).
func transport(url string) string {
	if helperAddress.MatchString(url) {
		return "other"
	}
	if m := schemeAddress.FindStringSubmatch(url); m != nil {
		switch s := strings.ToLower(m[1]); s {
		case "https", "http", "git":
			return s
		case "ssh", "git+ssh", "ssh+git":
			return "ssh"
		case "file":
			return "local"
		}
		return "other"
	}
	if runtime.GOOS == "windows" && len(url) > 1 && url[1] == ':' {
		return "local"
	}
	colon, slash := strings.IndexByte(url, ':'), strings.IndexByte(url, '/')
	if colon >= 0 && (slash < 0 || colon < slash) {
		return "ssh" // host:path
	}
	return "local"
}

// QueryPart is the name Settings gives to what follows a question mark in the address. It may be a credential.
const QueryPart = "(the address after its question mark)"

// Transport names how git talks to the remote: https, http, ssh, git, local or other.
func (a RemoteAccess) Transport() string { return transport(a.URL) }

// PublicURL drops what may be a credential from an address: a user name and password (an ssh user stays, since it is
// part of the address) and anything after a question mark.
func PublicURL(url string) string {
	if h := helperAddress.FindString(url); h != "" {
		return h + PublicURL(url[len(h):])
	}
	m := schemeAddress.FindStringSubmatch(url)
	if m == nil {
		return url
	}
	host, rest := m[2], m[3]
	if i := strings.LastIndexByte(host, '@'); i >= 0 {
		user, _, _ := strings.Cut(host[:i], ":")
		host = host[i+1:]
		if transport(url) == "ssh" && user != "" {
			host = user + "@" + host
		}
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	return m[1] + "://" + host + rest
}

// Settings are the settings, besides the address, that decide which server answers for it and whether it is checked,
// by name, without credentials. A setting that cannot matter for the remote's transport is left out, so that changing
// it does not look like a changed remote; a proxy matters only where certificates do not name the server.
func (a RemoteAccess) Settings() map[string]string {
	out := map[string]string{}
	kind := a.Transport()
	web := kind == "https" || kind == "http" || kind == "other"
	unchecked := kind == "http" || kind == "other"
	certificate := func(name string) bool {
		return name == "sslverify" || name == "sslcainfo" || name == "sslcapath" || name == "sslbackend" || name == "schannelusesslcainfo"
	}
	for _, e := range a.entries {
		section, _, name := splitKey(e.Key)
		if section == "http" && certificate(name) && !isTrue(name, e.Value) {
			unchecked = unchecked || web
		}
	}
	for _, e := range a.entries {
		section, sub, name := splitKey(e.Key)
		counts := false
		switch section {
		case "remote":
			counts = name == "uploadpack" || name == "vcs" || (name == "proxy" && unchecked)
		case "http":
			counts = web && certificate(name) && !isTrue(name, e.Value) || unchecked && (name == "proxy" || name == "curloptresolve")
		case "core":
			counts = name == "sshcommand" && (kind == "ssh" || kind == "other") || name == "gitproxy" && (kind == "git" || kind == "other")
		case "ssh":
			counts = kind == "ssh" || kind == "other"
		}
		if !counts {
			continue
		}
		key := section + "." + name
		if sub != "" {
			key = section + "." + PublicURL(sub) + "." + name
		}
		value := PublicURL(e.Value)
		if have, ok := out[key]; ok {
			value = have + "\n" + value
		}
		out[key] = value
	}
	if _, query, has := strings.Cut(a.URL, "?"); has {
		out[QueryPart] = query
	}
	return out
}

// isTrue reports whether the setting only states git's own default of checking certificates.
func isTrue(name, value string) bool {
	switch strings.ToLower(value) {
	case "true", "yes", "on", "1":
		return name == "sslverify"
	}
	return false
}

// Tip asks the remote itself for the commit its branch is at, "" when it has no such branch. r is where and how git
// runs: a directory outside every repository, the program and the environment. Git reads no configuration file; it gets
// the settings of a.
func (a RemoteAccess) Tip(r Repo, branch string) (string, error) {
	entries := append([]ConfigEntry{{Key: "remote." + a.Name + ".url", Value: a.URL}}, a.entries...)
	if a.Transport() == "ssh" && !a.hasSSH(r.Env) {
		// Nobody can answer a prompt here: ssh fails at once instead of waiting.
		entries = append(entries, ConfigEntry{Key: "core.sshCommand", Value: "ssh -o BatchMode=yes"})
	}
	env := []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + devNull, "GIT_CONFIG_COUNT=" + strconv.Itoa(len(entries))}
	for i, e := range entries {
		n := strconv.Itoa(i)
		env = append(env, "GIT_CONFIG_KEY_"+n+"="+e.Key, "GIT_CONFIG_VALUE_"+n+"="+e.Value)
	}
	r.Extra = append(append([]string{}, r.Extra...), env...)
	ref := "refs/heads/" + branch
	out, err := r.Run("ls-remote", "--refs", "--", a.Name, ref)
	if err != nil {
		var ge *Error
		if errors.As(err, &ge) { // git names the address in its messages, with what follows a question mark
			ge.Stderr = strings.ReplaceAll(ge.Stderr, a.URL, PublicURL(a.URL))
			if _, query, has := strings.Cut(a.URL, "?"); has && query != "" {
				ge.Stderr = strings.ReplaceAll(ge.Stderr, "?"+query, "")
			}
		}
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == ref { // the pattern also matches names that end in it
			return f[0], nil
		}
	}
	return "", nil
}

// hasSSH reports whether the person chose the ssh command.
func (a RemoteAccess) hasSSH(env []string) bool {
	for _, e := range a.entries {
		if e.Key == "core.sshcommand" || e.Key == "ssh.variant" {
			return true
		}
	}
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_SSH=") || strings.HasPrefix(kv, "GIT_SSH_COMMAND=") {
			return true
		}
	}
	return false
}
