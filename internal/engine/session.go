package engine

import (
	"os"
	"time"

	"github.com/afterleads/agentready/internal/core"
	"github.com/afterleads/agentready/internal/state"
)

// SessionLeaseLive reports whether a session was active within the lease period (limits.lease_minutes).
func SessionLeaseLive(e *Engine, s *state.Session) bool {
	last := s.LastSeen
	if last == "" {
		last = s.Started
	}
	t, err := core.ParseTime(last)
	if err != nil {
		return true
	}
	return e.Now().Sub(t) < time.Duration(e.Cfg.Limits.LeaseMinutes)*time.Minute
}

// RemoveFile removes a file; a missing file is fine.
func RemoveFile(p string) error {
	if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
		return core.M("AR-E0106", "{path}", p, "{reason}", err.Error())
	}
	return nil
}

// RequireSession returns the live session in use, or a usage error naming the command.
func (e *Engine) RequireSession(cmd string) (*state.Session, error) {
	id := e.SessionID()
	if id == "" {
		return nil, core.M("AR-E0504", "{cmd}", cmd)
	}
	s, ok := e.State.Sessions[id]
	if !ok {
		return nil, core.M("AR-E0502", "{id}", id)
	}
	if s.Ended != "" {
		return nil, core.M("AR-E0505", "{id}", id)
	}
	return s, nil
}

// RequireRole refuses a command for a session whose role may not run it. Without any session the command is
// treated as a human's and allowed.
func (e *Engine) RequireRole(cmd string, allowed ...string) error {
	id := e.SessionID()
	if id == "" {
		return nil
	}
	s, ok := e.State.Sessions[id]
	if !ok {
		return core.M("AR-E0502", "{id}", id)
	}
	for _, r := range allowed {
		if s.Role == r {
			return nil
		}
	}
	do := "use a session with the role " + allowed[0]
	if live := e.liveRoleSession(allowed); e.Env.Session == "" && live != "" {
		// no --session: the command most likely came from that session, which shares this worktree and must name itself
		do = "the " + e.State.Sessions[live].Role + " session " + live + " is live in this worktree: run the command again with --session " + live
	}
	return core.M("AR-E0503", "{role}", s.Role, "{cmd}", cmd, "{do}", do)
}

// liveRoleSession returns the one live session of this worktree whose role is among roles, or "".
func (e *Engine) liveRoleSession(roles []string) string {
	var found []string
	for _, s := range e.State.LiveSessions() {
		if s.Worktree != e.WorktreeName() {
			continue
		}
		for _, r := range roles {
			if s.Role == r {
				found = append(found, s.ID)
			}
		}
	}
	if len(found) == 1 {
		return found[0]
	}
	return ""
}
