package main

import (
	"strings"
	"testing"
)

func TestPlayerText(t *testing.T) {
	cases := map[string]string{
		"Ogre attacks Odalys. Greatclub: 11 vs AC 18 - MISS.":                                                               "Ogre attacks Odalys. Greatclub: MISS.",
		"Goblin B attacks Brisa. Shortbow: 9 with Disadvantage vs AC 16 - MISS.":                                            "Goblin B attacks Brisa. Shortbow: with Disadvantage - MISS.",
		"Rend: 22 vs AC 16 - HIT, 16 Slashing damage (Mage now has 356 HP); Rend: 8 vs AC 16 - MISS":                        "Rend: HIT, 16 Slashing damage (Mage now has 356 HP); Rend: MISS",
		"Rend: 7 with Disadvantage [Bane -1] vs AC 16 - MISS":                                                               "Rend: with Disadvantage [Bane -1] - MISS",
		"Shortbow: 10 with Disadvantage (long range) vs AC 15 - MISS.":                                                      "Shortbow: with Disadvantage (long range) - MISS.",
		"Goblin 1 fails its DEX save (3 vs DC 18) and is outlined.":                                                         "Goblin 1 fails its DEX save and is outlined.",
		"Goblin 1 saves (15 vs DC 18).":                                                                                     "Goblin 1 saves.",
		"Goblin 1: Constitution save 15 vs DC 14, success; Goblin 1 takes 16 poison damage.":                                "Goblin 1: Constitution save, success; Goblin 1 takes 16 poison damage.",
		"Mage tries to grapple Goblin 1: Dexterity saving throw 14 vs DC 17, failure.":                                      "Mage tries to grapple Goblin 1: Dexterity saving throw, failure.",
		"Goblin 2 makes a Charisma save: 12 vs DC 15, failure: it disappears":                                               "Goblin 2 makes a Charisma save, failure: it disappears",
		"Goblin 1 repeats the Wisdom saving throw at the end of its turn and fails (2): the paralyzed condition continues.": "Goblin 1 repeats the Wisdom saving throw at the end of its turn and fails: the paralyzed condition continues.",
		"Goblin 1 tries to escape: 15 (d20 13 + 2) vs DC 17, failure.":                                                      "Goblin 1 tries to escape: failure.",
		"Goblin 1 repeats the WIS save against Slow and succeeds (12): the spell ends on it.":                               "Goblin 1 repeats the WIS save against Slow and succeeds: the spell ends on it.",
		// a player's own numbers stay
		"Attack with Longsword: 23 to hit. HIT! Goblin A takes 9 slashing damage.": "Attack with Longsword: 23 to hit. HIT! Goblin A takes 9 slashing damage.",
		"Dexterity saving throw: d20(5)+3 = 8 vs DC 15 → FAILURE [Bless +1]":       "Dexterity saving throw: d20(5)+3 = 8 vs DC 15 → FAILURE [Bless +1]",
		"Cast Faerie Fire! (DC 18)": "Cast Faerie Fire! (DC 18)",
	}
	for in, want := range cases {
		if got := playerText(in); got != want {
			t.Errorf("playerText(%q)\n got  %q\n want %q", in, got, want)
		}
	}
}

// The DC of a check the GM calls for is the GM's: the shared log and the feeds show the total and the outcome (I-BRI-14).
func TestPlayerTextHidesTheGMsCheckDC(t *testing.T) {
	for in, want := range map[string]string{
		"Perception check: d20(10,1→10)+4 = 14 vs DC 20 → FAILURE":     "Perception check: d20(10,1→10)+4 = 14 → FAILURE",
		"Athletics check (Strength): d20(7)+3 = 10 vs DC 12 → FAILURE": "Athletics check (Strength): d20(7)+3 = 10 → FAILURE",
		"Marigold: looks around - Perception check (DC 20)":            "Marigold: looks around - Perception check",
		// a saver's own line keeps its numbers
		"Dexterity saving throw: d20(5)+3 = 8 vs DC 15 → FAILURE": "Dexterity saving throw: d20(5)+3 = 8 vs DC 15 → FAILURE",
	} {
		if got := playerText(in); got != want {
			t.Errorf("playerText(%q)\n got  %q\n want %q", in, got, want)
		}
	}
}

// TestPlayerTextDropsGMNotes: a bracketed GM note never reaches a player-facing read; gmNotesIn lists it for the GM.
func TestPlayerTextDropsGMNotes(t *testing.T) {
	in := "Rend: HIT, 9 Slashing damage [GM: dealt its normal damage; 5 Fire damage applies instead if x] and more [GM, not applied automatically: a choice of conditions]."
	if got := playerText(in); strings.Contains(got, "[GM") || strings.Contains(got, "Fire") || !strings.Contains(got, "9 Slashing damage") {
		t.Errorf("playerText kept a GM note: %q", got)
	}
	if n := gmNotesIn(in); len(n) != 2 || !strings.HasPrefix(n[0], "GM: dealt") {
		t.Errorf("gmNotesIn: %q", n)
	}
}

