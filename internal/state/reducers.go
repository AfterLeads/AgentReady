package state

import "github.com/afterleads/agentready/internal/eventlog"

// Reducers of the kernel event types.
func init() {
	On("vault.initialised", func(s *Snapshot, e eventlog.Event) {
		s.Mode = e.Str("mode")
		s.DefaultBranch = e.Str("default_branch")
	})
	On("init.step.completed", func(s *Snapshot, e eventlog.Event) {
		step := e.Str("step")
		for _, x := range s.InitSteps {
			if x == step {
				return
			}
		}
		s.InitSteps = append(s.InitSteps, step)
	})
	On("protection.started", func(s *Snapshot, e eventlog.Event) {
		s.Protected[e.Subject["branch"]] = e.Str("base")
	})
	On("hooks.installed", func(s *Snapshot, e eventlog.Event) { s.Hooks = "installed" })
	On("hooks.repaired", func(s *Snapshot, e eventlog.Event) { s.Hooks = "installed" })
	On("remote.trusted", func(s *Snapshot, e eventlog.Event) { s.Remotes[e.Subject["remote"]] = e.Str("url") })
	On("stop.set", func(s *Snapshot, e eventlog.Event) {
		by := e.Actor.Session
		if by == "" {
			by = e.Actor.Role
		}
		if by == "" {
			by = "human"
		}
		s.Stop = &Stop{Reason: e.Str("reason"), By: by, At: e.TS}
	})
	On("stop.cleared", func(s *Snapshot, e eventlog.Event) { s.Stop = nil })
	On("session.started", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["session"]
		s.Sessions[id] = &Session{ID: id, Tool: e.Str("tool"), Model: e.Str("model"), Role: e.Str("role"), Worktree: e.Str("worktree"), Host: e.Str("host"), Started: e.TS}
	})
	end := func(s *Snapshot, e eventlog.Event) {
		if x, ok := s.Sessions[e.Subject["session"]]; ok && x.Ended == "" {
			x.Ended = e.TS
			x.Note = e.Str("note")
		}
	}
	On("session.ended", end)
	On("session.usage", func(s *Snapshot, e eventlog.Event) {
		if x, ok := s.Sessions[e.Subject["session"]]; ok {
			x.TokensIn += int64(e.Int("input_tokens"))
			x.TokensOut += int64(e.Int("output_tokens"))
			x.Usage++
		}
	})
	On("session.takeover", end)
	On("adapter.installed", func(s *Snapshot, e eventlog.Event) { s.Adapters[e.Subject["tool"]] = e.Str("version") })
	On("adapter.updated", func(s *Snapshot, e eventlog.Event) { s.Adapters[e.Subject["tool"]] = e.Str("version") })
	On("adapter.removed", func(s *Snapshot, e eventlog.Event) { delete(s.Adapters, e.Subject["tool"]) })
	On("engine.uninstalled", func(s *Snapshot, e eventlog.Event) {
		// A later init installs the hooks again: their step is no longer done.
		s.Hooks = ""
		s.Adapters = map[string]string{}
		steps := s.InitSteps[:0]
		for _, x := range s.InitSteps {
			if x != "hooks" {
				steps = append(steps, x)
			}
		}
		s.InitSteps = steps
	})
	On("phase.closed", func(s *Snapshot, e eventlog.Event) {
		id := e.Subject["phase"]
		s.Phases[id] = &Phase{ID: id, Status: "closed", ClosedAt: e.TS, Tag: e.Str("tag"), Head: e.Str("head"), Run: e.Str("run"),
			Approval: e.Str("approval"), Integration: e.Str("integration"), MergeCommit: e.Str("merge_commit")}
	})
}
