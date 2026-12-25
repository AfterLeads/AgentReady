package engine

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/eventlog"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/hooks"
	"github.com/afterleads/agentready/internal/platform"
	"github.com/afterleads/agentready/internal/vault"
)

// A protected branch follows a remote only when the remote itself says so. The remote-tracking refs, the remote's
// address and the settings that reach it are files of the repository, which an agent can write; so a tracking ref is
// only a hint which remote to ask, the remote is asked with 'git ls-remote', and it is the remote a person trusted:
// its address and settings are recorded in the user's folder, outside the repository, sealed with the approval key.
// What a remote confirmed is kept in the vault, sealed too, so that it is asked once.

const (
	// askTimeout bounds one question to a remote: a git command waits for it.
	askTimeout = 15 * time.Second

	remotesDir     = "remotes"                      // in the user's folder: one trust record per repository
	remoteTipsFile = "state/cache/remote-tips.json" // in the vault: the tips remotes confirmed
	maxRemoteTips  = 20                             // kept per branch; an older one is asked for again
)

// trustRecord is what a person trusts for one repository on this machine: its remotes, and the program and
// environment they are asked with, so that a PATH, a home folder or a git variable given to one command cannot put
// another server or another program in their place.
type trustRecord struct {
	V       int                      `json:"v"`
	ID      string                   `json:"id"`    // random; salts the hashes and binds the confirmed tips to this record
	Repo    string                   `json:"repo"`  // the common git directory
	Vault   string                   `json:"vault"` // the hash of the worklog's first event: finds the record of a moved project
	Git     []string                 `json:"git"`   // git programs, the first that exists is used
	Env     map[string]string        `json:"env"`   // the variables that are set to these values
	Keep    map[string]string        `json:"keep"`  // variable → hash: passed on only with the value it had
	Remotes map[string]trustedRemote `json:"remotes"`
	MAC     string                   `json:"mac"`
}

// trustedRemote is one remote as it was when it was trusted. Neither the address nor the settings hold a credential.
type trustedRemote struct {
	URL      string            `json:"url"`
	Settings map[string]string `json:"settings,omitempty"` // name → hash
	At       string            `json:"at"`
	By       string            `json:"by"` // first use, or human
}

// remoteTip is a tip a trusted remote confirmed.
type remoteTip struct {
	Branch string `json:"branch"`
	Commit string `json:"commit"`
	Remote string `json:"remote"`
	At     string `json:"at"`
	MAC    string `json:"mac"`
}

// remoteState is what one command learned about the remotes.
type remoteState struct {
	loaded bool
	rec    *trustRecord
	why    string // why there is no record to go by
	tried  bool   // the first use was looked at: a record exists now, or only a person can make one
	asked  map[string]remoteAnswer
	doubts map[string]*doubt   // remote, branch and commit → why the remote does not vouch for it
	tips   map[string][]string // branch → the tips confirmed by this command, whether or not they could be kept
}

type remoteAnswer struct {
	tip string
	err *core.Error
}

// doubt is why no remote vouches for a commit.
type doubt struct {
	Remote string
	Text   string      // for a sentence
	Err    *core.Error // the refusal that says how to go on; nil when the remote answered and has something else
	Open   bool        // nothing is known against the commit: the remote gave no usable answer
}

func seal(key []byte, parts ...string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(m.Sum(nil))
}

func (r *trustRecord) seal(key []byte) (string, error) {
	c := *r
	c.MAC = ""
	b, err := json.Marshal(c) // map keys are sorted
	if err != nil {
		return "", err
	}
	return seal(key, "agentready.remotes.v1", string(b)), nil
}

func (r *trustRecord) hash(name, value string) string {
	s := sha256.Sum256([]byte(r.ID + "\x00" + name + "\x00" + value))
	return hex.EncodeToString(s[:16])
}

func (t remoteTip) seal(key []byte, record string) string {
	return seal(key, "agentready.remote-tip.v1", record, t.Branch, t.Commit, t.Remote, t.At)
}

// trustPath is the file of this repository's trust record.
func (e *Engine) trustPath() (string, error) {
	common, err := e.commonDir()
	if err != nil {
		return "", err
	}
	dir, err := platform.UserDir()
	if err != nil {
		return "", err
	}
	s := sha256.Sum256([]byte(sameFolder(common)))
	return filepath.Join(dir, remotesDir, hex.EncodeToString(s[:16])+".json"), nil
}

// sameFolder folds the case of a path where one folder can be reached under names that differ only in case.
func sameFolder(p string) string {
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		return strings.ToLower(p)
	}
	return p
}

func (e *Engine) commonDir() (string, error) {
	common, err := e.Repo.CommonDir()
	if err != nil {
		return "", err
	}
	return platform.Canonical(common), nil
}

