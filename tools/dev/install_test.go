package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The tests of the install scripts never see the person's own home folder, PATH or registry: every run of install.sh
// gets a home folder and an environment of its own, and testdata/install_test.ps1 says how it keeps away from them.

const pathMark = "# added by the AgentReady installer"

// standIn is a release whose program is a two-line script: these tests are about where it goes and who finds it.
func standIn(t *testing.T, version, system string) string {
	t.Helper()
	return standInBody(t, version, system, "#!/bin/sh\necho agentready "+version+"\n")
}

func standInBody(t *testing.T, version, system, body string) string {
	t.Helper()
	dir := t.TempDir()
	name := fmt.Sprintf("agentready_%s_%s_%s", version, system, runtime.GOARCH)
	f, err := os.Create(filepath.Join(dir, name+".tar.gz"))
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.New()
	gz := gzip.NewWriter(multiWriter{f, sum})
	tw := tar.NewWriter(gz)
	for _, h := range []*tar.Header{{Name: name + "/", Typeflag: tar.TypeDir, Mode: 0o755},
		{Name: name + "/agentready", Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(body))}} {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, c := range []interface{ Close() error }{tw, gz, f} {
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
	writeTest(t, filepath.Join(dir, "SHA256SUMS"), hex.EncodeToString(sum.Sum(nil))+"  "+name+".tar.gz\n")
	return dir
}

type multiWriter struct {
	a, b interface{ Write([]byte) (int, error) }
}

func (m multiWriter) Write(p []byte) (int, error) {
	if n, err := m.a.Write(p); err != nil {
		return n, err
	}
	return m.b.Write(p)
}

func writeTest(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readTest(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// newcomer is a person on a computer of their own.
type newcomer struct {
	home, release string
	env           []string // beside HOME, SHELL, PATH and the release's address
	shell         string
	path          string
	before        string // shell commands that run before the script, in the same process
}

func newNewcomer(t *testing.T, shell string) *newcomer {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("install.sh is for Linux and macOS")
	}
	if (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") || (runtime.GOOS != "linux" && runtime.GOOS != "darwin") {
		t.Skip("no release archive for this platform")
	}
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("needs curl, which reads file:// addresses")
	}
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &newcomer{home: home, release: standIn(t, "9.9.9", runtime.GOOS), shell: shell, path: systemPath(t)}
}

// systemPath is a PATH with the system's programs and nothing of the person's. It makes symbolic links, which an ordinary
// account of Windows may not, so only newNewcomer calls it, after it has skipped there.
func systemPath(t *testing.T) string {
	t.Helper()
	p, links := "/usr/bin:/bin:/usr/sbin:/sbin", t.TempDir()
	for _, tool := range []string{"curl", "zsh", "fish", "mksh", "ksh"} { // where Homebrew or Nix put them, an agentready can be, too
		if x, err := exec.LookPath(tool); err == nil && !strings.Contains(":"+p+":", ":"+filepath.Dir(x)+":") {
			if err := os.Symlink(x, filepath.Join(links, tool)); err != nil {
				t.Fatal(err)
			}
		}
	}
	return p + ":" + links
}

func (n *newcomer) environ() []string {
	return append([]string{"HOME=" + n.home, "SHELL=/bin/" + n.shell, "PATH=" + n.path, "TERM=dumb",
		"AGENTREADY_BASE_URL=file://" + n.release}, n.env...)
}

func (n *newcomer) install(t *testing.T, args ...string) string {
	t.Helper()
	out, err := n.tryInstall(t, args...)
	if err != nil {
		t.Fatalf("install %v: %v\n%s", args, err, out)
	}
	return out
}

// tryInstall runs the script the way the README does: on the standard input of sh.
func (n *newcomer) tryInstall(t *testing.T, args ...string) (string, error) {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "scripts", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	args = append([]string{"--version", "9.9.9"}, args...)
	argv := append([]string{"-s", "--"}, args...)
	if n.before != "" {
		argv = append([]string{"-c", n.before + `; exec sh -s -- "$@"`, "sh"}, args...)
	}
	cmd := exec.Command("sh", argv...)
	cmd.Stdin, cmd.Env, cmd.Dir = f, n.environ(), n.home
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// finds asks a new shell which agentready it runs; "" when it finds none. The test is skipped without that shell.
func (n *newcomer) finds(t *testing.T, argv ...string) string {
	t.Helper()
	if _, err := exec.LookPath(argv[0]); err != nil {
		t.Skip(argv[0] + " is not installed here")
	}
	cmd := exec.Command(argv[0], append(argv[1:], "command -v agentready")...)
	cmd.Env, cmd.Dir = n.environ(), n.home
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

// terminal is how a new terminal window starts the shell: a login shell on a Mac.
func terminal(shell string) []string {
	if runtime.GOOS == "darwin" {
		return []string{shell, "-l", "-ic"}
	}
	return []string{shell, "-ic"}
}

func has(t *testing.T, text string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(text, p) {
			t.Errorf("no %q in:\n%s", p, text)
		}
	}
}

func TestInstallShPutsAgentreadyOnThePathOfNewTerminals(t *testing.T) {
	bash := map[string]string{".bashrc": "export MINE=1\n", ".profile": "# mine\n"}
	for _, c := range []struct {
		name, shell string
		before      map[string]string // startup files that exist
		env         []string
		changed     []string   // the files that get the line, as the script names them
		absent      []string   // files it must not make
		find        [][]string // the shells that find the program afterwards
	}{
		{"bash", "bash", bash, nil, []string{".profile", ".bashrc"}, []string{".bash_profile", ".zshrc", ".config"},
			[][]string{{"bash", "-ic"}, {"bash", "-lc"}, {"sh", "-lc"}}},
		{"bash with a profile of its own", "bash", map[string]string{".bashrc": "", ".bash_profile": "export MINE=1"}, nil,
			[]string{".bash_profile", ".bashrc"}, []string{".profile", ".bash_login"}, [][]string{{"bash", "-ic"}, {"bash", "-lc"}}},
		{"no startup files", "sh", nil, nil, []string{".profile"}, []string{".bashrc", ".bash_profile", ".zshrc"}, [][]string{{"sh", "-lc"}}},
		{"an old login file", "bash", map[string]string{".bash_login": "# mine\n", ".bashrc": ""}, nil, []string{".bash_login", ".bashrc"}, []string{".profile", ".bash_profile"},
			[][]string{{"bash", "-ic"}, {"bash", "-lc"}}},
		{"ksh", "ksh93", nil, nil, []string{".profile", ".kshrc"}, []string{".bashrc", ".mkshrc"}, [][]string{{"ksh93", "-ic"}}},
		{"mksh", "mksh", map[string]string{".mkshrc": "# mine\n"}, nil, []string{".profile", ".mkshrc"}, []string{".bashrc", ".kshrc"}, [][]string{{"mksh", "-ic"}}},
		{"last line goes on", "bash", map[string]string{".bashrc": "export A=1 \\\n", ".profile": "export A=1 \\"}, nil,
			[]string{".profile", ".bashrc"}, nil, [][]string{{"bash", "-ic"}, {"sh", "-lc"}}},
		{"zsh, new account", "zsh", nil, nil, []string{".zshrc"}, []string{".profile", ".bashrc", ".zshenv"}, [][]string{{"zsh", "-ic"}}},
		{"zsh with files", "zsh", map[string]string{".zshrc": "setopt nounset\nautoload -Uz compinit", ".zshenv": "", ".bashrc": ""}, nil,
			[]string{".bashrc", ".zshrc"}, []string{".profile"}, [][]string{{"zsh", "-ic"}, {"bash", "-ic"}}},
		{"zsh with a folder of its own", "zsh", map[string]string{".zshenv": "ZDOTDIR=$HOME/.config/zsh\n", ".config/zsh/.zshrc": ""}, nil,
			[]string{".config/zsh/.zshrc"}, []string{".zshrc", ".profile"}, [][]string{{"zsh", "-ic"}}},
		{"zsh with a folder that a talking .zshenv names and nobody made yet", "zsh", map[string]string{".zshenv": "echo hello\nZDOTDIR=$HOME/z\necho there\n"}, nil,
			[]string{"z/.zshrc"}, []string{".zshrc"}, [][]string{{"zsh", "-ic"}}},
		{"zsh with an exported folder", "zsh", nil, []string{"ZDOTDIR=@/y"}, []string{"y/.zshrc"}, []string{".zshrc"}, [][]string{{"zsh", "-ic"}}},
		{"fish", "fish", nil, nil, []string{".config/fish/conf.d/agentready.fish"}, []string{".profile", ".bashrc", ".zshrc"}, [][]string{{"fish", "-c"}, {"fish", "-lc"}}},
		{"fish beside bash", "bash", map[string]string{".bashrc": "", ".profile": "", "cfg/fish/config.fish": ""}, []string{"XDG_CONFIG_HOME=@/cfg"},
			[]string{".profile", ".bashrc", "cfg/fish/conf.d/agentready.fish"}, []string{".config"}, [][]string{{"fish", "-c"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			n := newNewcomer(t, c.shell)
			for _, e := range c.env {
				n.env = append(n.env, strings.ReplaceAll(e, "@", n.home))
			}
			for f, text := range c.before {
				writeTest(t, filepath.Join(n.home, f), text)
			}
			if strings.HasPrefix(c.name, "zsh with a") {
				if _, err := exec.LookPath("zsh"); err != nil {
					t.Skip("zsh is not installed here")
				}
			}
			out := n.install(t)
			again := "Open a new terminal"
			if c.shell == "sh" && runtime.GOOS == "linux" {
				again = "Log out and in again"
			}
			has(t, out, "Added ~/.local/bin to your PATH, in ~/"+strings.Join(c.changed, ", ~/")+".", again)
			after := map[string]string{}
			for _, f := range c.changed {
				text := readTest(t, filepath.Join(n.home, f))
				if !strings.HasPrefix(text, c.before[f]) || strings.Count(text, pathMark+"\n") != 1 || strings.Count(text, "\n") > strings.Count(c.before[f], "\n")+3 {
					t.Errorf("%s was not kept with one more line:\n%s", f, text)
				}
				after[f] = text
			}
			for _, f := range c.absent {
				if _, err := os.Lstat(filepath.Join(n.home, f)); err == nil {
					t.Errorf("%s was made", f)
				}
			}
			// Again from the same terminal, which does not have the new PATH: no file changes.
			has(t, n.install(t), "was added to your PATH before", again, "If a new terminal does not find it, run it as "+n.home+"/.local/bin/agentready.")
			for f, text := range after {
				if got := readTest(t, filepath.Join(n.home, f)); got != text {
					t.Errorf("a second install changed %s:\n%s", f, got)
				}
			}
			for _, sh := range c.find {
				t.Run(strings.Join(sh, " "), func(t *testing.T) {
					got, want := n.finds(t, sh...), filepath.Join(n.home, ".local", "bin", "agentready")
					if i := strings.LastIndex(got, "\n"); i >= 0 { // after what the startup file prints
						got = got[i+1:]
					}
					if got != want {
						t.Errorf("a new terminal finds %q, want %q", got, want)
					}
				})
			}
		})
	}
}

// TestInstallShWhenOnlyThisTerminalHasThePath: the person pasted the printed command, removed AgentReady and installs it
// again, or set PATH by hand for one session. The next terminal has to find the program all the same.
func TestInstallShWhenOnlyThisTerminalHasThePath(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			n := newNewcomer(t, shell)
			system := n.path
			n.path = n.home + "/.local/bin:" + system
			has(t, n.install(t), "Added ~/.local/bin to your PATH, in ", "agentready runs from any folder, in this terminal and in new ones.")
			has(t, n.install(t), "agentready runs from any folder, in this terminal and in new ones.")
			n.path = system
			if got := n.finds(t, terminal(shell)...); got != n.home+"/.local/bin/agentready" {
				t.Errorf("a new terminal finds %q", got)
			}
		})
	}
}

