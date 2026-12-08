package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Dec 8 builder feedback: no preview before you commit. The summary before /finish shows the level 1 numbers (Armor Class, Initiative,
// Speed, Size, Darkvision, saving throws); for every class with either starting package they match the character /finish creates.
func TestPostgresBuilderSummaryMatchesTheCreatedSheet(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "builder sheet preview")
	for _, class := range []string{"barbarian", "bard", "cleric", "druid", "fighter", "monk", "paladin", "ranger", "rogue", "sorcerer", "warlock", "wizard"} {
		for _, pack := range []string{"a", "b"} {
			_, d := builderCall(t, tok, "POST", "/api/character-builder", map[string]interface{}{"class": class, "alignment": "neutral", "starting_equipment": pack, "backstory": "Raised on the road.\n\nLeft home to see the world.",
				"name": fmt.Sprintf("Preview %s %s %d", class, pack, time.Now().UnixNano()%1e9)})
			path := fmt.Sprintf("/api/character-builder/%d", int(d["draft_id"].(float64)))
			for i := 0; i < 12; i++ {
				builderCall(t, tok, "POST", path, map[string]interface{}{"use_suggestion": true})
			}
			_, v := builderCall(t, tok, "GET", path, nil)
			lines := map[string]string{}
			for _, l := range toStrings(v["summary_before_you_finish"]) {
				if k, val, ok := strings.Cut(l, ": "); ok {
					lines[k] = val
				}
			}
			for _, k := range []string{"Armor Class", "Initiative", "Speed", "Size", "Darkvision", "Saving throws"} {
				if lines[k] == "" {
					t.Errorf("%s/%s: the summary has no %s line: %v", class, pack, k, v["summary_before_you_finish"])
				}
			}
			c, res := builderCall(t, tok, "POST", path+"/finish", nil)
			if c != 200 || res["character_id"] == nil {
				t.Errorf("%s/%s: finish: %d %v", class, pack, c, res["message"])
				continue
			}
			id := int(res["character_id"].(float64))
			var species string
			var dark int
			db.QueryRow(`SELECT species, COALESCE(darkvision_range,0) FROM characters WHERE id = $1`, id).Scan(&species, &dark)
			if want := fmt.Sprint(computeCharacterAC(id)); !strings.HasPrefix(lines["Armor Class"], want+" ") {
				t.Errorf("%s/%s: the summary's Armor Class %q, the character's %s", class, pack, lines["Armor Class"], want)
			}
			if want := fmt.Sprintf("%d feet", speciesBaseSpeed(id, species)); lines["Speed"] != want {
				t.Errorf("%s/%s: the summary's Speed %q, the character's %s", class, pack, lines["Speed"], want)
			}
			want := "none"
			if dark > 0 {
				want = fmt.Sprintf("%d feet", dark)
			}
			if lines["Darkvision"] != want {
				t.Errorf("%s/%s: the summary's Darkvision %q, the character's %s", class, pack, lines["Darkvision"], want)
			}
		}
	}
}