func readTrust(path string, key []byte) (*trustRecord, error) {
	raw, err := platform.ReadFile(path, 1<<20)
	if err != nil {
		return nil, err
	}
	var r trustRecord
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	want, err := r.seal(key)
	if err != nil {
		return nil, err
	}
	if !hmac.Equal([]byte(want), []byte(r.MAC)) {
		return nil, errors.New("its seal does not match")
	}
	return &r, nil
}

func (r *trustRecord) write(path string, key []byte) error {
	mac, err := r.seal(key)
	if err != nil {
		return err
	}
	r.MAC = mac
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return platform.WritePrivate(path, append(b, '\n'))
}

// trust returns this repository's trust record, or why there is none.
func (e *Engine) trust() (*trustRecord, string) {
	if e.remotes.loaded {
		return e.remotes.rec, e.remotes.why
	}
	e.remotes.rec, e.remotes.why = e.loadTrust()
	e.remotes.loaded = true
	return e.remotes.rec, e.remotes.why
}

func (e *Engine) loadTrust() (*trustRecord, string) {
	path, err := e.trustPath()
	if err != nil {
		return nil, err.Error()
	}
	key, err := e.approvalKey(false)
	if err != nil {
		if platform.Exists(path) {
			return nil, "the record of the trusted remotes cannot be read (" + err.Error() + ")"
		}
		return nil, "no remote was trusted on this machine yet"
	}
	if platform.Exists(path) {
		rec, err := readTrust(path, key)
		if err != nil {
			return nil, "the record of the trusted remotes cannot be used (" + err.Error() + ")"
		}
		if common, err := e.commonDir(); err != nil || sameFolder(rec.Repo) != sameFolder(common) { // sealed, but put here by someone
			return nil, "the record of the trusted remotes belongs to another project (" + rec.Repo + ")"
		}
		return rec, ""
	}
	if rec := e.movedTrust(path, key); rec != nil {
		return rec, ""
	}
	return nil, "no remote was trusted on this machine yet"
}

// movedTrust finds the record of a project whose folder was renamed or moved: the same vault, and nothing left at the
// old place. The record then follows the project.
func (e *Engine) movedTrust(path string, key []byte) *trustRecord {
	id := e.vaultID()
	entries, err := platform.ListDir(filepath.Dir(path))
	if err != nil || id == "" {
		return nil
	}
	for _, d := range entries {
		old := filepath.Join(filepath.Dir(path), d.Name())
		rec, err := readTrust(old, key)
		if err != nil || rec.Vault != id || platform.Exists(rec.Repo) {
			continue
		}
		common, err := e.commonDir()
		if err != nil {
			return nil
		}
		rec.Repo = common
		if rec.write(path, key) != nil {
			return nil
		}
		_ = platform.Remove(old)
		return rec
	}
	return nil
}

var errFound = errors.New("found")

// vaultID is the hash of the worklog's first event.
func (e *Engine) vaultID() string {
	id := ""
	_ = e.Log.Each(func(ev eventlog.Event) error {
		id = ev.Hash
		return errFound
	})
	return id
}

// trustedBefore reports whether a trust record was ever made for this project. The snapshot is a cache someone may
// have edited, so the worklog is asked too.
func (e *Engine) trustedBefore() bool {
	if len(e.State.Remotes) > 0 {
		return true
	}
	return errors.Is(e.Log.Each(func(ev eventlog.Event) error {
		if ev.Type == "remote.trusted" {
			return errFound
		}
		return nil
	}), errFound)
}

// trustOnFirstUse records the remotes as they are when nothing was ever recorded for this repository: by init, or at
// the first change after an update of a project that had no record. From then on only a person changes the record. A record that cannot be written is no failure: the remotes are then not trusted, and the
// refusal of the first pull says so.
func (e *Engine) trustOnFirstUse(t *Tx) error {
	if len(e.State.Remotes) > 0 || e.remotes.tried {
		return nil // recorded before, here or on another machine
	}
	if rec, _ := e.trust(); rec != nil {
		return nil
	}
	e.remotes.tried = true
	views, ok := e.recordFirstUse()
	if !ok {
		return nil
	}
	if !e.InHook && e.State.Hooks != "" {
		e.pinShims() // the shims of an older version name neither the user's folder nor the git program
	}
	return e.emitTrusted(t, views, "first use")
}

// recordFirstUse writes the first trust record; ok is false when there was one before or it cannot be written.
func (e *Engine) recordFirstUse() (views []RemoteView, ok bool) {
	path, err := e.trustPath()
	if err != nil || platform.Exists(path) || e.trustedBefore() {
		return nil, false
	}
	rec, views, err := e.renewTrust()
	if err != nil {
		return nil, false
	}
	return views, e.writeTrust(rec, views, "first use") == nil
}

