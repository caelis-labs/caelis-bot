package api

const RenewalTurnThreshold = 200

// ResidentCompletions is stored with the native binding. Historical pages,
// reconnects and callbacks can all report the same terminal turn. Once the
// threshold is proven, no more IDs or writes are needed for this session.
type ResidentCompletions struct {
	Session string
	Turns   map[string]bool
}

func (c *ResidentCompletions) Record(session, turn string) bool {
	if session == "" || turn == "" {
		return false
	}
	if c.Session != session {
		*c = ResidentCompletions{Session: session}
	}
	if len(c.Turns) >= RenewalTurnThreshold || c.Turns[turn] {
		return false
	}
	if c.Turns == nil {
		c.Turns = make(map[string]bool)
	}
	c.Turns[turn] = true
	return true
}

func (c ResidentCompletions) Count(session string) int {
	if c.Session != session {
		return 0
	}
	return len(c.Turns)
}
