package platform

import (
	"fmt"
	"os"
	"path/filepath"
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
	if err = renameDurable(tmpName, path); err != nil {
		return fmt.Errorf("atomic write %s: %w", path, err)
	}
	success = true
	Fault(point, "after")
	return nil
}