// firstUse lets a command that asks a remote before it changed anything record the remotes first, which every change
// does by itself. Git commands of the engine leave it to the engine that runs them, which may hold the lock.
func (e *Engine) firstUse() {
	if rec, _ := e.trust(); rec != nil || e.remotes.tried || e.getenv(InEngineEnv) != "" {
		return
	}
	exempt, wait := e.PolicyExempt, e.lockSeconds
	e.PolicyExempt, e.lockSeconds = true, min(int(e.lockWait()/time.Second), HookLockWait)
	_ = e.MutateDuringStop("record the remotes", func(*Tx) error { return nil })
	e.PolicyExempt, e.lockSeconds = exempt, wait
}

// renewTrust prepares a trust record with the program and environment of this moment, and lists the configured
// remotes beside what was trusted before. Nothing is written yet.
func (e *Engine) renewTrust() (*trustRecord, []RemoteView, error) {
	common, err := e.commonDir()
	if err != nil {
		return nil, nil, err
	}
	rec := &trustRecord{V: 1, Repo: common, Vault: e.vaultID(), Git: gitPrograms(), Env: map[string]string{}, Keep: map[string]string{}, Remotes: map[string]trustedRemote{}}
	if old, _ := e.trust(); old != nil {
		rec.ID = old.ID
		for n, r := range old.Remotes {
			rec.Remotes[n] = r
		}
	} else {
		b := make([]byte, 16)
		if _, err := (core.SystemRandom{}).Read(b); err != nil {
			return nil, nil, core.Internal(err)
		}
		rec.ID = hex.EncodeToString(b)
	}
	for _, kv := range platform.Environ() {
		k, v := splitVar(kv)
		switch {
		case fixedVars[k]:
			rec.Env[k] = v
		case watchedVar(k) && !commandVar(k):
			rec.Keep[k] = rec.hash(k, v)
		}
	}
	views, err := e.compareWith(rec)
	return rec, views, err
}

// writeTrust writes the record with the given remotes as they were read.
func (e *Engine) writeTrust(rec *trustRecord, views []RemoteView, by string) error {
	key, err := e.approvalKey(true)
	if err != nil {
		return err
	}
	path, err := e.trustPath()
	if err != nil {
		return err
	}
	for _, v := range views {
		rec.Remotes[v.Name] = trustedRemote{URL: v.URL, Settings: rec.settings(v.access), At: e.Stamp(), By: by}
	}
	if err := rec.write(path, key); err != nil {
		return core.M("AR-E0106", "{path}", path, "{reason}", err.Error())
	}
	e.remotes = remoteState{loaded: true, rec: rec, tried: true} // answers given under the old record do not count
	return nil
}

func (e *Engine) emitTrusted(t *Tx, views []RemoteView, by string) error {
	for _, v := range views {
		if err := t.Emit(eventlog.Event{Type: "remote.trusted", Subject: map[string]string{"remote": v.Name},
			Data: map[string]any{"url": v.URL, "was": v.Was, "settings": sortedKeys(v.access.Settings()), "by": by}}); err != nil {
			return err
		}
	}
	return nil
}

func (r *trustRecord) settings(a gitx.RemoteAccess) map[string]string {
	out := map[string]string{}
	for k, v := range a.Settings() {
		out[k] = r.hash(k, v)
	}
	return out
}

// gitPrograms are the git programs to ask with, best first: the one git itself names as its own, which a wrapper on the
// PATH does not change, then the one on the PATH, which outlives an update that moves the former. On Windows the
// order is the other way round, because only the program on the PATH finds the ssh and sh that come with git.
func gitPrograms() []string {
	var out []string
	name := "git"
	if runtime.GOOS == "windows" {
		name = "git.exe"
	}
	if dir, err := (gitx.Repo{}).Run("--exec-path"); err == nil {
		if p := filepath.Join(filepath.FromSlash(dir), name); platform.Exists(p) {
			out = append(out, p)
		}
	}
	if p, err := platform.LookPath(gitx.Program()); err == nil {
		if p, err = platform.Abs(p); err == nil && !contains(out, p) {
			out = append(out, p)
		}
	}
	if runtime.GOOS == "windows" {
		slices.Reverse(out)
	}
	return out
}

// fixedVars decide which programs and which configuration of the user git finds.
var fixedVars = map[string]bool{"PATH": true, "HOME": true, "USERPROFILE": true, "HOMEDRIVE": true, "HOMEPATH": true, "XDG_CONFIG_HOME": true}