// TestInstallShKeepsTheVersionThatWorks: hooks call the program, so a download that does not run must not replace it, and
// neither may two installs at once spoil it.
func TestInstallShKeepsTheVersionThatWorks(t *testing.T) {
	n := newNewcomer(t, "bash")
	bin := filepath.Join(n.home, ".local", "bin")
	n.install(t)
	writeTest(t, filepath.Join(bin, "agentready"), "#!/bin/sh\necho the one that works\n")
	good := n.release
	n.release = standInBody(t, "9.9.9", runtime.GOOS, "#!/nowhere/an-interpreter\n")
	out, err := n.tryInstall(t)
	if err == nil {
		t.Fatalf("a program that does not run was installed:\n%s", out)
	}
	has(t, out, "does not run on this computer; nothing was installed")
	if entries, _ := os.ReadDir(bin); len(entries) != 1 || !strings.Contains(readTest(t, filepath.Join(bin, "agentready")), "the one that works") {
		t.Errorf("the folder holds %v", entries)
	}
	n.release = good
	var runs []*exec.Cmd
	for range 4 {
		cmd := exec.Command("sh", filepath.Join(repo(t), "scripts", "install.sh"), "--version", "9.9.9")
		cmd.Env, cmd.Dir = n.environ(), n.home
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		runs = append(runs, cmd)
	}
	for _, cmd := range runs {
		if err := cmd.Wait(); err != nil {
			t.Errorf("one of four at once: %v", err)
		}
	}
	if entries, _ := os.ReadDir(bin); len(entries) != 1 || !strings.Contains(readTest(t, filepath.Join(bin, "agentready")), "9.9.9") {
		t.Errorf("the folder holds %v", entries)
	}
}

