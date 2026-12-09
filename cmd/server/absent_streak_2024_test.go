package main

import "testing"

// Ticket #14 (I-ALDEN-20): a seat that missed many rounds this week but is playing now gets no ticket; the 50% and free-care rules
// wait for 3 missed in a row now, and 12 in a row files on its own.
func TestAbsentNeedsCurrentStreak(t *testing.T) {
	for _, c := range []struct {
		s             seatAbsence
		absent, cared bool
	}{
		{seatAbsence{Missed: 80, Total: 149, Streak: 0, Rations: 3}, false, false}, // Kethra: playing every round now
		{seatAbsence{Missed: 80, Total: 149, Streak: 2, Heals: 2}, false, false},
		{seatAbsence{Missed: 80, Total: 149, Streak: 3, Rations: 3}, true, true},
		{seatAbsence{Missed: 12, Total: 100, Streak: 12}, true, false},
		{seatAbsence{Missed: 5, Total: 40, Streak: 5}, false, false},
	} {
		if c.s.absent() != c.absent || c.s.freeCare() != c.cared {
			t.Errorf("%+v: absent %v freeCare %v, want %v %v", c.s, c.s.absent(), c.s.freeCare(), c.absent, c.cared)
		}
	}
}
