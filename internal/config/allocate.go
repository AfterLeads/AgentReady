package config

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"

	"github.com/AfterLeads/AgentReady/internal/core"
	"github.com/AfterLeads/AgentReady/internal/platform"
)

// counters is the content of state/counters.json: the NEXT number per kind (03 §8). The file exists
// from vault creation; allocation happens under the vault lock, which the caller holds.
type counters map[string]int

func readCounters(path string) (counters, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return counters{}, nil
	}
	if err != nil {
		return nil, err
	}
	var c counters
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("%s: %v", path, err)
	}
	return c, nil
}

func (c counters) write(path string) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return platform.AtomicWritePoint("config.counters", path, append(data, '\n'), 0o600)
}

func (c counters) nextOf(kind string) int {
	if n, ok := c[kind]; ok && n > 0 {
		return n
	}
	return 1
}

// Allocate issues count identifiers of kind and records the advanced counter. The caller holds the
// vault lock (03 §8); identifiers are never reused — the counter only moves forward.
func Allocate(countersPath, kind string, count int) ([]string, error) {
	if err := core.ValidKind(kind); err != nil {
		return nil, &core.Error{Code: core.ExitConfigInvalid, Op: "allocate identifiers", Msg: err.Error()}
	}
	if count <= 0 {
		return nil, &core.Error{Code: core.ExitConfigInvalid, Op: "allocate identifiers",
			Msg: fmt.Sprintf("count %d must be positive", count)}
	}
	c, err := readCounters(countersPath)
	if err != nil {
		return nil, err
	}
	next := c.nextOf(kind)
	ids := make([]string, 0, count)
	for i := 0; i < count; i++ {
		ids = append(ids, core.Format(kind, next+i))
	}
	c[kind] = next + count
	if err := c.write(countersPath); err != nil {
		return nil, err
	}
	return ids, nil
}

// Observe reserves the number of a hand-written, well-formed identifier: the counter of the kind
// moves past it, so nothing issued later can collide with it (AR-REQ-0109). An identifier that
// already exists in the vault is the caller's concern; the counter never moves backwards.
func Observe(countersPath, id string) error {
	kind, n, err := core.Parse(id)
	if err != nil {
		return &core.Error{Code: core.ExitConfigInvalid, Op: "reserve identifier", Msg: err.Error()}
	}
	c, err := readCounters(countersPath)
	if err != nil {
		return err
	}
	if n < c.nextOf(kind) {
		return nil // already below the counter: nothing to reserve
	}
	c[kind] = n + 1
	return c.write(countersPath)
}

// CountersSorted returns the kinds of a counters file in canonical order (tests and views).
func CountersSorted(c map[string]int) []string {
	out := make([]string, 0, len(c))
	for k := range c {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