// playerTextCorpus: lines in every form playerText reads (game/attack.go, game/save.go, gm_checks.go and the monster routes), and lines it
// must leave alone.
var playerTextCorpus = []string{
	"Ogre attacks Odalys. Greatclub: 11 vs AC 18 - MISS.",
	"Goblin B attacks Brisa. Shortbow: 9 with Disadvantage vs AC 16 - MISS.",
	"Rend: 22 vs AC 16 - HIT, 16 Slashing damage (Mage now has 356 HP); Rend: 8 vs AC 16 - MISS",
	"Rend: 7 with Disadvantage [Bane -1] vs AC 16 - MISS",
	"Shortbow: 10 with Disadvantage (long range) vs AC 15 - MISS.",
	"Bite: 19 with Advantage (Pack Tactics) (Advantage from Faerie Fire and Disadvantage from long range cancel: one d20) vs AC 14 - HIT",
	"Scimitar: 14 to hit - HIT, 5 Slashing damage",
	"Scimitar:\t14 to hit - MISS",
	"Goblin 1 fails its DEX save (3 vs DC 18) and is outlined.",
	"Tamsin fails the Constitution saving throw (8 vs DC 13; d20 6 + 2) and has the Poisoned condition",
	"Goblin 1 saves (15 vs DC 18).",
	"Goblin 1: Constitution save 15 vs DC 14, success; Goblin 1 takes 16 poison damage.",
	"Mage tries to grapple Goblin 1: Dexterity saving throw 14 vs DC 17, failure.",
	"Goblin 2 makes a Charisma save: 12 vs DC 15, failure: it disappears",
	"Goblin 1 repeats the Wisdom saving throw at the end of its turn and fails (2): the paralyzed condition continues.",
	"Goblin 1 tries to escape: 15 (d20 13 + 2) vs DC 17, failure.",
	"Goblin 1 repeats the WIS save against Slow and succeeds (12): the spell ends on it.",
	"Goblin 1 saves (-1) against the breath.",
	"Perception check: d20(10,1→10)+4 = 14 vs DC 20 → FAILURE",
	"Athletics check (Strength): d20(7)+3 = 10 vs DC 12 -> FAILURE",
	"Marigold: looks around - Perception check (DC 20)",
	"Note:   spaced out",
	"Rend: HIT, 9 Slashing damage [GM: dealt its normal damage; 5 Fire damage applies instead if x] and more [GM, not applied automatically: a choice].",
	// left alone
	"Attack with Longsword: 23 to hit. HIT! Goblin A takes 9 slashing damage.",
	"Dexterity saving throw: d20(5)+3 = 8 vs DC 15 → FAILURE [Bless +1]",
	"Cast Faerie Fire! (DC 18)",
	"Pember casts Mage Hand to ease the parlor door open a finger's width; nothing answers.",
	"The soldier fails to notice; Tamsin saves the day (twice).",
	"",
}

// TestPlayerTextRuleNeedsAreExact: a rule runs only on a text holding one of its needs, so every match it can find must hold one, and the
// filter gives what running every pattern on every text gives.
func TestPlayerTextRuleNeedsAreExact(t *testing.T) {
	holdsNeed := func(s string, needs []string) bool {
		for _, n := range needs {
			if strings.Contains(s, n) {
				return true
			}
		}
		return false
	}
	for i, r := range playerTextRules {
		if len(r.needs) == 0 {
			t.Errorf("rule %d (%s) names no text it needs", i, r.re)
		}
		for _, line := range playerTextCorpus {
			for _, m := range r.re.FindAllString(line, -1) {
				if !holdsNeed(m, r.needs) {
					t.Errorf("rule %d (%s) matched %q, which holds none of %q", i, r.re, m, r.needs)
				}
			}
		}
	}
	for _, m := range gmNoteRe.FindAllString(strings.Join(playerTextCorpus, "\n"), -1) {
		if !strings.Contains(m, gmNoteMark) {
			t.Errorf("a GM note without %q: %q", gmNoteMark, m)
		}
	}
	unguarded := func(s string) string {
		s = gmNoteRe.ReplaceAllString(s, "")
		for _, r := range playerTextRules {
			s = r.re.ReplaceAllString(s, r.repl)
		}
		return s
	}
	changed := 0
	for _, line := range playerTextCorpus {
		if got, want := playerText(line), unguarded(line); got != want {
			t.Errorf("playerText(%q) = %q, every pattern unguarded gives %q", line, got, want)
		}
		if playerText(line) != line {
			changed++
		}
	}
	if changed < 20 {
		t.Errorf("the corpus exercises too few rules: %d lines changed", changed)
	}
}

// TestGMSetSaveDCIsHidden (fix plan phase 5, step 52, code review R57): the DC of a saving throw the GM calls for is hidden from players, as a
// check's is.
func TestGMSetSaveDCIsHidden(t *testing.T) {
	for _, in := range []string{"Osric: Dexterity saving throw (DC 15)", "Osric: Perception check (DC 12)"} {
		if out := playerText(in); strings.Contains(out, "DC") {
			t.Errorf("playerText(%q) = %q (a GM-set DC shown)", in, out)
		}
	}
}