// watchedVar names the variables that can change which server answers, whether it is checked, or what runs in its
// place. They are passed on only with the value they had when the remotes were trusted.
func watchedVar(k string) bool {
	switch k {
	case "GIT_ASKPASS", "GIT_TERMINAL_PROMPT":
		return false // how git asks for a password, not whom
	case "SSL_CERT_FILE", "SSL_CERT_DIR", "NIX_SSL_CERT_FILE", "CURL_CA_BUNDLE", "CURL_HOME", "OPENSSL_CONF", "OPENSSL_MODULES", "OPENSSL_ENGINES", "BASH_ENV", "ENV", "SHELLOPTS", "BASHOPTS":
		return true
	}
	for _, p := range []string{"GIT_", "LD_", "DYLD_", "BASH_FUNC_"} {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return proxyVar(k)
}

// commandVar names the variables git sets for one command and its hooks ('git -c' among them); they are never recorded.
func commandVar(k string) bool {
	switch k {
	case "GIT_CONFIG_PARAMETERS", "GIT_EXEC_PATH", "GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_PREFIX", "GIT_OBJECT_DIRECTORY",
		"GIT_ALTERNATE_OBJECT_DIRECTORIES", "GIT_QUARANTINE_PATH", "GIT_REFLOG_ACTION":
		return true
	}
	return strings.HasPrefix(k, "GIT_TRACE") || strings.HasPrefix(k, "GIT_INTERNAL")
}

func proxyVar(k string) bool {
	switch strings.ToLower(k) {
	case "http_proxy", "https_proxy", "all_proxy", "no_proxy":
		return true
	}
	return false
}

// splitVar splits NAME=value; Windows names compare without regard to case.
func splitVar(kv string) (string, string) {
	i := strings.IndexByte(kv, '=')
	if i <= 0 {
		return "", ""
	}
	k := kv[:i]
	if runtime.GOOS == "windows" {
		k = strings.ToUpper(k)
	}
	return k, kv[i+1:]
}

// asker is git as the record says it runs: outside every repository, so that it reads no repository's settings.
func (r *trustRecord) asker(checked bool) (gitx.Repo, error) {
	prog := ""
	for _, p := range r.Git {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			prog = p
			break
		}
	}
	if prog == "" {
		return gitx.Repo{}, errors.New("the git program recorded with the remotes is gone (" + strings.Join(r.Git, ", ") + "); a person records it again with 'agentready remote trust'")
	}
	dir, err := platform.UserDir()
	if err != nil {
		return gitx.Repo{}, err
	}
	env := []string{}
	for _, k := range sortedKeys(r.Env) {
		env = append(env, k+"="+r.Env[k])
	}
	for _, kv := range platform.Environ() {
		k, v := splitVar(kv)
		if k == "" || fixedVars[k] {
			continue
		}
		// Certificates name the server a proxy leads to, so a proxy that changes with the network does no harm there.
		if watchedVar(k) && (!checked || !proxyVar(k)) && r.Keep[k] != r.hash(k, v) {
			continue
		}
		env = append(env, kv)
	}
	return gitx.Repo{Dir: dir, Git: prog, Env: append(env, "GIT_CEILING_DIRECTORIES="+filepath.Dir(dir)), Timeout: askTimeout}, nil
}

// RemoteView is a configured remote and whether it is the one that was trusted.
type RemoteView struct {
	Name    string   `json:"name"`
	URL     string   `json:"url"`
	State   string   `json:"state"`             // trusted, changed, new
	Trust   string   `json:"trust,omitempty"`   // the command a person trusts it with
	Was     string   `json:"was,omitempty"`     // the trusted address, when it is another one
	Changed []string `json:"changed,omitempty"` // the settings that differ, by name
	At      string   `json:"trusted_at,omitempty"`

	access gitx.RemoteAccess
}

// UntrustedRemotes lists the configured remotes that are not as they were trusted: protected branches do not follow
// them until a person runs 'agentready remote trust'.
func (e *Engine) UntrustedRemotes() []RemoteView {
	out := []RemoteView{}
	if e.State.Hooks == "" {
		return out
	}
	views, err := e.compareRemotes()
	if err != nil {
		return out
	}
	for _, v := range views {
		if v.State != "trusted" {
			v.Trust = "agentready remote trust " + core.ShellArg(v.Name)
			out = append(out, v)
		}
	}
	return out
}

// compareRemotes compares each configured remote with the record.
func (e *Engine) compareRemotes() ([]RemoteView, error) {
	rec, _ := e.trust()
	if rec == nil {
		var err error
		if rec, _, err = e.renewTrust(); err != nil {
			return nil, err
		}
	}
	return e.compareWith(rec)
}