// mktempByTMPDIR makes a Mac's mktemp go by TMPDIR, as others do. The Mac's own takes the account's folder whatever TMPDIR
// says, where a test cannot see what the script leaves behind, and which is never missing.
func (n *newcomer) mktempByTMPDIR(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		return
	}
	bin := t.TempDir()
	writeTest(t, filepath.Join(bin, "mktemp"), `#!/bin/sh
case "$1 $#" in "-d 1" | "-d 3") exec /usr/bin/mktemp -d "${TMPDIR:-/tmp}/tmp.XXXXXXXXXX" ;; esac
exec /usr/bin/mktemp "$@"
`)
	if err := os.Chmod(filepath.Join(bin, "mktemp"), 0o755); err != nil {
		t.Fatal(err)
	}
	n.path = bin + ":" + n.path
}

// TestInstallShRefuses: nothing is installed and nothing stays behind.
func TestInstallShRefuses(t *testing.T) {
	for _, c := range []struct {
		name string
		args []string
		env  []string
		says string
		do   func(t *testing.T, n *newcomer)
	}{
		{name: "an unknown option", args: []string{"--nope"}, says: "unknown option --nope"},
		{name: "an option without its value", args: []string{"--dir"}, says: "--dir needs a value"},
		{name: "a folder in the program's place", args: []string{"--dir", "tools"}, says: "is a folder; choose another place",
			do: func(t *testing.T, n *newcomer) { writeTest(t, filepath.Join(n.home, "tools", "agentready", "x"), "") }},
		{name: "a file in the folder's place", args: []string{"--dir", "tools"}, says: "cannot create the folder",
			do: func(t *testing.T, n *newcomer) { writeTest(t, filepath.Join(n.home, "tools"), "") }},
		{name: "a changed archive", says: "checksum mismatch", do: func(t *testing.T, n *newcomer) {
			writeTest(t, filepath.Join(n.release, fmt.Sprintf("agentready_9.9.9_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)), "x")
		}},
		{name: "a release without this file", says: "SHA256SUMS has no line", do: func(t *testing.T, n *newcomer) {
			writeTest(t, filepath.Join(n.release, "SHA256SUMS"), "0  other.tar.gz\n")
		}},
		{name: "no home folder", env: []string{"HOME="}, says: "HOME is not set; name a folder with --dir"},
		{name: "no temporary folder", env: []string{"TMPDIR=" + filepath.Join(t.TempDir(), "missing")}, says: "cannot make a temporary folder"},
	} {
		t.Run(c.name, func(t *testing.T) {
			n := newNewcomer(t, "bash")
			n.mktempByTMPDIR(t)
			n.env = append([]string{"TMPDIR=" + filepath.Join(n.home, "tmp")}, c.env...)
			if err := os.Mkdir(filepath.Join(n.home, "tmp"), 0o755); err != nil {
				t.Fatal(err)
			}
			if c.do != nil {
				c.do(t, n)
			}
			out, err := n.tryInstall(t, c.args...)
			if err == nil {
				t.Fatalf("it ran:\n%s", out)
			}
			has(t, out, c.says)
			if left, _ := os.ReadDir(filepath.Join(n.home, "tmp")); len(left) != 0 {
				t.Errorf("left in the temporary folder: %v", left)
			}
			if _, err := os.Stat(filepath.Join(n.home, ".bashrc")); err == nil {
				t.Error("a startup file was made")
			}
		})
	}
}

// TestInstallShNotes: the notes for the uninstaller are private and in AgentReady's own folder, wherever that is.
func TestInstallShNotes(t *testing.T) {
	for _, c := range []struct{ env, linux string }{
		{"", ".local/share/agentready"}, {"XDG_DATA_HOME=@/data", "data/agentready"}, {"AGENTREADY_HOME=@/own", "own"},
	} {
		n := newNewcomer(t, "bash")
		if c.env != "" {
			n.env = []string{strings.ReplaceAll(c.env, "@", n.home)}
		}
		writeTest(t, filepath.Join(n.home, ".bashrc"), "")
		if err := os.Symlink("dots/profile", filepath.Join(n.home, ".profile")); err != nil { // its target is missing, and still the person's
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(n.home, "dots"), 0o755); err != nil {
			t.Fatal(err)
		}
		n.install(t)
		dir := c.linux
		if runtime.GOOS == "darwin" && dir != "own" {
			dir = "Library/Application Support/agentready"
		}
		file := filepath.Join(n.home, dir, "installer.txt")
		if got, want := readTest(t, file), "startup-file "+n.home+"/.profile\nstartup-file "+n.home+"/.bashrc\n"; got != want {
			t.Errorf("%q, want %q", got, want)
		}
		if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%v %v", st, err)
		}
	}
}

// TestInstallShGoingBackToAnEarlierFolder: the line of the install in between comes later in the file, and wins.
func TestInstallShGoingBackToAnEarlierFolder(t *testing.T) {
	n := newNewcomer(t, "bash")
	writeTest(t, filepath.Join(n.home, ".bashrc"), "")
	n.install(t)
	n.install(t, "--dir", "~/bin")
	if got := n.finds(t, "bash", "-ic"); got != n.home+"/bin/agentready" {
		t.Fatalf("the later install comes first, not %q", got)
	}
	out := n.install(t)
	has(t, out, "An earlier install into another folder comes first in new terminals.", "delete this line from ~/.profile")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := strings.TrimSpace(lines[len(lines)-1])
	bashrc := filepath.Join(n.home, ".bashrc")
	if !strings.Contains(last, `$HOME/bin:`) || !strings.Contains(readTest(t, bashrc), last+"\n") {
		t.Fatalf("the line to delete: %s", last)
	}
	writeTest(t, bashrc, strings.Replace(readTest(t, bashrc), last+"\n", "", 1))
	if got := n.finds(t, "bash", "-ic"); got != n.home+"/.local/bin/agentready" {
		t.Errorf("without that line a new terminal finds %q", got)
	}
}

// TestInstallShOnAFullDisk: half a line in a startup file would be an error in every new terminal.
func TestInstallShOnAFullDisk(t *testing.T) {
	n := newNewcomer(t, "bash")
	file := filepath.Join(n.home, ".bashrc")
	text := strings.Repeat("# mine\n", 1164) // 44 bytes short of 8 KiB: a disk's last block has room for part of the line
	if runtime.GOOS == "darwin" {
		// A Mac holds an append to no limit on the size of files: it measures from where the file was opened, its start.
		if err := os.Symlink(fullDisk(t, text), file); err != nil {
			t.Fatal(err)
		}
	} else { // the limit on the size of files stands in for the disk
		n.before = "ulimit -f 64"
		probe := exec.Command("sh", "-c", "ulimit -f 64; (yes | head -c 200000 >f) 2>/dev/null; wc -c <f; rm -f f")
		probe.Dir = n.home
		b, _ := probe.Output()
		limit, err := strconv.Atoi(strings.TrimSpace(string(b)))
		if err != nil || limit > 100000 {
			t.Skipf("no limit on the size of files here: %s", b)
		}
		text = strings.Repeat("# mine\n", limit/7+1)[:limit-41] + "\n"
		writeTest(t, file, text)
	}
	has(t, n.install(t), "Could not write to ~/.bashrc.", "in ~/.profile")
	if got := readTest(t, file); got != text {
		t.Errorf("%d bytes became %d; the file ends in %q", len(text), len(got), got[max(0, len(got)-80):])
	}
}

// fullDisk makes a file with this text on a small disk of its own, a Mac's disk image, and fills the disk up. The test is
// skipped when this machine makes no such disk.
func fullDisk(t *testing.T, text string) string {
	t.Helper()
	image, disk := filepath.Join(t.TempDir(), "disk.dmg"), t.TempDir()
	hdiutil := func(args ...string) {
		t.Helper()
		var out []byte
		var err error
		for try := range 5 { // it can find the image busy for a moment
			time.Sleep(time.Duration(try) * time.Second)
			if out, err = exec.Command("hdiutil", args...).CombinedOutput(); err == nil {
				return
			}
		}
		t.Skipf("no disk image: hdiutil %v: %v\n%s", args, err, out)
	}
	hdiutil("create", "-size", "4m", "-fs", "HFS+", "-volname", "agentready-test", image)
	hdiutil("attach", "-nobrowse", "-mountpoint", disk, image)
	t.Cleanup(func() {
		if out, err := exec.Command("hdiutil", "detach", "-force", disk).CombinedOutput(); err != nil {
			t.Logf("hdiutil detach: %v\n%s", err, out)
		}
	})
	file, probe := filepath.Join(disk, "bashrc"), filepath.Join(disk, "probe")
	writeTest(t, file, text)
	writeTest(t, probe, text)
	add := func(name string, size int) error {
		f, err := os.OpenFile(name, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		_, err = f.Write(make([]byte, size))
		return err
	}
	for range 10 { // the system can still free or take a little after the first time
		for size := 1 << 20; size > 0; size /= 4 {
			for add(filepath.Join(disk, "fill"), size) == nil {
			}
		}
		if add(probe, 200) != nil {
			return file
		}
	}
	t.Skip("the disk image does not fill up")
	return ""
}

// only is a PATH with nothing but the programs the script needs, and the named ones.
func only(t *testing.T, tools ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, tool := range append(strings.Fields("sh uname tar gzip awk mktemp cut sed tail grep tr wc dd cp mv mkdir chmod rm id dirname cat"), tools...) {
		argv := strings.Fields(tool) // "wget=busybox wget" gives a program another name
		name, prog, ok := strings.Cut(argv[0], "=")
		if !ok {
			prog = name
		}
		p := filepath.Join("/usr/bin", prog) // the system's own, as in systemPath
		for _, d := range []string{"/bin", "/usr/sbin", "/sbin"} {
			if _, err := os.Stat(p); err != nil {
				p = filepath.Join(d, prog)
			}
		}
		if _, err := os.Stat(p); err != nil {
			if p, err = exec.LookPath(prog); err != nil {
				t.Skip(prog + " is not installed here")
			}
		}
		writeTest(t, filepath.Join(dir, name), "#!/bin/sh\nexec "+strings.Join(append([]string{p}, argv[1:]...), " ")+" \"$@\"\n")
		if err := os.Chmod(filepath.Join(dir, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestInstallShFindsTheLatestRelease with each program it can download and check with, from a server that answers as
// GitHub does.
func TestInstallShFindsTheLatestRelease(t *testing.T) {
	for _, tools := range [][]string{{"curl", "sha256sum"}, {"wget", "sha256sum"}, {"wget=busybox wget", "sha256sum"}, {"curl", "shasum"}} {
		t.Run(strings.Join(tools, " "), func(t *testing.T) {
			n := newNewcomer(t, "bash")
			n.path = only(t, tools...)
			release := n.release
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch file, found := strings.CutPrefix(r.URL.Path, "/releases/download/v9.9.9/"); {
				case r.URL.Path == "/releases/latest":
					http.Redirect(w, r, "/releases/tag/v9.9.9", http.StatusFound)
				case r.URL.Path == "/releases/tag/v9.9.9":
					_, _ = w.Write([]byte("a page"))
				case found:
					http.Redirect(w, r, "/files/"+file, http.StatusFound)
				default:
					http.ServeFile(w, r, filepath.Join(release, path.Base(r.URL.Path)))
				}
			}))
			defer srv.Close()
			script := strings.Replace(readTest(t, filepath.Join(repo(t), "scripts", "install.sh")), `repo="https://github.com/AfterLeads/AgentReady"`, `repo="`+srv.URL+`"`, 1)
			cmd := exec.Command("sh", "-s")
			cmd.Stdin, cmd.Env, cmd.Dir = strings.NewReader(script), []string{"HOME=" + n.home, "SHELL=/bin/bash", "PATH=" + n.path}, n.home
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			has(t, string(out), "Downloading agentready 9.9.9 for ", "Checksum verified", "agentready 9.9.9")
		})
	}
}

// TestInstallShSmallThings that a person can set or meet.
func TestInstallShSmallThings(t *testing.T) {
	bashrc := func(n *newcomer) string { return readTest(t, filepath.Join(n.home, ".bashrc")) }
	t.Run("no means no", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		n.env = []string{"AGENTREADY_NO_MODIFY_PATH=0", "CI=false"}
		has(t, n.install(t), "Added ~/.local/bin")
	})
	t.Run("the folder by variable, the version with a v", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		n.env = []string{"AGENTREADY_INSTALL_DIR=" + n.home + "/tools", "CDPATH=" + n.home}
		has(t, n.install(t, "--version", "v9.9.9"), "Installed "+n.home+"/tools/agentready\n")
		has(t, n.install(t, "--dir", "more"), "Installed "+n.home+"/more/agentready\n") // CDPATH makes cd talk
	})
	t.Run("the home folder itself", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		has(t, n.install(t, "--dir", "~"), "Installed "+n.home+"/agentready\n")
	})
	t.Run("a new shell that stops at unset variables", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		n.install(t)
		file := ".bashrc"
		if runtime.GOOS == "darwin" { // see TestInstallShOnAMac
			file = ".profile"
		}
		cmd := exec.Command("sh", "-uc", ". "+n.home+"/"+file+"; echo \"$PATH\"")
		cmd.Env = []string{"HOME=" + n.home, "PATH="}
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != n.home+"/.local/bin\n" {
			t.Errorf("%v %s", err, out)
		}
	})
	t.Run("a startup file that keeps nothing", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		if err := os.Symlink(os.DevNull, filepath.Join(n.home, ".bashrc")); err != nil {
			t.Fatal(err)
		}
		has(t, n.install(t), "Could not write to ~/.bashrc.")
	})
	t.Run("no shell named", func(t *testing.T) { // as in a container
		n := newNewcomer(t, "")
		writeTest(t, filepath.Join(n.home, ".bashrc"), "")
		n.env = []string{"SHELL="}
		has(t, n.install(t), "Open a new terminal")
		has(t, bashrc(n), pathMark)
	})
	t.Run("folders on PATH that end in a slash or look like patterns", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		writeTest(t, filepath.Join(n.home, "x", "agentready"), "#!/bin/sh\n")
		if err := os.Chmod(filepath.Join(n.home, "x", "agentready"), 0o755); err != nil {
			t.Fatal(err)
		}
		n.path = n.home + "/.local/bin/:" + n.home + "/*:" + n.path
		out := n.install(t)
		has(t, out, "agentready runs from any folder, in this terminal and in new ones.")
		if strings.Contains(out, "another") {
			t.Errorf("a pattern is no folder:\n%s", out)
		}
	})
	t.Run("nowhere to write", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		n.env = []string{"HOME=" + filepath.Join(n.home, "missing")}
		has(t, n.install(t, "--dir", filepath.Join(n.home, "bin")), "HOME is not a folder, so no startup file was changed.")
		n.env = []string{"GITHUB_PATH=" + n.home}
		has(t, n.install(t), "Could not write to GITHUB_PATH.")
	})
	t.Run("the other name of a processor", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		other := map[string]string{"arm64": "aarch64", "amd64": "amd64"}[runtime.GOARCH]
		bin := t.TempDir()
		writeTest(t, filepath.Join(bin, "uname"), "#!/bin/sh\ncase \"$1\" in -m) echo "+other+" ;; *) exec /usr/bin/env -i PATH=/usr/bin:/bin uname -s ;; esac\n")
		if err := os.Chmod(filepath.Join(bin, "uname"), 0o755); err != nil {
			t.Fatal(err)
		}
		n.path = bin + ":" + n.path
		n.install(t)
	})
	t.Run("the terminal is closed", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		tmp, bin := filepath.Join(n.home, "tmp"), t.TempDir()
		writeTest(t, filepath.Join(tmp, "mine"), "")
		writeTest(t, filepath.Join(bin, "curl"), "#!/bin/sh\nkill -HUP $PPID\nsleep 1\n")
		if err := os.Chmod(filepath.Join(bin, "curl"), 0o755); err != nil {
			t.Fatal(err)
		}
		n.mktempByTMPDIR(t)
		n.path, n.env = bin+":"+n.path, []string{"TMPDIR=" + tmp}
		if out, err := n.tryInstall(t); err == nil {
			t.Fatalf("it went on:\n%s", out)
		}
		if entries, _ := os.ReadDir(tmp); len(entries) != 1 {
			t.Errorf("left in the temporary folder: %v", entries)
		}
	})
}

