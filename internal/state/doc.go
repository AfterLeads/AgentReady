// Package state is layer 2 of the engine (02 §3): the projection reducers over the event log, the
// snapshot write and load with automatic catch-up and rebuild (03 §5, ADR-005). Only state writes
// the snapshot; everything here is a pure function of the log except the snapshot write itself.
package state
