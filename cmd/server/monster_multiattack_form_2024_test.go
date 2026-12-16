package main

import (
	"fmt"
	"strings"
	"testing"
)

// One reader of a Multiattack (readMultiattack): the plan a whole Multiattack rolls, in the 2024 wording and the older one GMs import (invented
// sentences, written for this test); every SRD Multiattack's plan, declared back, is accepted as a whole reading, and its parts sent one by one
// fit until the plan is used up.
func TestMultiattackReadsEveryWording(t *testing.T) {
	acts := []srdMonsterEntry{
		{Name: "Bite", Text: "Melee Attack Roll: +5, reach 5 ft. Hit: 7 (1d10 + 2) Piercing damage."},
		{Name: "Claw", Text: "Melee Attack Roll: +5, reach 5 ft. Hit: 5 (1d6 + 2) Slashing damage."},
		{Name: "Tail", Text: "Melee Attack Roll: +5, reach 10 ft. Hit: 6 (1d8 + 2) Bludgeoning damage."},
		{Name: "Frightful Presence", Text: "Wisdom Saving Throw: DC 13, each creature in a 30-foot Emanation. Failure: The target has the Frightened condition until the end of its next turn."},
		{Name: "Spit", Text: "Ranged Attack Roll: +5, range 30 ft. Hit: 4 (1d4 + 2) Acid damage."},
	}
	cases := []struct{ text, plan, uses string }{
		{"The beast makes two Claw attacks and one Bite attack.", "Bite,Claw,Claw", ""},
		{"The beast makes three attacks: one with its bite and two with its claws.", "Bite,Claw,Claw", ""},
		{"The beast makes two attacks with its claws.", "Claw,Claw", ""},
		{"The beast attacks twice with its claws.", "Claw,Claw", ""},
		{"The beast makes a bite attack and two claw attacks.", "Bite,Claw,Claw", ""},
		{"The beast makes 2 claw attacks.", "Claw,Claw", ""},
		{"The beast makes two Claw attacks, one Bite attack and one Tail attack.", "Bite,Claw,Claw,Tail", ""},
		{"The beast can use its Frightful Presence. It then makes three attacks: one with its bite and two with its claws.", "Bite,Claw,Claw", "frightful presence"},
		{"The beast makes two Claw attacks and uses Frightful Presence.", "Claw,Claw", "frightful presence"},
		{"The beast makes two melee attacks.", "choice", ""},
		{"The beast makes one Bite attack or two Claw attacks.", "choice", ""},
		{"The beast makes three attacks, using Claw or Spit in any combination.", "choice", ""},
	}
	for _, c := range cases {
		m := inventedMonster("Test Wording Beast", "Beast", nil, append([]srdMonsterEntry{{Name: "Multiattack", Text: c.text}}, acts...))
		rows := actionRowsOf(m)
		f := readMultiattack(c.text, rows)
		plan, problem := f.plan(rows, c.text)
		got := "choice"
		if problem == "" {
			var names []string
			for _, p := range plan {
				names = append(names, p.Name)
			}
			got = strings.Join(names, ",")
		}
		var uses []string
		for _, u := range f.Uses {
			uses = append(uses, strings.Join(u.Names, "|"))
		}
		if got != c.plan || strings.Join(uses, ",") != c.uses {
			t.Errorf("%q: plan %s uses %v, want %s uses %s", c.text, got, uses, c.plan, c.uses)
		}
	}
	if f := readMultiattack("The beast makes two melee attacks.", actionRowsOf(inventedMonster("Test Wording Beast", "Beast", nil, append([]srdMonsterEntry{{Name: "Multiattack", Text: "x"}}, acts...)))); fmt.Sprint(f.Slots[0].Names) != "[bite claw tail]" {
		t.Errorf("two melee attacks offers the melee attacks: %v", f.Slots[0].Names)
	}

	checked := 0
	for _, m := range srdMonsters2024() {
		rows := actionRowsOf(m)
		for _, e := range m.Actions {
			if !strings.HasPrefix(e.Name, "Multiattack") {
				continue
			}
			plan, problem := multiattackPlan(e.Text, rows)
			if problem != "" {
				continue
			}
			checked++
			var names []string
			for _, p := range plan {
				names = append(names, p.Name)
			}
			if _, _, _, why := multiattackChosen(e.Text, rows, names); why != "" {
				t.Errorf("%s: its own plan %v declared back is refused: %s", m.Name, names, why)
			}
			f := readMultiattack(e.Text, rows)
			var made []string
			for _, n := range names {
				made = append(made, strings.ToLower(stripUsage(n)))
				if why := f.partsFit(made, nil, nil, false); why != "" {
					t.Errorf("%s: %v sent one by one: %s", m.Name, made, why)
				}
			}
			if len(made) > 0 && len(made) == f.capacityMax() && f.partsFit(append(made, made[0]), nil, nil, false) == "" {
				t.Errorf("%s: one attack past its plan %v still fits", m.Name, made)
			}
		}
	}
	if checked < 130 { // the others offer a choice: declared or sent one by one
		t.Errorf("only %d SRD Multiattacks checked", checked)
	}
}
