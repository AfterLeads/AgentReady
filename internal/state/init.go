package state

// Initialisation is what the snapshot holds of the making of a vault (04 §3.1): whether the vault
// is initialised, in which mode, on which default branch and when, and the steps after it that
// were completed, each with the time of the first time it completed.
type Initialisation struct {
	Done          bool              `json:"done"`
	Mode          string            `json:"mode"`
	DefaultBranch string            `json:"default_branch"`
	At            string            `json:"at"`
	Steps         map[string]string `json:"steps"`
}

// Initialised returns what the snapshot holds of the making of the vault. A vault that was
// never initialised has no mode, no branch and no step. The snapshot is read, never changed.
func Initialised(snap Snapshot) Initialisation {
	out := Initialisation{Done: snap.Data["initialised"] == true, Steps: map[string]string{}}
	made := object(snap.Data, "initialisation")
	out.Mode, out.DefaultBranch, out.At = text(made["mode"]), text(made["default_branch"]), text(made["at"])
	for step, at := range object(snap.Data, "init_steps") {
		out.Steps[step] = text(at)
	}
	return out
}