func repo(t *testing.T) string {
	t.Helper()
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// TestInstallShOnAMac: a terminal opens a login shell there, and AgentReady's own folder has another place. On Linux a
// stand-in for uname makes the script take the computer for a Mac.
func TestInstallShOnAMac(t *testing.T) {
	for _, c := range []struct {
		shell  string
		before map[string]string
		wants  string // the only startup file that gets the line
	}{
		{"zsh", nil, ".zshrc"},
		{"bash", nil, ".profile"}, // no .bashrc: a login bash would not read it
		{"bash", map[string]string{".bash_profile": "# mine\n"}, ".bash_profile"},
	} {
		t.Run(c.shell+" to "+c.wants, func(t *testing.T) {
			n := newNewcomer(t, c.shell)
			if runtime.GOOS != "darwin" {
				bin := t.TempDir()
				writeTest(t, filepath.Join(bin, "uname"), "#!/bin/sh\ncase \"$1\" in -m) exec /usr/bin/env -i PATH=/usr/bin:/bin uname -m ;; *) echo Darwin ;; esac\n")
				if err := os.Chmod(filepath.Join(bin, "uname"), 0o755); err != nil {
					t.Fatal(err)
				}
				n.path, n.release = bin+":"+n.path, standIn(t, "9.9.9", "darwin")
			}
			for f, text := range c.before {
				writeTest(t, filepath.Join(n.home, f), text)
			}
			has(t, n.install(t), "for darwin/", "Added ~/.local/bin to your PATH, in ~/"+c.wants+".")
			kind := "created-file"
			if len(c.before) != 0 {
				kind = "startup-file"
			}
			if got, want := readTest(t, filepath.Join(n.home, "Library", "Application Support", "agentready", "installer.txt")), kind+" "+n.home+"/"+c.wants+"\n"; got != want {
				t.Errorf("the installer's note: %q, want %q", got, want)
			}
			if entries, _ := os.ReadDir(n.home); len(entries) != 3 { // .local, Library and the startup file
				t.Errorf("files in the home folder: %v", entries)
			}
			if got, want := n.finds(t, c.shell, "-l", "-ic"), filepath.Join(n.home, ".local", "bin", "agentready"); got != want {
				t.Errorf("a new terminal finds %q, want %q", got, want)
			}
		})
	}
}

// TestInstallShOddFolders: a folder's name reaches the startup files as text, whatever it holds.
func TestInstallShOddFolders(t *testing.T) {
	odd := "a b $HOME `id` 'q' \"d\" \\ *é"
	for _, shell := range []string{"bash", "zsh", "fish"} {
		for _, inHome := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s in home %v", shell, inHome), func(t *testing.T) {
				n := newNewcomer(t, shell)
				dir := filepath.Join(n.home, odd)
				if !inHome {
					top, err := filepath.EvalSymlinks(t.TempDir())
					if err != nil {
						t.Fatal(err)
					}
					dir = filepath.Join(top, odd)
				}
				out := n.install(t, "--dir", dir)
				if got := n.finds(t, terminal(shell)...); got != filepath.Join(dir, "agentready") {
					t.Fatalf("a new terminal finds %q\n%s", got, out)
				}
				// The command it prints for the terminal that is open works too.
				lines := strings.Split(out, "\n")
				for i, l := range lines {
					if strings.HasPrefix(l, "Open a new terminal") {
						cmd := exec.Command(shell, "-c", strings.TrimSpace(lines[i+1])+"; command -v agentready")
						cmd.Env = append([]string{"HOME=" + n.home, "PATH=" + n.path}, "XDG_CONFIG_HOME="+t.TempDir())
						if b, _ := cmd.CombinedOutput(); strings.TrimSpace(string(b)) != filepath.Join(dir, "agentready") {
							t.Errorf("%s: %s", lines[i+1], b)
						}
					}
				}
			})
		}
	}
	t.Run("relative", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		n.install(t, "--dir", "tools/bin")
		if got := n.finds(t, terminal("bash")...); got != filepath.Join(n.home, "tools", "bin", "agentready") {
			t.Fatalf("a new terminal finds %q", got)
		}
	})
	t.Run("colon", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		has(t, n.install(t, "--dir", filepath.Join(n.home, "a:b")), "cannot be on PATH")
		if entries, _ := os.ReadDir(n.home); len(entries) != 1 {
			t.Fatalf("files were made: %v", entries)
		}
	})
}

