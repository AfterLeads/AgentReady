// Package platform isolates operating-system-specific behaviour (layer 0): atomic file writes with
// user-only permissions, canonical text normalisation, missing-path classification, process launch
// and process-tree termination, OS file locks, process liveness probes, terminal detection, and
// test fault-injection points.
package platform