// compareWith reads how git reaches each configured remote, with the program and environment of the record, and
// compares it with the record. The list is sorted by name.
func (e *Engine) compareWith(rec *trustRecord) ([]RemoteView, error) {
	as, err := rec.asker(false)
	if err != nil {
		return nil, err
	}
	as.Dir = e.Repo.Dir
	list, err := as.Remotes()
	if err != nil {
		return nil, err
	}
	out := []RemoteView{}
	for _, a := range list {
		v := RemoteView{Name: a.Name, URL: gitx.PublicURL(a.URL), State: "new", access: a}
		if t, ok := rec.Remotes[a.Name]; ok {
			v.State, v.At = "trusted", t.At
			if t.URL != v.URL {
				v.State, v.Was = "changed", t.URL
			}
			now := rec.settings(a)
			for k := range now {
				if t.Settings[k] != now[k] {
					v.Changed = append(v.Changed, k)
				}
			}
			for k := range t.Settings {
				if _, still := now[k]; !still {
					v.Changed = append(v.Changed, k)
				}
			}
			sort.Strings(v.Changed)
			if len(v.Changed) > 0 {
				v.State = "changed"
			}
		}
		out = append(out, v)
	}
	return out, nil
}

// difference says in words how a remote differs from the trusted one.
func (v RemoteView) difference() string {
	var parts []string
	if v.Was != "" {
		parts = append(parts, "its address was "+v.Was+" and is now "+v.URL)
	}
	if len(v.Changed) > 0 {
		parts = append(parts, "the git setting "+strings.Join(v.Changed, ", ")+" changed")
	}
	if v.State == "new" {
		parts = append(parts, "it was added since ("+v.URL+")")
	}
	return strings.Join(parts, "; ")
}

// askRemote asks a trusted remote for the tip of its branch; "" means it has no such branch. The answer is used again
// within the command; again reports that it was.
func (e *Engine) askRemote(remote, branch string) (tip string, err *core.Error, again bool) {
	k := remote + "\x00" + branch
	if a, ok := e.remotes.asked[k]; ok {
		return a.tip, a.err, true
	}
	tip, err = e.askRemoteNow(remote, branch)
	if e.remotes.asked == nil {
		e.remotes.asked = map[string]remoteAnswer{}
	}
	e.remotes.asked[k] = remoteAnswer{tip, err}
	return tip, err, false
}

func (e *Engine) askRemoteNow(remote, branch string) (string, *core.Error) {
	e.firstUse()
	rec, why := e.trust()
	untrusted := func(why string) *core.Error {
		return core.M("AR-E1020", "{remote}", remote, "{arg}", core.ShellArg(remote), "{branch}", branch, "{why}", why)
	}
	if rec == nil {
		return "", untrusted(why)
	}
	silent := func(reason string) *core.Error {
		return core.M("AR-E1021", "{remote}", remote, "{branch}", branch, "{reason}", reason)
	}
	views, err := e.compareRemotes()
	if err != nil {
		return "", silent(firstLine(err.Error()))
	}
	i := sort.Search(len(views), func(i int) bool { return views[i].Name >= remote })
	if i == len(views) || views[i].Name != remote {
		return "", untrusted("it is no longer configured")
	}
	v := views[i]
	if v.State != "trusted" {
		return "", untrusted(v.difference())
	}
	as, err := rec.asker(v.access.Transport() == "https" && !v.unchecked())
	if err != nil {
		return "", silent(err.Error())
	}
	tip, err := v.access.Tip(as, branch)
	if err != nil {
		var ge *gitx.Error
		reason := firstLine(err.Error())
		if errors.As(err, &ge) {
			reason = gitx.Reason(ge.Stderr)
		}
		if v.access.Transport() == "ssh" && (e.getenv("GIT_SSH_COMMAND") != "" || e.getenv("GIT_SSH") != "") {
			reason += "; GIT_SSH_COMMAND and GIT_SSH count only with the value they had when " + remote + " was trusted: a person records it with 'agentready remote trust', or puts it in the git setting core.sshCommand"
		}
		return "", silent(reason)
	}
	return tip, nil
}

// unchecked reports whether certificate checks are loosened for the remote.
func (v RemoteView) unchecked() bool {
	for k := range v.access.Settings() {
		if strings.HasPrefix(k, "http.") {
			return true
		}
	}
	return false
}

// remoteTips are the tips of the branch that a trusted remote confirmed and whose seal holds.
func (e *Engine) remoteTips(branch string) []string {
	out := append([]string{}, e.remotes.tips[branch]...)
	rec, _ := e.trust()
	key, err := e.approvalKey(false)
	if rec == nil || err != nil {
		return out
	}
	var all []remoteTip
	if ok, err := e.V.ReadJSON(remoteTipsFile, &all); err != nil || !ok {
		return out
	}
	for _, t := range all {
		if t.Branch == branch && hmac.Equal([]byte(t.MAC), []byte(t.seal(key, rec.ID))) {
			out = append(out, t.Commit)
		}
	}
	return out
}