func TestInstallShLeavesThePathAlone(t *testing.T) {
	for _, c := range []struct {
		name string
		env  []string
		args []string
		says string
	}{
		{"by option", nil, []string{"--no-modify-path"}, "Your PATH was left as it is."},
		{"by variable", []string{"AGENTREADY_NO_MODIFY_PATH=1"}, nil, "Your PATH was left as it is."},
		{"on a build machine", []string{"CI=true"}, nil, "This is a CI machine, so no startup file was changed."},
		{"on GitHub Actions", []string{"CI=true", "GITHUB_PATH=@/github-path"}, nil, "The next steps of this job find agentready"},
		{"on a build machine that has it", []string{"CI=true", "PATH=@/.local/bin:@PATH"}, nil, "agentready runs from any folder in this job"},
	} {
		t.Run(c.name, func(t *testing.T) {
			n := newNewcomer(t, "bash")
			writeTest(t, filepath.Join(n.home, ".bashrc"), "export MINE=1\n")
			writeTest(t, filepath.Join(n.home, "github-path"), "/other") // a step before wrote no line end
			for _, e := range c.env {
				n.env = append(n.env, strings.ReplaceAll(strings.ReplaceAll(e, "@PATH", n.path), "@", n.home))
			}
			has(t, n.install(t, c.args...), c.says)
			n.install(t, c.args...)
			if got := readTest(t, filepath.Join(n.home, ".bashrc")); got != "export MINE=1\n" {
				t.Errorf(".bashrc: %q", got)
			}
			if _, err := os.Stat(filepath.Join(n.home, ".profile")); err == nil {
				t.Error(".profile was made")
			}
			if strings.Contains(c.name, "GitHub") {
				if got := readTest(t, filepath.Join(n.home, "github-path")); got != "/other\n"+n.home+"/.local/bin\n" { // once, after two runs
					t.Errorf("GITHUB_PATH: %q", got)
				}
			}
		})
	}
}

