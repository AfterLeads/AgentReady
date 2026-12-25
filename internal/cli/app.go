package cli

import (
	"strings"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/engine"
	"github.com/afterleads/agentready/internal/platform"
)

// App holds what a command resolved lazily (vault, configuration, state); it is released after the command.
type App struct {
	closers []func()
	eng     *engine.Engine
}

// Close releases what the command acquired.
func (a *App) Close() {
	for i := len(a.closers) - 1; i >= 0; i-- {
		a.closers[i]()
	}
	a.closers = nil
}

func (c *Ctx) appState() *App {
	if c.app == nil {
		c.app = &App{}
	}
	return c.app
}

// getenv reads the environment through the injected IO.
func (c *Ctx) getenv(k string) string {
	if c.IO.Getenv == nil {
		return ""
	}
	return c.IO.Getenv(k)
}

// EngineEnv builds the engine environment from the global flags and the process.
func (c *Ctx) EngineEnv() (engine.Env, error) {
	cwd := c.IO.Cwd
	if cwd == "" {
		var err error
		if cwd, err = platform.Getwd(); err != nil {
			return engine.Env{}, core.Internal(err)
		}
	}
	vaultPath := c.G.Vault
	if vaultPath == "" && !c.vaultEnvOff {
		vaultPath = c.getenv("AGENTREADY_VAULT")
	}
	session := c.G.Session
	if session == "" {
		session = c.getenv("AGENTREADY_SESSION")
	}
	clock := c.IO.Clock
	if clock == nil {
		clock = core.SystemClock{}
	}
	return engine.Env{Cwd: cwd, Vault: vaultPath, Session: strings.TrimSpace(session), Getenv: c.getenv, Clock: clock, Random: core.SystemRandom{}}, nil
}

// Engine opens the project's engine once per command.
func (c *Ctx) Engine() (*engine.Engine, error) {
	a := c.appState()
	if a.eng != nil {
		return a.eng, nil
	}
	env, err := c.EngineEnv()
	if err != nil {
		return nil, err
	}
	e, err := engine.Open(env)
	if err != nil {
		return nil, err
	}
	a.eng = e
	if c.Cmd != nil {
		e.PolicyExempt = policyExempt[c.Cmd.Path]
		if (c.Cmd.Mutates || c.Cmd.Path == "doctor") && !runsDuringStop(c) {
			if err := e.Stopped(); err != nil {
				return nil, err
			}
		}
	}
	return e, nil
}

// runsDuringStop lists the changing commands that still run after `stop`: stop itself, which also
// clears it, and doctor without --fix. Reading commands never change state and are not refused.
func runsDuringStop(c *Ctx) bool {
	switch c.Cmd.Path {
	case "stop", "hooks install", "hooks repair", "remote trust", "uninstall", "vault import":
		return true
	case "doctor":
		return !c.Bool("fix")
	case "merge":
		return c.Bool("preview") // a preview changes nothing
	case "undo":
		return c.Bool("list")
	}
	return false
}

// policyExempt lists the commands that run while config.yaml is weaker than the approved policy: filing and deciding
// the policy request, stopping, and the repairs that never touch a guard.
var policyExempt = map[string]bool{
	"request policy": true, "request list": true, "request show": true, "request cancel": true,
	"init": true, "approve": true, "deny": true, "stop": true, "key rotate": true, "doctor": true, "state rebuild": true,
	"hooks install": true, "hooks repair": true, "remote trust": true, "uninstall": true, "vault import": true,
}
