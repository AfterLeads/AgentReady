package engine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"

	"github.com/afterleads/agentready/internal/brand"
	"github.com/afterleads/agentready/internal/config"
	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/gitx"
	"github.com/afterleads/agentready/internal/verify"
)

// gateCacheDir holds, per gate with inputs, the key and run of its last passing result.
const gateCacheDir = "state/gate-cache/"

// gateCache is the last passing result of a gate with inputs.
type gateCache struct {
	Key string `json:"key"`
	Run string `json:"run"`
}

// inputsKey is the SHA-256 of what a gate's result depends on: the engine version, the gate's settings and the
// name and content of every file its inputs match in dir. "" when the key cannot be computed, which never reuses.
func (e *Engine) inputsKey(g config.Gate, dir string) string {
	files, err := (gitx.Repo{Dir: dir}).LsWorkFiles()
	if err != nil {
		return ""
	}
	sort.Strings(files)
	settings, err := json.Marshal(g)
	if err != nil {
		return ""
	}
	h := sha256.New()
	h.Write([]byte(brand.Version + "\n"))
	h.Write(settings)
	h.Write([]byte("\n"))
	for _, f := range files {
		if !core.GlobAny(g.Inputs, f) {
			continue
		}
		b, err := readRegular(filepath.Join(dir, filepath.FromSlash(f)), 0)
		if errors.Is(err, errNotRegular) { // a link to a pipe or a device has no content to hash, and reading it blocks
			h.Write([]byte(f + " not a regular file\n"))
			continue
		}
		if err != nil {
			if os.IsNotExist(err) { // listed by git but deleted in the working tree
				h.Write([]byte(f + " deleted\n"))
				continue
			}
			return ""
		}
		sum := sha256.Sum256(b)
		h.Write([]byte(f + " " + hex.EncodeToString(sum[:]) + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// reusedResult returns the earlier passing result of a gate whose inputs, settings and engine are unchanged, or nil.
func (e *Engine) reusedResult(g config.Gate, key string, rec *VerifyRecord) *GateResult {
	if key == "" || len(g.Inputs) == 0 {
		return nil
	}
	var c gateCache
	if ok, err := e.V.ReadJSON(gateCacheDir+g.ID+".json", &c); err != nil || !ok || c.Key != key {
		return nil
	}
	old, err := e.VerifyRun(c.Run)
	if err != nil {
		return nil
	}
	prev := old.gate(g.ID)
	if prev == nil || prev.Result != verify.Pass || prev.Skipped {
		return nil
	}
	res := *prev
	res.Log = rec.Dir + "/" + g.ID + ".log"
	res.DurationMS = 0
	res.Reused = c.Run
	res.Summary = "reused the passing result of " + c.Run + " (inputs unchanged): " + prev.Summary
	return &res
}

// rememberResults records the passing results of gates with inputs, so a later run can reuse them.
func (e *Engine) rememberResults(rec *VerifyRecord, keys map[string]string) error {
	for _, g := range rec.Gates {
		key := keys[g.ID]
		if key == "" || g.Result != verify.Pass || g.Skipped || g.Reused != "" {
			continue
		}
		if err := e.V.WriteJSON(gateCacheDir+g.ID+".json", gateCache{Key: key, Run: rec.ID}); err != nil {
			return err
		}
	}
	return nil
}