// TestInstallShSaysWhatItCouldNotDo: the program is installed, and the person is told the line to add.
func TestInstallShSaysWhatItCouldNotDo(t *testing.T) {
	t.Run("a startup file that cannot be written", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		if err := os.Mkdir(filepath.Join(n.home, ".bashrc"), 0o755); err != nil { // fails for root too, unlike a read-only file
			t.Fatal(err)
		}
		has(t, n.install(t), "Added ~/.local/bin to your PATH, in ~/.profile.", "Could not write to ~/.bashrc. Add this line", `export PATH="$HOME/.local/bin:$PATH"`)
	})
	t.Run("a linked startup file stays a link", func(t *testing.T) {
		n := newNewcomer(t, "zsh")
		writeTest(t, filepath.Join(n.home, "dotfiles", "zshrc"), "# mine\n")
		if err := os.Symlink("dotfiles/zshrc", filepath.Join(n.home, ".zshrc")); err != nil {
			t.Fatal(err)
		}
		n.install(t)
		if l, err := os.Readlink(filepath.Join(n.home, ".zshrc")); err != nil || l != "dotfiles/zshrc" {
			t.Errorf("the link: %q %v", l, err)
		}
		has(t, readTest(t, filepath.Join(n.home, "dotfiles", "zshrc")), "# mine\n", pathMark)
	})
	t.Run("a shell it does not know", func(t *testing.T) {
		n := newNewcomer(t, "nu")
		writeTest(t, filepath.Join(n.home, ".bashrc"), "")
		out := n.install(t)
		has(t, out, "Added ~/.local/bin to the PATH of your other shells, in ~/.bashrc.", "Your shell is nu, which this script cannot set up.", "run "+n.home+"/.local/bin/agentready.")
		if strings.Contains(out, "new terminal") || strings.Contains(out, "export PATH") {
			t.Errorf("that is not true for nu:\n%s", out)
		}
	})
	t.Run("sudo with the person's home folder", func(t *testing.T) {
		if os.Getuid() != 0 {
			t.Skip("needs root")
		}
		n := newNewcomer(t, "bash")
		n.env = []string{"SUDO_USER=somebody"}
		out, err := n.tryInstall(t)
		if err == nil {
			t.Fatalf("it installed as root:\n%s", out)
		}
		has(t, out, "in the home folder of somebody; run it again without sudo", "Nothing was installed")
		if entries, _ := os.ReadDir(n.home); len(entries) != 0 {
			t.Errorf("files of root's: %v", entries)
		}
		if out, err := n.tryInstall(t, "--dir", "bin"); err == nil { // the same place, named from where the person is
			t.Errorf("it installed as root:\n%s", out)
		}
		has(t, n.install(t, "--dir", t.TempDir()), "This ran with sudo, so your startup files were left as they are.")
		if entries, _ := os.ReadDir(n.home); len(entries) != 0 {
			t.Errorf("files of root's: %v", entries)
		}
	})
	t.Run("another copy", func(t *testing.T) {
		n := newNewcomer(t, "bash")
		other := filepath.Join(n.home, "go", "bin")
		writeTest(t, filepath.Join(other, "agentready"), "#!/bin/sh\necho old\n")
		if err := os.Chmod(filepath.Join(other, "agentready"), 0o755); err != nil {
			t.Fatal(err)
		}
		system := n.path
		n.path = other + ":" + system
		has(t, n.install(t), "There is also another agentready on your PATH:\n  "+other+"/agentready\nThe one installed now comes first in new terminals.")
		n.path = other + ":" + n.home + "/.local/bin:" + system
		has(t, n.install(t), "Another agentready comes first on your PATH, so that one runs when you type agentready:\n  "+other+"/agentready")
		n.path = other + ":" + system
		for _, args := range [][]string{{"--no-modify-path"}, {"--dir", filepath.Join(n.home, "a:b")}} { // PATH stays as it is, so that one goes on
			has(t, n.install(t, args...), "Another agentready comes first on your PATH")
		}
		n.path = n.home + "/.local/bin:" + other + ":" + system
		has(t, n.install(t), "There is also another agentready")
		// The same program under a second name is no other copy.
		writeTest(t, filepath.Join(other, "agentready"), readTest(t, filepath.Join(n.home, ".local", "bin", "agentready")))
		if out := n.install(t); strings.Contains(out, "nother agentready") {
			t.Errorf("a copy of the same version is no news:\n%s", out)
		}
	})
}

