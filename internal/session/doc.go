// Package session is layer 3 (02 §3): the sessions of the agents — who works in which worktree,
// with which tool — and, with later features, their leases, checkpoints and recovery. A session is
// a fact of the log (ADR-005): its record and the pointer of its worktree are caches of it.
package session
