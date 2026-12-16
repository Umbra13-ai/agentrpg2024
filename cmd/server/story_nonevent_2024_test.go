package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestStoryNonEvent: storyNonEventShapes finds a clause that lists what didn't happen, on the real narrations and rulings of the Dec 15
// 2026 instruction audit (campaign 1's narrations, campaign 94's rulings), and leaves alone a single non-event, a condition, a line of
// speech and a sentence whose words only look like a list.
func TestStoryNonEvent(t *testing.T) {
	for _, tc := range []struct{ text, want string }{
		{"Ottoline backs one firsthand route question, with launch, landing and return, before any hire price. A boat without a route does not meet her condition. No fare, purchase or boarding.",
			"No fare, purchase or boarding"},
		{"Tamsin backs one question about a recent round trip before any price. She checks the lane footing and would leave if the rower cannot name a firsthand route. No hire, payment, or boarding.",
			"No hire, payment, or boarding"},
		{"Pember keeps his two silver and does not buy a wrap. He backs the daylight estimate from the known firm bank, with the cord on this side and the ritual up to Ottoline. No crossing, fare, or spending for anyone else.",
			"No crossing, fare, or spending for anyone else"},
		{"Ottoline backs camp and a paired watch. No raft or crossing is chosen. The parcel stays tied.", "No raft or crossing is chosen"},
		{"From beside Ostrel’s wagon, Rosalind scans the road ahead and northern verge. She spots no approaching figure or movement in the brush, and nothing changes around the covered cart. The four travelers remain in view.",
			"She spots no approaching figure or movement in the brush, and nothing changes around the covered cart"},
		{"Rosalind keeps pace beside Ostrel's wagon, watching the forward verge and road. No rider or fresh sign emerges from the stretches already watched, and no trouble interrupts the column.",
			"No rider or fresh sign emerges from the stretches already watched, and no trouble interrupts the column"},
		{"Brisa lowers her hand from her mace and remains beside Ostrel. The watcher stays in view beside the other travelers; all four keep their hands visible. No one advances on the wagons or reaches for a weapon.",
			"No one advances on the wagons or reaches for a weapon"},
		{"She watches the travelers’ hands and the covered cart. The four keep their hands visible; no one approaches the wagons or reaches for a weapon.",
			"no one approaches the wagons or reaches for a weapon"},
		{"The clearing stays quiet. No time or resources changed.", "No time or resources changed"},
		{"Tamsin backs one set. Nobody has gone, cast, or crossed on this turn.", "Nobody has gone, cast, or crossed on this turn"},

		{"The rower shakes his head. No one answers.", ""},
		{"A few people pause at the market edge, and two silver pieces land in Pember’s hat. No one stops to tell them about a crossing.", ""},
		{"A hand lifts briefly; the third stranger glances toward that patch of brush. No weapon is drawn and nothing is launched.", ""},
		{"The next draw is Day 34: with two rations in each pack now, each would have one left afterward if nothing changes.", ""},
		{"Rain runs off the dome. Nobody comes up from the water or down the lane.", ""},
		{"No one knows whether the bridge holds or falls.", ""},
		{"No sword or shield can save him now.", ""},
		{"No man, woman or child survives the fire.", ""},
		{"“No fare, no boat,” the rower says.", ""},
		{"He speaks the command word. Nothing happens.", ""},
		{"The leader lets Marigold finish, then gives a curt nod. “One gold for the four of us.” Odalys keeps his rear watch; nothing approaches from the southern backtrail or eastern bank.", ""},
	} {
		if got := storyNonEvent(tc.text); got != tc.want {
			t.Errorf("%q:\n got %q\nwant %q", tc.text, got, tc.want)
		}
		if note := storyNonEventNote(tc.text); (note != "") != (tc.want != "") || (tc.want != "" && !strings.Contains(note, `"`+tc.want+`"`)) {
			t.Errorf("%q: note %q", tc.text, note)
		}
	}
}

// TestNoOtherNonEventShape: only storyNonEventShapes (story_words_2024.go) reads a text for what didn't happen, so the narrate reply and
// any later reader of a ruling share one list of shapes. A regular expression elsewhere that names "nothing changes" or "no one"/"nobody"
// as a pattern fails.
func TestNoOtherNonEventShape(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "story_words_2024.go" {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		fs := token.NewFileSet()
		file, err := parser.ParseFile(fs, f, src, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !strings.HasPrefix(sel.Sel.Name, "MustCompile") && sel.Sel.Name != "Compile" || len(call.Args) == 0 {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok {
				return true
			}
			pat, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			p := strings.ToLower(pat)
			if strings.Contains(p, "nothing") && strings.Contains(p, "chang") || strings.Contains(p, "no one") || strings.Contains(p, "nobody") {
				t.Errorf("%s: a pattern for what didn't happen (%q); add its shape to storyNonEventShapes (story_words_2024.go)", fs.Position(lit.Pos()), pat)
			}
			return true
		})
	}
}
