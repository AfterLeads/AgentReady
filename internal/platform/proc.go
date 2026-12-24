package platform

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Cmd describes one process to start. Commands are always argument vectors; a shell is used only when the caller
// explicitly runs a user-configured gate command through ShellArgs.
type Cmd struct {
	Args    []string
	Dir     string
	Env     []string // full environment; nil means the current environment plus Extra
	Extra   []string // added to the environment
	Stdin   io.Reader
	Stdout  io.Writer // when nil, output is captured
	Stderr  io.Writer // when nil, output is captured
	Timeout time.Duration
	// Cap limits the captured output of each stream (head and tail kept); 0 keeps everything.
	Cap int
}

// Result is the outcome of a finished process.
type Result struct {
	ExitCode int
	Stdout   []byte
	Stderr   []byte
	Duration time.Duration
	TimedOut bool
	// Truncated reports that captured output was cut to Cap; OutputBytes counts everything the process wrote.
	Truncated   bool
	OutputBytes int64
}

// ErrNotFound reports that the program does not exist.
var ErrNotFound = errors.New("program not found")

// Run starts the process, waits for it and returns its result. A non-zero exit code is not an error; an error means
// the process could not be started. On timeout the whole process tree is terminated.
func Run(c Cmd) (Result, error) {
	if len(c.Args) == 0 {
		return Result{}, errors.New("empty command")
	}
	observe(c.Args)
	ctx := context.Background()
	var cancel context.CancelFunc
	if c.Timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	path, args, err := resolve(c.Args)
	if err != nil {
		return Result{ExitCode: -1}, ErrNotFound
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = c.Dir
	if c.Env != nil {
		cmd.Env = append(append([]string{}, c.Env...), c.Extra...)
	} else if len(c.Extra) > 0 {
		cmd.Env = append(os.Environ(), c.Extra...)
	}
	cmd.Stdin = c.Stdin
	out, errb := &CapBuffer{Cap: c.Cap}, &CapBuffer{Cap: c.Cap}
	cmd.Stdout, cmd.Stderr = out, errb
	if c.Stdout != nil {
		cmd.Stdout = io.MultiWriter(out, c.Stdout)
	}
	if c.Stderr != nil {
		cmd.Stderr = io.MultiWriter(errb, c.Stderr)
	}
	setProcessGroup(cmd)
	cmdLine(cmd, c.Args)
	tree := &procTree{}
	cmd.Cancel = func() error { return tree.kill(cmd) }
	cmd.WaitDelay = 5 * time.Second
	start := time.Now()
	if err = cmd.Start(); err == nil {
		tree.attach(cmd)
		err = cmd.Wait()
	} else {
		err = startError(err, c.Dir)
	}
	tree.close()
	res := Result{Stdout: out.Bytes(), Stderr: errb.Bytes(), Duration: time.Since(start),
		Truncated: out.Truncated() || errb.Truncated(), OutputBytes: out.Total + errb.Total}
	if ctx.Err() == context.DeadlineExceeded {
		res.TimedOut = true
		res.ExitCode = -1
		return res, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		res.ExitCode = ee.ExitCode()
		return res, nil
	}
	if err != nil {
		return res, err
	}
	return res, nil
}

// resolve finds the program to start and its arguments. A program found as named runs as it is. Otherwise a script
// named by its path that starts with "#!" runs through the shell where the system cannot start it by itself
// (Windows: see scriptShell).
func resolve(argv []string) (string, []string, error) {
	path, err := exec.LookPath(argv[0])
	if err == nil {
		return path, argv[1:], nil
	}
	if sh := shellForScript(argv[0]); sh != "" {
		// Forward slashes: the shell and the script read the path the same way on every system.
		return sh, append([]string{filepath.ToSlash(argv[0])}, argv[1:]...), nil
	}
	return "", nil, err
}

// shellForScript is scriptShell; tests replace it to check on any system how a script that the system cannot start
// is run.
var shellForScript = scriptShell

// isScript reports whether the file at p (a path, not a bare name looked up on the search path) is a regular file
// that starts with "#!".
func isScript(p string) bool {
	if !strings.ContainsAny(p, `/\`) {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	if st, err := f.Stat(); err != nil || !st.Mode().IsRegular() {
		return false
	}
	head := make([]byte, 2)
	n, _ := io.ReadFull(f, head)
	return n == 2 && string(head) == "#!"
}

// LookPath reports where a program is.
func LookPath(name string) (string, error) { return exec.LookPath(name) }

// Retry calls try every interval until it reports done or timeout elapses. It returns false on timeout. Waiting is
// measured with the monotonic clock and is never recorded.
func Retry(timeout, interval time.Duration, try func() (done bool, err error)) (bool, error) {
	deadline := time.Now().Add(timeout)
	for {
		done, err := try()
		if done || err != nil {
			return done, err
		}
		if !time.Now().Before(deadline) {
			return false, nil
		}
		time.Sleep(interval)
	}
}

var (
	observersMu sync.Mutex
	observers   = map[int]func([]string){}
	observerSeq int
)

// ObserveCommands calls fn with the arguments of every command this process runs from now on, until the returned
// function is called. Tests use it to audit what the engine runs, such as that recovery never discards work.
func ObserveCommands(fn func(args []string)) (stop func()) {
	observersMu.Lock()
	observerSeq++
	id := observerSeq
	observers[id] = fn
	observersMu.Unlock()
	return func() {
		observersMu.Lock()
		delete(observers, id)
		observersMu.Unlock()
	}
}

func observe(args []string) {
	observersMu.Lock()
	fns := make([]func([]string), 0, len(observers))
	for _, fn := range observers {
		fns = append(fns, fn)
	}
	observersMu.Unlock()
	for _, fn := range fns {
		fn(append([]string(nil), args...))
	}
}