// keepTip remembers a confirmed tip. Failing to is no error: the remote is asked again.
func (e *Engine) keepTip(remote, branch, commit string) {
	if e.remotes.tips == nil {
		e.remotes.tips = map[string][]string{}
	}
	e.remotes.tips[branch] = append(e.remotes.tips[branch], commit)
	rec, _ := e.trust()
	key, err := e.approvalKey(false)
	if rec == nil || err != nil {
		return
	}
	var all []remoteTip
	_, _ = e.V.ReadJSON(remoteTipsFile, &all)
	t := remoteTip{Branch: branch, Commit: commit, Remote: remote, At: e.Stamp()}
	t.MAC = t.seal(key, rec.ID)
	kept, n := []remoteTip{t}, 1
	for _, o := range all {
		if o.Branch == branch {
			if o.Commit == commit || n == maxRemoteTips {
				continue
			}
			n++
		}
		kept = append(kept, o)
	}
	_ = e.V.WriteJSON(remoteTipsFile, kept) // newest first
}

// resealTrust reads the trust records of every project and this project's confirmed tips under the old key and returns
// the function that seals them with the next one. What the old key did not seal stays as it is.
func (e *Engine) resealTrust(old []byte) func(next []byte) {
	recs := map[string]*trustRecord{}
	var tips []remoteTip
	if dir, err := platform.UserDir(); err == nil && old != nil {
		entries, _ := platform.ListDir(filepath.Join(dir, remotesDir))
		for _, d := range entries {
			p := filepath.Join(dir, remotesDir, d.Name())
			if rec, err := readTrust(p, old); err == nil {
				recs[p] = rec
			}
		}
	}
	rec, _ := e.trust()
	if rec != nil && old != nil {
		var all []remoteTip
		_, _ = e.V.ReadJSON(remoteTipsFile, &all)
		for _, t := range all {
			if hmac.Equal([]byte(t.MAC), []byte(t.seal(old, rec.ID))) {
				tips = append(tips, t)
			}
		}
	}
	return func(next []byte) {
		for _, p := range sortedKeys(recs) {
			_ = recs[p].write(p, next)
		}
		if len(tips) > 0 {
			for i := range tips {
				tips[i].MAC = tips[i].seal(next, rec.ID)
			}
			_ = e.V.WriteJSON(remoteTipsFile, tips)
		}
		e.remotes = remoteState{}
	}
}

// hints are the remotes whose tracking ref of the branch holds the commit, git.remote first. The refs are files
// anyone can write: they say whom to ask, never the answer.
func (e *Engine) hints(branch, commit string) []string {
	out, err := e.Work.Genuine().Run("for-each-ref", "--format=%(refname)", "--contains="+commit, "refs/remotes/*/"+branch)
	if err != nil {
		return nil
	}
	var list []string
	for _, ref := range strings.Fields(out) {
		list = append(list, strings.TrimSuffix(strings.TrimPrefix(ref, "refs/remotes/"), "/"+branch))
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i] == e.Cfg.Git.Remote && list[j] != e.Cfg.Git.Remote })
	return list
}

func (e *Engine) hasCommit(oid string) bool {
	ok, _ := e.Work.Ok("cat-file", "-e", oid+"^{commit}")
	return ok
}

// vouched reports whether a trusted remote has the branch at the commit, or further on. A remote whose answer is
// remembered is not asked. fetch lets the engine bring in the objects of a tip that is not here yet (never in a hook).
func (e *Engine) vouched(branch, commit string, fetch bool) (bool, *doubt) {
	if tips := e.remoteTips(branch); len(tips) > 0 && e.hasCommit(commit) {
		args := []string{"rev-list", "--max-count=1", "--ignore-missing", commit}
		for _, tip := range tips {
			args = append(args, "^"+tip)
		}
		if left, err := e.Work.Genuine().Run(args...); err == nil && left == "" {
			return true, nil
		}
	}
	var first *doubt
	for _, remote := range e.hints(branch, commit) {
		d := e.vouches(remote, branch, commit, fetch)
		if d == nil {
			return true, nil
		}
		if first == nil {
			first = d
		}
	}
	return false, first
}

