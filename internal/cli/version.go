package cli

import (
	"fmt"
	"io"

	"github.com/AfterLeads/AgentReady/internal/brand"
)

// versionData is what the version command reports.
type versionData struct {
	Version string `json:"version"`
}

// versionCommand prints the version of the engine (04 §2). It reads nothing from disk and starts
// no other program, so it answers at once wherever it runs (AR-NFR-0001).
var versionCommand = &Command{
	Path:    []string{"version"},
	Purpose: "Print the version of the engine.",
	Help:    "The version says which build of the engine is at work. The skills read it before they start, and a report of a problem names it.",
	Examples: []Example{
		{Args: "version", What: "the version, on one line"},
		{Args: "version --json", What: "the version in the JSON envelope, for a script"},
	},
	Data: versionData{},
	Run: func(ctx *Context) error {
		if err := ctx.NoArguments(); err != nil {
			return err
		}
		data := versionData{Version: ctx.call.opt.Version}
		return ctx.Output(data, func(w io.Writer) error {
			_, err := fmt.Fprintln(w, brand.Binary()+" "+data.Version)
			return err
		})
	},
}
