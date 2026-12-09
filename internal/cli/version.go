package cli

import (
	"fmt"
	"io"
	"runtime"

	"github.com/AfterLeads/AgentReady/internal/brand"
)

// versionData is what the version command reports (04 §2): the version, the Go toolchain and
// platform it was built for, and the commit and build time when set at build time.
type versionData struct {
	Version   string `json:"version"`
	Go        string `json:"go"`
	Platform  string `json:"platform"`
	Commit    string `json:"commit,omitempty"`
	BuildTime string `json:"build_time,omitempty"`
}

// versionCommand prints the version and build facts of the engine (04 §2). It reads nothing from
// disk and starts no other program, so it answers at once wherever it runs (AR-NFR-0001).
var versionCommand = &Command{
	Path:    []string{"version"},
	Purpose: "Print the version and build facts of the engine.",
	Help:    "The first line is the version in the form every skill reads; the build facts follow it (Go version and platform, plus commit and build time when set at build time). A report of a problem names its output.",
	Examples: []Example{
		{Args: "version", What: "the version and build facts"},
		{Args: "version --json", What: "the version and build facts in the JSON envelope, for a script"},
	},
	Data: versionData{},
	Run: func(ctx *Context) error {
		if err := ctx.NoArguments(); err != nil {
			return err
		}
		data := versionData{
			Version:   ctx.call.opt.Version,
			Go:        runtime.Version(),
			Platform:  runtime.GOOS + "/" + runtime.GOARCH,
			Commit:    ctx.call.opt.Commit,
			BuildTime: ctx.call.opt.BuildTime,
		}
		return ctx.Output(data, func(w io.Writer) error {
			if _, err := fmt.Fprintln(w, brand.Binary()+" "+data.Version); err != nil {
				return err
			}
			if ctx.Quiet {
				return nil
			}
			if _, err := fmt.Fprintf(w, "Go      : %s\nPlatform: %s\n", data.Go, data.Platform); err != nil {
				return err
			}
			if data.Commit != "" {
				if _, err := fmt.Fprintf(w, "Commit  : %s\n", data.Commit); err != nil {
					return err
				}
			}
			if data.BuildTime != "" {
				if _, err := fmt.Fprintf(w, "Built   : %s\n", data.BuildTime); err != nil {
					return err
				}
			}
			return nil
		})
	},
}
