package platform

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// FaultEnv is the environment variable that makes a fault point kill the process in tests
// (02 §5): set it to "<point>.<stage>" — for example atomic.write.before — and the matching call
// terminates the process, so crash-recovery suites can iterate over every durable write.
const FaultEnv = "AGENTREADY_FAULT"

// Fault is called before and after every durable write. Outside tests it does nothing; when
// FaultEnv names this point and stage, the process dies here.
func Fault(point, stage string) {
	if os.Getenv(FaultEnv) == point+"."+stage {
		fmt.Fprintf(os.Stderr, "platform: fault injection killed the process at %s.%s\n", point, stage)
		os.Exit(9)
	}
}

// AtomicWrite writes data to path atomically (AR-NFR-0005) with the generic fault point name.
func AtomicWrite(path string, data []byte, perm os.FileMode) error {
	return AtomicWritePoint("atomic.write", path, data, perm)
}

// AtomicWritePoint writes data to path atomically and names its fault points after the call site
// (02 §5: a point before and after every durable write) — crash-recovery suites can kill the
// process at exactly this write.
func AtomicWritePoint(point, path string, data []byte, perm os.FileMode) error {
	Fault(point, "before")
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	tmp, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return fmt.Errorf("atomic write %s: %w", path, err)
	}
	tmpName := tmp.Name()
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmpName) // a failed write leaves nothing behind
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("atomic write %s: %w", path, err)
	}
	if err = tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("atomic write %s: %w", path, err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("atomic write %s: %w", path, err)
	}
	if err = os.Chmod(tmpName, perm); err != nil {
		return fmt.Errorf("atomic write %s: %w", path, err)
	}
	retries := 1
	if runtime.GOOS == "windows" {
		retries = 10 // MoveFileEx fails with a sharing violation while the target is open
	}
	for attempt := 0; ; attempt++ {
		err = os.Rename(tmpName, path)
		if err == nil {
			break
		}
		if attempt+1 >= retries || !isSharingViolation(err) {
			return fmt.Errorf("atomic write %s: %w", path, err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	success = true
	Fault(point, "after")
	return nil
}

// isSharingViolation reports whether err is the Windows error of a rename blocked by an open handle.
func isSharingViolation(err error) bool {
	if err == nil {
		return false
	}
	var pe *os.LinkError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "sharing violation") || strings.Contains(msg, "being used by another process")
}
