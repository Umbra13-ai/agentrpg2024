package main

import (
	"strings"
	"testing"
	"time"
)

// TestThiefsSecondTurnIsTheCharactersNextSlot (fix plan phase 5, R60): a Thief 17's second turn in round 1 is one more entry of the turn
// order with the same id. While the first has passed and the second is current or still ahead, the pending-turn rule (schedule on and off),
// the status (checkInAt) and the my-turn view read the second as the character's slot, never "done for this round".
func TestThiefsSecondTurnIsTheCharactersNextSlot(t *testing.T) {
	const thief = 5
	entries := []ptEntry{{ID: thief, Name: "Thief", Initiative: 20}, {ID: -1, Name: "Ogre", Initiative: 12, IsMonster: true},
		{ID: thief, Name: "Thief (2nd turn)", Initiative: 10, Second: true}}
	for _, current := range []int{0, 1, 2} {
		c := ptCombat{Round: 1, Index: current, Entries: entries}
		want := 0 // its first slot while it is current or ahead; the second once the first has passed
		if current >= 1 {
			want = 2
		}
		if got := c.slotOf(thief); got != want {
			t.Fatalf("slot with the turn at %d: %d, want %d", current, got, want)
		}
		for _, scheduled := range []bool{false, true} {
			round, code, why := pendingRoundFor(c, c.slotOf(thief), scheduled, 0)
			if code != "" || round != 1 {
				t.Errorf("turn at %d, schedule %v: a turn for the second slot was refused or put off (round %d, %q %s)", current, scheduled, round, code, why)
			}
		}
	}
	// the first slot read directly after it has passed is done for the round with the schedule
	if _, code, _ := pendingRoundFor(ptCombat{Round: 1, Index: 2, Entries: entries[:2]}, 0, true, 0); code != codeTurnAlreadyResolve {
		t.Errorf("a passed slot is done for the round: %q", code)
	}

	opened := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	s, _ := scheduleOf(2)
	in := checkInInputs{State: scheduleOn, Sched: s, Timed: true, Seats: []seatHolder{{1, thief, "Thief"}},
		Round: &roundRecord{ID: 1, Number: 1, Kind: roundCombat, OpenedAt: opened, ClockFrom: opened, Deadline: nullTime(roundDeadline(opened))},
		Turns: map[int]charTurn{thief: {Needs: turnNeed{Kind: needChoose}, How: howOwn}}} // the first turn ended (how: own)
	in.Fight = &checkInFight{Round: 1, Current: 1, SlotSince: opened, Slots: []checkInSlot{{thief, "Thief", true}, {-1, "Ogre", false}, {thief, "Thief (2nd turn)", true}}}
	now := opened.Add(time.Minute)
	if st := statusOfChar(t, checkInAt(in, now), thief); st.Status == statusResolved || strings.Contains(st.Message, "Done for this round") {
		t.Errorf("the Thief's second turn is still ahead but its status is %q: %s", st.Status, st.Message)
	}
	// the second slot has come and passed: now it is done
	in.Fight.Current = 3
	in.Fight.Slots = append(in.Fight.Slots, checkInSlot{-2, "Goblin", false})
	if st := statusOfChar(t, checkInAt(in, now), thief); st.Status != statusResolved {
		t.Errorf("both slots passed but the status is %q: %s", st.Status, st.Message)
	}
}
