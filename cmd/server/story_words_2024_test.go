package main

import (
	"strings"
	"testing"
	"time"
)

// The story page leaves out a narration's closing generic prompt and a player turn's opening retelling of the scene by the story
// clock, and keeps everything else whole (story_words_2024.go). The cases are campaign 1's words of Dec 13 2026, shortened.
func TestStoryWordsLeaveOutPromptAndRecap(t *testing.T) {
	for in, want := range map[string]string{
		"The meal halt is calm for now. What do you do?":                        "The meal halt is calm for now.",
		"No one threatens the caravan.\n\nWhat do you all do next?":             "No one threatens the caravan.",
		"The seller has wraps ready. What does each want to buy at that price?": "The seller has wraps ready. What does each want to buy at that price?",
		"What do you do?": "What do you do?", // nothing else: kept whole
		"He asks what you do for a living. The road is quiet.": "He asks what you do for a living. The road is quiet.",
	} {
		if got := storyNarrationWords(in); got != want {
			t.Errorf("narration %q:\n got  %q\n want %q", in, got, want)
		}
	}
	for _, c := range []struct{ who, in, want string }{
		{"Odalys Wexley", "Day 53, midday meal halt on a broad firm shoulder; a small group of travelers is stopped nearby, one having sneered at the caravan's pace. Odalys takes the midday meal with the party.",
			"Odalys takes the midday meal with the party."},
		{"Brisa Fernhollow", "Day 53, midday meal halt on the firm shoulder. Brisa takes the midday meal beside Ostrel's wagon.", "Brisa takes the midday meal beside Ostrel's wagon."},
		{"Marigold", "Day 25 morning at the halt, about 303 miles north of Blackgate: Marigold eats one breakfast ration and checks her lute.", "Marigold eats one breakfast ration and checks her lute."},
		{"Odalys Wexley", "Day 54, dawn; the night watches passed without alarm, Odalys handed the camp to Rosalind before dawn. Odalys rises from his rest and checks his horse.",
			"Odalys rises from his rest and checks his horse."}, // live, Dec 13 7:10 PM: the recap names him in passing
		{"Brisa Fernhollow", "Day 53, Brisa wakes early and prays. She then checks Ostrel.", "Day 53, Brisa wakes early and prays. She then checks Ostrel."},             // the opening is her action
		{"Rosalind Moonwhisper", "Day 43 afternoon camp: \"Yes, Brisa, thank you,\" Rosalind says.", "Day 43 afternoon camp: \"Yes, Brisa, thank you,\" Rosalind says."}, // the name doesn't follow the colon
		{"Pemberwick Bramblefoot", "Pember thanks the crowd with a bow. Day 2 is behind him.", "Pember thanks the crowd with a bow. Day 2 is behind him."},               // no clock opening
		{"Tamsin Fernhollow", "Day 9 at the stalls.", "Day 9 at the stalls."},                                                                                            // nothing after it
	} {
		if got := storyTurnWords(c.in, c.who); got != c.want {
			t.Errorf("%s %q:\n got  %q\n want %q", c.who, c.in, got, c.want)
		}
	}
	now := time.Now()
	ps := storyPassages([]actionRecord{
		rec(40, "narration", "", "The meal halt is calm for now. What do you do?", "", now, 0, false),
		rec(41, "declare", "Brisa Fernhollow", "Day 53, midday meal halt on the firm shoulder. Brisa rechecks Ostrel's water.", "Action: Day 53, midday meal halt on the firm shoulder. Brisa rechecks Ostrel's water.", now, 2, true),
		rec(42, "search", "Odalys Wexley", "Day 53, midday halt. Odalys watches the travelers' camp.", "Search (Perception/WIS) (proficient): 9 (d20(6) + 3 WIS + 0 prof). No DC was applied: the GM sets it. Day 53, midday halt. Odalys watches the travelers' camp.", now, 3, true),
	}, nil)
	if len(ps) != 3 {
		t.Fatalf("passages: %d", len(ps))
	}
	if ps[0].Text != "The meal halt is calm for now." || ps[1].Text != "Brisa rechecks Ostrel's water." || ps[2].Text != "Odalys watches the travelers' camp." {
		t.Errorf("the story shows: %q / %q / %q", ps[0].Text, ps[1].Text, ps[2].Text)
	}
	if ps[1].Dice != "" || !strings.HasPrefix(ps[2].Dice, "Search (Perception/WIS)") || strings.Contains(ps[2].Dice, "Odalys watches") {
		t.Errorf("rolls are read from the whole words: %q / %q", ps[1].Dice, ps[2].Dice)
	}
}
