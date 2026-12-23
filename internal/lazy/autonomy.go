package lazy

// Outcome is what happened to one feature in an area of the code once a person or a tripwire looked at it.
type Outcome int

const (
	// Accepted: the person accepted the feature at the checkpoint unchanged.
	Accepted Outcome = iota
	// TurnedDown: the person turned the feature down at the checkpoint.
	TurnedDown
	// Tripwire: a tripwire fired on the feature.
	Tripwire
	// Escaped: a defect in the feature was found after the person accepted it.
	Escaped
)

// Level is how much may run unattended in an area.
type Level int

const (
	// Watched: only T0 merges without a listing; T1 and T2 are listed for the checkpoint.
	Watched Level = iota
	// Standard: T1 merges without a listing; T2 is listed (the starting level).
	Standard
	// Trusted: T1 and T2 merge without a listing (T2 still needs two reviewers); only the summary lists them.
	Trusted
)

// Ledger is the track record of one area (a component of the plan).
type Ledger struct {
	Level  Level
	Streak int // accepted features in a row since the last change of level
	Up     int // accepted features in a row that raise a level; 0: UpAfter
}

// UpAfter is how many accepted features in a row raise an area one level.
const UpAfter = 8

// UpAfterOneModel is the slower climb when every reviewer runs on the builder's model family.
const UpAfterOneModel = 12

// Record moves the ledger after one outcome. Trust grows slowly and falls fast: one turned-down feature drops a
// level, a tripwire or an escaped defect drops the area to Watched.
func (l Ledger) Record(o Outcome) Ledger {
	switch o {
	case Accepted:
		l.Streak++
		up := l.Up
		if up <= 0 {
			up = UpAfter
		}
		if l.Streak >= up && l.Level < Trusted {
			l.Level++
			l.Streak = 0
		}
	case TurnedDown:
		if l.Level > Watched {
			l.Level--
		}
		l.Streak = 0
	case Tripwire, Escaped:
		l.Level, l.Streak = Watched, 0
	}
	return l
}

// AutoTier is the highest tier that merges without a listing at this level. The mandate caps it: below Trusted
// the mandate's AutoTier is the ceiling, at Trusted its CheckpointTier is. T3 never merges unattended.
func (l Ledger) AutoTier(m Mandate) Tier {
	m = m.Defaults()
	var t Tier
	switch l.Level {
	case Watched:
		t = T0
	case Standard:
		t = min(T1, m.AutoTier)
	case Trusted:
		t = min(T2, m.CheckpointTier)
	}
	return t
}
