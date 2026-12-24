//go:build windows

package platform

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

// setProcessGroup starts the command in a process group of its own and suspended, so that attach can put it in a
// job object before it runs any code or starts any child.
func setProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | windows.CREATE_SUSPENDED}
}

// cmdLine hands cmd.exe the command line of "cmd /C <line>" as written. Go would quote <line> for a program that
// reads its arguments as the C runtime does, escaping each quote with a backslash, which cmd.exe does not read: a
// gate such as go test -run "TestA|TestB" ./... would reach it broken. With /S cmd.exe runs the text between the
// outer quotes unchanged.
func cmdLine(cmd *exec.Cmd, argv []string) {
	if len(argv) == 3 && strings.EqualFold(argv[0], "cmd") && strings.EqualFold(argv[1], "/C") {
		cmd.SysProcAttr.CmdLine = syscall.EscapeArg(cmd.Path) + ` /S /C "` + argv[2] + `"`
	}
}

// scriptShell returns the shell that runs p when p names a "#!" script by its path. Windows starts only programs
// with a known extension, so a POSIX script, such as a stand-in for gh named in AGENTREADY_GH, runs through the sh of
// Git for Windows, as Git Bash would run it. It is "" when p is no such script or there is no sh.
func scriptShell(p string) string {
	if !isScript(p) {
		return ""
	}
	sh, err := exec.LookPath("sh")
	if err != nil {
		return ""
	}
	return sh
}

// maxWorkDir is the longest working folder, in UTF-16 units, that CreateProcess accepts: MAX_PATH less the trailing
// backslash and the terminating zero. The long-path setting of Windows does not lift it.
const maxWorkDir = windows.MAX_PATH - 2

// startError explains the one start failure whose own message does not: a working folder longer than Windows allows,
// which it reports as "the directory name is invalid".
func startError(err error, dir string) error {
	if dir == "" || !errors.Is(err, windows.ERROR_DIRECTORY) {
		return err
	}
	if abs, aerr := filepath.Abs(dir); aerr == nil {
		dir = abs
	}
	// A missing folder gives the same error; only an existing folder near or over the limit is explained.
	n := len(utf16.Encode([]rune(dir)))
	if st, serr := os.Stat(dir); serr != nil || !st.IsDir() || n < maxWorkDir-8 {
		return err
	}
	return fmt.Errorf("cannot start a program in %s: Windows starts programs only in a folder whose path has at most %d characters, and this one has %d; move the project to a shorter path: %w",
		dir, maxWorkDir, n, err)
}

// procTree is the process and everything it starts, held in a Windows job object. Every process the command starts
// joins the job, also those whose parent has already exited, which taskkill /T cannot find: Git for Windows' sh, for
// one, starts its children through helper processes that exit. Without a job, killing the command leaves such
// children running, holding its output open.
type procTree struct {
	mu  sync.Mutex
	job windows.Handle
}

// attach puts the started, still suspended, process in a new job object, then lets it run. The process is resumed
// whatever happens here, so it can never be left suspended. If the job cannot be made the process still runs, and kill
// falls back to taskkill.
func (t *procTree) attach(cmd *exec.Cmd) {
	pid := uint32(cmd.Process.Pid)
	h, err := windows.OpenProcess(processSuspendResume|windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		resumeThreads(pid)
		return
	}
	defer func() { _ = windows.CloseHandle(h) }()
	defer resumeProcess(h, pid)
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return
	}
	if err := windows.AssignProcessToJobObject(job, h); err != nil {
		_ = windows.CloseHandle(job)
		return
	}
	t.mu.Lock()
	t.job = job
	t.mu.Unlock()
}

// kill terminates every process in the job, and the tree taskkill can find besides.
func (t *procTree) kill(cmd *exec.Cmd) error {
	t.mu.Lock()
	job := t.job
	t.mu.Unlock()
	var err error
	if job != 0 {
		err = windows.TerminateJobObject(job, 1)
	}
	if kerr := killTree(cmd); job == 0 || err != nil {
		return kerr
	}
	return nil
}

// close lets go of the job. Processes still in it keep running, as they do on Unix when the command ends normally.
func (t *procTree) close() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = windows.CloseHandle(t.job)
		t.job = 0
	}
}

// processSuspendResume is the access right NtResumeProcess needs.
const processSuspendResume = 0x0800

var ntResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// resumeProcess lets a process created suspended run. NtResumeProcess acts on the process handle directly; listing
// every thread on the system to find the new one is slow enough, done for each git call, to make a test run several
// times longer, so that is only the fallback.
func resumeProcess(h windows.Handle, pid uint32) {
	if ntResumeProcess.Find() == nil {
		if status, _, _ := ntResumeProcess.Call(uintptr(h)); status == 0 {
			return
		}
	}
	resumeThreads(pid)
}

// resumeThreads starts the threads of a process created suspended by finding them in a snapshot of the system's
// threads. A new process has one thread.
func resumeThreads(pid uint32) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	var te windows.ThreadEntry32
	te.Size = uint32(unsafe.Sizeof(te))
	for err = windows.Thread32First(snap, &te); err == nil; err = windows.Thread32Next(snap, &te) {
		if te.OwnerProcessID != pid {
			continue
		}
		th, oerr := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID)
		if oerr != nil {
			continue
		}
		_, _ = windows.ResumeThread(th)
		_ = windows.CloseHandle(th)
	}
}

// killTree terminates the process and its children with taskkill /T.
func killTree(cmd *exec.Cmd) error {
	if cmd.Process == nil {
		return nil
	}
	k := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid))
	if err := k.Run(); err != nil {
		return cmd.Process.Kill()
	}
	return nil
}

// ShellArgs wraps a user-configured command line for the platform shell. Git for Windows provides sh; it is
// preferred so that gate commands behave the same on every platform, with cmd as the fallback.
func ShellArgs(line string) []string {
	if _, err := exec.LookPath("sh"); err == nil {
		return []string{"sh", "-c", line}
	}
	return []string{"cmd", "/C", line}
}

// stillActive is the exit code Windows reports for a process that has not ended.
const stillActive = 259

// ProcessAlive reports whether a process with this identifier exists on this host. It asks Windows directly, so the
// answer does not depend on the language of a tool's output.
func ProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// A process that exists but belongs to someone else cannot be opened; a missing one is an invalid parameter.
		return errors.Is(err, windows.ERROR_ACCESS_DENIED)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code == stillActive
}