// vouches asks one remote; nil means that it has the commit on the branch, and its tip is remembered. fetch is as in
// vouched.
func (e *Engine) vouches(remote, branch, commit string, fetch bool) *doubt {
	k := remote + "\x00" + branch + "\x00" + commit
	if d := e.remotes.doubts[k]; d != nil {
		return d
	}
	tip, err, again := e.askRemote(remote, branch)
	d := e.settles(remote, branch, commit, tip, err, fetch)
	if d != nil && again && err == nil { // the answer is older than what this command fetched since
		delete(e.remotes.asked, remote+"\x00"+branch)
		tip, err, _ = e.askRemote(remote, branch)
		d = e.settles(remote, branch, commit, tip, err, fetch)
	}
	if d == nil {
		e.keepTip(remote, branch, tip)
		return nil
	}
	if e.remotes.doubts == nil {
		e.remotes.doubts = map[string]*doubt{}
	}
	e.remotes.doubts[k] = d
	return d
}

// settles judges a remote's answer about a commit; nil means that the remote has it on the branch.
func (e *Engine) settles(remote, branch, commit, tip string, err *core.Error, fetch bool) *doubt {
	switch {
	case err != nil:
		return &doubt{Remote: remote, Text: err.What + " (" + err.Why + ")", Err: err, Open: err.Code == "AR-E1021"}
	case tip == commit:
		return nil
	case tip == "":
		return &doubt{Remote: remote, Text: remote + " itself has no branch " + branch + ": the local " + remote + "/" + branch + " is out of date or was changed here"}
	}
	if !e.hasCommit(tip) && fetch {
		_, _ = e.Repo.Run("fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--refmap=", "--", remote, "refs/heads/"+branch)
	}
	if !e.hasCommit(tip) {
		return &doubt{Remote: remote, Text: remote + " has moved on to " + gitx.ShortOid(tip) + ", which is not here yet", Open: true,
			Err: core.M("AR-E1022", "{remote}", remote, "{branch}", branch, "{tip}", gitx.ShortOid(tip))}
	}
	if ok, _ := e.Work.Genuine().IsAncestor(commit, tip); ok {
		return nil
	}
	return &doubt{Remote: remote, Text: remote + " itself has " + branch + " at " + gitx.ShortOid(tip) + ", which does not contain it: the local " + remote + "/" + branch + " is out of date or was changed here"}
}

// AskAboutProtected asks the remotes about every commit on a protected branch that nothing recorded here explains, and
// returns what stays unconfirmed because a remote gave no answer. Session start calls it before it takes the lock:
// ScanProtected then finds the answers.
func (e *Engine) AskAboutProtected() []string {
	var out []string
	for _, v := range e.protectedViolations(e.protectedBranches()) {
		if v.Open != nil {
			out = append(out, v.Cause)
		}
	}
	return out
}

// followRemote fast-forwards a branch to its remote-tracking ref after a fetch. For a protected branch the remote is
// asked first, so that the refusal is the engine's own; the hook then finds the answer remembered.
func (e *Engine) followRemote(place gitx.Repo, remote, branch string) (bool, error) {
	target := "refs/remotes/" + remote + "/" + branch
	if e.protected(branch) {
		cur, here, err := e.Repo.RevParse("refs/heads/" + branch)
		if err != nil {
			return false, err
		}
		tip, there, err := e.Repo.RevParse(target)
		if err != nil {
			return false, err
		}
		if here && there && cur != tip {
			if ff, _ := e.Repo.Genuine().IsAncestor(cur, tip); ff {
				if ok, d := e.vouched(branch, tip, true); !ok {
					return false, d.refusal(branch, tip)
				}
			}
		}
	}
	return place.FastForward(branch, target)
}

// refusal is the error for a branch that must not move to the commit; d is nil when no tracking ref even hints at a
// remote.
func (d *doubt) refusal(branch, commit string) error {
	if d != nil && d.Err != nil {
		return d.Err
	}
	if d == nil {
		return core.M("AR-E0956", "{what}", "moving the protected branch "+branch+" to "+gitx.ShortOid(commit), "{why}", "no remote has it",
			"{do}", "work on a feature branch and merge with 'agentready merge'")
	}
	return core.M("AR-E0956", "{what}", "moving the protected branch "+branch+" to "+gitx.ShortOid(commit), "{why}", d.Text,
		"{do}", "run 'git fetch "+d.Remote+"' to put "+d.Remote+"/"+branch+" right, and find out where the commit came from; work on a feature branch and merge with 'agentready merge'")
}

// HasOwnVault reports whether the repository at dir has a vault in its usual place.
func HasOwnVault(dir string) bool {
	_, v, err := vault.Locate(dir, "")
	return err == nil && v != "" && platform.IsDir(v)
}