// TestInstallShCutOffDoesNothing: a download of the script that breaks off runs nothing of it.
func TestInstallShCutOffDoesNothing(t *testing.T) {
	n := newNewcomer(t, "bash")
	whole := readTest(t, filepath.Join("..", "..", "scripts", "install.sh"))
	end := strings.TrimRight(whole, "\n")
	if strings.Contains(whole, "\nfish") {
		t.Error("a function whose name starts with that of a program starts the program when the download ends there")
	}
	var cuts []int
	for i := 1; i <= 30; i++ { // the last line calls everything
		cuts = append(cuts, len(end)-i)
	}
	for cut := len(end) - 31; cut > 0; cut -= len(whole) / 23 {
		cuts = append(cuts, cut)
	}
	for _, cut := range cuts {
		cmd := exec.Command("sh", "-s", "--", "--version", "9.9.9")
		cmd.Stdin, cmd.Env, cmd.Dir = strings.NewReader(whole[:cut]), n.environ(), n.home
		out, _ := cmd.CombinedOutput()
		if entries, _ := os.ReadDir(n.home); len(entries) != 0 || strings.Contains(string(out), "install:") || strings.Contains(string(out), "Downloading") {
			t.Fatalf("the first %d bytes did something: %v\n%s", cut, entries, out)
		}
	}
}

