package cli

import (
	"encoding/json"
	"fmt"

	"github.com/AfterLeads/AgentReady/internal/core"
)

// API is the version of the JSON envelope.
const API = 1

// Envelope is the one shape of the machine output (04 §5): whether the command did its work, the
// command, the version of the engine, the version of the envelope, the data of the command, the
// warnings and — when the command refused — the failure.
type Envelope struct {
	OK       bool          `json:"ok"`
	Command  string        `json:"command"`
	Version  string        `json:"version"`
	API      int           `json:"api"`
	Data     any           `json:"data"`
	Warnings []Warning     `json:"warnings"`
	Error    *core.Failure `json:"error"`
}

// Warning is something a command wants said without refusing (02 §9): it never changes the exit
// code.
type Warning struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// write prints one envelope: compact, one line, nothing on the error stream. Warnings are an
// array, never null.
func (c *call) write(e Envelope) error {
	e.Version, e.API = c.opt.Version, API
	if e.Warnings == nil {
		e.Warnings = []Warning{}
	}
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(c.opt.Stdout, string(data))
	return err
}