func init() {
	DoctorChecks = append(DoctorChecks, func(e *Engine, _ bool) []Check {
		views, err := e.compareRemotes()
		if err != nil {
			return []Check{{Name: "remotes", Result: "warn", Detail: firstLine(err.Error()), Do: "agentready remote trust (a person, in their own terminal)"}}
		}
		rec, why := e.trust()
		var out []Check
		for _, v := range views {
			c := Check{Name: "remote " + v.Name, Result: "ok", Detail: v.URL + " is the address that was trusted"}
			if v.State != "trusted" {
				if rec != nil {
					why = v.difference()
				}
				c.Result, c.Detail = "warn", "protected branches do not follow it: "+why
				c.Do = "if the address is right, a person runs in their own terminal: agentready remote trust " + core.ShellArg(v.Name)
			}
			out = append(out, c)
		}
		for _, b := range e.protectedBranches() { // without asking a remote: doctor needs no network
			tip, ok, err := e.Work.RevParse("refs/heads/" + b)
			if err != nil || !ok {
				continue
			}
			if c := e.unexplained(b, hooks.PushUpdate{LocalOid: tip, RemoteOid: strings.Repeat("0", len(tip))}); c != "" {
				out = append(out, Check{Name: "protected branch " + b, Result: "warn", Detail: "nothing recorded here accounts for the commit " + gitx.ShortOid(c) + " on it",
					Do: "agentready resume --check (asks the remote)"})
			}
		}
		return out
	})
}

// --- the command -----------------------------------------------------------------------------------------------------

// RemoteTrust is what 'remote trust' is about to record: the remotes as they were read for the person to see. A
// change made to the configuration while the person decides is not recorded.
type RemoteTrust struct {
	Remotes []RemoteView `json:"remotes"`
	Answers []string     `json:"answers"` // what each remote said when it was asked afterwards

	rec *trustRecord
}

// PlanRemoteTrust reads the named remote, or every configured one.
func (e *Engine) PlanRemoteTrust(name string) (*RemoteTrust, error) {
	rec, views, err := e.renewTrust()
	if err != nil {
		return nil, err
	}
	p := &RemoteTrust{rec: rec, Remotes: []RemoteView{}, Answers: []string{}}
	for _, v := range views {
		if name == "" || v.Name == name {
			p.Remotes = append(p.Remotes, v)
		}
	}
	if len(p.Remotes) == 0 {
		if name == "" {
			name = e.Cfg.Git.Remote
		}
		return nil, core.M("AR-E1023", "{remote}", name)
	}
	return p, nil
}

// Text shows a person what they are about to trust.
func (p *RemoteTrust) Text() string {
	var b strings.Builder
	b.WriteString("Protected branches will follow these remotes: a pull may move them to what the remote has.\n")
	for _, v := range p.Remotes {
		b.WriteString("\n  " + v.Name + "  " + v.URL + "\n")
		switch v.State {
		case "trusted":
			b.WriteString("    trusted since " + v.At + ", unchanged\n")
		case "changed":
			if v.Was != "" {
				b.WriteString("    trusted until now: " + v.Was + "\n")
			}
		default:
			b.WriteString("    not trusted yet\n")
		}
		settings, show := v.access.Settings(), v.Changed
		if v.State == "new" {
			show = sortedKeys(settings)
		}
		for _, k := range show {
			value, set := settings[k]
			switch {
			case !set:
				value = "no longer set"
			case k == gitx.QueryPart:
				value = "set, not shown because it may be a password"
			}
			b.WriteString("    git setting " + k + ": " + strings.ReplaceAll(value, "\n", ", ") + "\n")
		}
	}
	return b.String()
}

// TrustRemotes records what the person confirmed and asks each remote once, so that a remote that cannot be asked
// shows now and not at the next pull. The caller has proved the human channel.
func (e *Engine) TrustRemotes(p *RemoteTrust) error {
	err := e.MutateDuringStop("remote trust", func(t *Tx) error {
		if err := e.writeTrust(p.rec, p.Remotes, "human"); err != nil {
			return err
		}
		if err := e.emitTrusted(t, p.Remotes, "human"); err != nil {
			return err
		}
		var names []string
		for _, v := range p.Remotes {
			names = append(names, v.Name)
		}
		t.Commit("remote trust: " + strings.Join(names, ", "))
		return nil
	})
	if err != nil {
		return err
	}
	branch := e.defaultBase()
	for _, v := range p.Remotes {
		tip, aerr, _ := e.askRemote(v.Name, branch)
		switch {
		case aerr != nil:
			p.Answers = append(p.Answers, aerr.What+": "+aerr.Why)
		case tip == "":
			p.Answers = append(p.Answers, v.Name+" answers; it has no branch "+branch+" yet")
		default:
			p.Answers = append(p.Answers, v.Name+" answers; its "+branch+" is at "+gitx.ShortOid(tip))
		}
	}
	return nil
}