// TestInstallPS1 runs testdata/install_test.ps1 in Windows PowerShell and in PowerShell 7.
func TestInstallPS1(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("install.ps1 is for Windows")
	}
	if testing.Short() {
		t.Skip("builds two versions")
	}
	root, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	release, sums := t.TempDir(), ""
	for _, v := range []string{"9.9.7", "9.9.8", "9.9.9"} {
		name := fmt.Sprintf("agentready_%s_windows_%s", v, runtime.GOARCH)
		exe := filepath.Join(t.TempDir(), "agentready.exe")
		cmd := exec.Command("go", "build", "-ldflags", "-X github.com/afterleads/agentready/internal/brand.Version="+v, "-o", exe, "./cmd/agentready")
		cmd.Dir = root
		if v == "9.9.7" { // a program that does not start, as when a virus scanner stops it
			writeTest(t, exe, "not a program")
		} else if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build: %v\n%s", err, out)
		}
		f, err := os.Create(filepath.Join(release, name+".zip"))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.New()
		z := zip.NewWriter(multiWriter{f, sum})
		w, err := z.Create(name + "/agentready.exe")
		if err == nil {
			_, err = w.Write([]byte(readTest(t, exe)))
		}
		if err == nil {
			err = z.Close()
		}
		if err == nil {
			err = f.Close()
		}
		if err != nil {
			t.Fatal(err)
		}
		sums += hex.EncodeToString(sum.Sum(nil)) + "  " + name + ".zip\n"
	}
	writeTest(t, filepath.Join(release, "SHA256SUMS"), sums)
	ran := false
	for _, ps := range []string{"powershell", "pwsh"} {
		if _, err := exec.LookPath(ps); err != nil {
			continue
		}
		ran = true
		t.Run(ps, func(t *testing.T) {
			cmd := exec.Command(ps, "-NoLogo", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass",
				"-File", filepath.Join(root, "tools", "dev", "testdata", "install_test.ps1"),
				"-Script", filepath.Join(root, "scripts", "install.ps1"), "-Release", release, "-Work", t.TempDir())
			out, err := cmd.CombinedOutput()
			if err != nil || !strings.Contains(string(out), "install.ps1 ok in PowerShell") {
				t.Fatalf("%v\n%s", err, out)
			}
		})
	}
	if !ran {
		t.Skip("no PowerShell here")
	}
}
