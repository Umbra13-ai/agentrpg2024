package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestPostgresChronicleRoundPages: a Chronicle page is one round (owner, Dec 6: "1 full round per page, with the flow being: player 1's
// narration of their intention on a player narration card; the server roll ... on a roll card; then the GM's resolution ... then move on
// to the next player"). A round of two players, each with an intention, a roll and the GM's resolution, is one page in that order; a round
// with no rolls has no roll on any card; narrations written after the round closed resolve its players and go back to it, one each,
// interleaved; ?id= of any entry finds its page; the story's length is its pages; entries from before the rounds are paged by rebuilt rounds (a player's second turn opens the next).
func TestPostgresChronicleRoundPages(t *testing.T) {
	testPostgres(t)
	_, _, camp, chars, _ := pgFightWith(t, "chron rounds", 2)
	names := make([]string, len(chars))
	for i, c := range chars {
		if err := db.QueryRow(`SELECT name FROM characters WHERE id = $1`, c).Scan(&names[i]); err != nil {
			t.Fatal(err)
		}
	}
	pgExec(t, `DELETE FROM actions WHERE lobby_id = $1`, camp)
	pgExec(t, `DELETE FROM campaign_rounds WHERE lobby_id = $1`, camp)
	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	at := func(min int) time.Time { return base.Add(time.Duration(min) * time.Minute) }
	round := func(n, min int) {
		pgExec(t, `INSERT INTO campaign_rounds (lobby_id, kind, number, opened_at, clock_from, closed_at) VALUES ($1, 'combat', $2, $3, $3, $3)`, camp, n, at(min))
	}
	ids := map[string]string{}
	narrate := func(key, text string, min int) {
		var id int
		if err := db.QueryRow(`INSERT INTO actions (lobby_id, action_type, description, result, created_at) VALUES ($1, 'narration', $2, '', $3) RETURNING id`,
			camp, text, at(min)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[key] = fmt.Sprintf("e%d", id)
	}
	act := func(key string, char int, typ, said, result string, min int) {
		var id int
		if err := db.QueryRow(`INSERT INTO actions (lobby_id, character_id, action_type, description, result, by_player, created_at) VALUES ($1, $2, $3, $4, $5, true, $6) RETURNING id`,
			camp, char, typ, said, result, at(min)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids[key] = fmt.Sprintf("e%d", id)
	}
	// before the rounds: a scene, a player's answer to it, the GM's answer to that
	narrate("pre0", "The road opens onto a ruined watchtower.", 0)
	act("pre1", chars[0], "dash", "I jog ahead to the tower door.", "", 1)
	narrate("pre2", "The door hangs from one hinge.", 2)
	act("pre3", chars[1], "dash", "I follow, bow ready.", "", 3)
	narrate("pre4", "Dust drifts down from the arrow slits.", 4)
	act("pre5", chars[0], "dash", "I push the door open.", "", 5) // a player's second turn: a new rebuilt round
	narrate("pre6", "It groans inward.", 6)
	// round 1: the GM opens it, then each player: intention (with its roll), the GM's resolution
	round(1, 10)
	narrate("r1open", "Goblins pour from the tower.", 11)
	act("r1a", chars[0], "attack", "I swing my blade at the nearest goblin.", "Attack with Longsword: d20s 17 and 4: 17 +5 = 22 vs AC 15 (Advantage) — hit, 9 slashing", 12)
	narrate("r1ga", "The blade bites deep; the goblin staggers.", 13)
	act("r1b", chars[1], "attack", "I loose an arrow at the archer on the wall.", "Attack with Shortbow: d20s 6 and 14 with Disadvantage (Prone): 6 +4 = 10 vs AC 13 — miss", 14)
	narrate("r1gb", "The arrow clatters off the stones.", 15)
	// round 2: no rolls; the GM answers both after the round closed (the next round open), one narration each
	round(2, 20)
	act("r2a", chars[0], "dash", "I hold the doorway and shout a challenge.", "", 21)
	act("r2b", chars[1], "dash", "I watch the stairs for more of them.", "", 22)
	round(3, 25)
	narrate("r2ga", "The goblins hesitate at the shout.", 26)
	narrate("r2gb", "Nothing stirs on the stairs.", 27)
	narrate("r3open", "The goblin boss bellows from above.", 28)

	path := fmt.Sprintf("/table/%d", camp)
	_, _, _, page := pgPage(t, path)
	data := appShellData(t, page)
	var total struct {
		Total int `json:"chronicleTotal"`
	}
	i := strings.Index(page, "const LIVE = ")
	json.NewDecoder(strings.NewReader(page[i+len("const LIVE = "):])).Decode(&total)
	order := func(p previewPage) []string {
		var out []string
		for _, e := range p.Entries {
			for k, id := range ids {
				if id == e.ID {
					out = append(out, k)
				}
			}
		}
		return out
	}
	var got []string
	for _, p := range data.Chronicle {
		got = append(got, strings.Join(order(p), ","))
	}
	want := []string{"pre0,pre1,pre2,pre3,pre4", "pre5,pre6", "r1open,r1a,r1ga,r1b,r1gb", "r2a,r2ga,r2b,r2gb", "r3open"}
	if strings.Join(got, " | ") != strings.Join(want, " | ") {
		t.Fatalf("the pages:\n got %v\nwant %v", got, want)
	}
	if total.Total != len(want) {
		t.Errorf("the story's length: %d, want %d pages (one a round, the rounds rebuilt before the record)", total.Total, len(want))
	}
	r1, r2 := data.Chronicle[2], data.Chronicle[3]
	if r1.Round != "Fight round 1" || r2.Round != "Fight round 2" || r1.Page != 3 || r1.ID != ids["r1open"] {
		t.Errorf("the round pages: %q page %d id %s, %q", r1.Round, r1.Page, r1.ID, r2.Round)
	}
	// round 1: each player's intention card carries its roll (the roll card after it), the GM's cards none
	for _, e := range r1.Entries {
		switch e.ID {
		case ids["r1a"], ids["r1b"]:
			if e.Kind != "pc" || e.Roll == "" || len(e.Rolls) != 1 || len(e.Rolls[0].Dice) != 2 || strings.Contains(e.Text, "d20") {
				t.Errorf("a player's intention and its roll (both d20s of Advantage or Disadvantage): %+v", e)
			}
			kept := 0
			for _, d := range e.Rolls[0].Dice {
				if d.Kept {
					kept++
				}
			}
			if kept != 1 {
				t.Errorf("one die counted: %+v", e.Rolls)
			}
		default:
			if e.Kind != "narration" || e.Roll != "" {
				t.Errorf("a GM card: %+v", e)
			}
		}
		if !strings.HasPrefix(e.RoundTag, "Fight round 1 · ") || e.Page != 3 {
			t.Errorf("a card of round 1: %q page %d", e.RoundTag, e.Page)
		}
	}
	if r1.Entries[1].SpeakerName != names[0] || r1.Entries[3].SpeakerName != names[1] {
		t.Errorf("the players' order: %s, %s", r1.Entries[1].SpeakerName, r1.Entries[3].SpeakerName)
	}
	// round 2: no rolls, so no roll card; the narrations moved back carry round 2's tag
	for _, e := range r2.Entries {
		if e.Roll != "" {
			t.Errorf("a round with no rolls has a roll: %+v", e)
		}
		if !strings.HasPrefix(e.RoundTag, "Fight round 2 · ") {
			t.Errorf("a card of round 2 is tagged %q", e.RoundTag)
		}
	}
	// any entry's id finds its page, with its neighbours
	fetch := func(q string) (pages []previewPage, total int) {
		c, j := pgCall(t, "GET", fmt.Sprintf("/campaign/%d/chronicle.json?", camp)+q, "", nil)
		if c != 200 {
			t.Fatalf("chronicle.json?%s: %d", q, c)
		}
		raw, _ := json.Marshal(j["pages"])
		json.Unmarshal(raw, &pages)
		return pages, asInt(j["total"])
	}
	for key, want := range map[string]int{"r1gb": 3, "r1b": 3, "r2gb": 4, "pre1": 1, "pre5": 2, "r3open": 5} {
		got, n := fetch("span=1&id=" + ids[key])
		found := false
		for _, p := range got {
			if p.Page == want {
				for _, e := range p.Entries {
					found = found || e.ID == ids[key]
				}
			}
		}
		if !found || n != 5 {
			t.Errorf("?id= of %s: pages %v (total %d), want it on page %d", key, pageNums(got), n, want)
		}
	}
	if got, n := fetch("page=3&span=0"); len(got) != 1 || got[0].Page != 3 || len(got[0].Entries) != 5 || n != 5 {
		t.Errorf("?page=3: %v, total %d", pageNums(got), n)
	}
	// the Contents' chapters cover the pages
	if len(data.Chapters) == 0 || data.Chapters[0].Page != 1 || data.Chapters[len(data.Chapters)-1].Last != 5 {
		t.Errorf("the contents: %+v", data.Chapters)
	}
}

func pageNums(pages []previewPage) []int {
	var out []int
	for _, p := range pages {
		out = append(out, p.Page)
	}
	return out
}

// TestChronicleRoundOrder: a run of players followed by as many GM narrations is put player, GM, player, GM; a single narration after
// several players stays after them all; a player's consecutive entries stay together.
func TestChronicleRoundOrder(t *testing.T) {
	en := func(id, kind, who string) previewEntry {
		return previewEntry{ID: id, Kind: kind, SpeakerID: who, SpeakerName: who}
	}
	ids := func(g []previewEntry) string {
		var out []string
		for _, e := range g {
			out = append(out, e.ID)
		}
		return strings.Join(out, ",")
	}
	for _, c := range []struct {
		in   []previewEntry
		want string
	}{
		{[]previewEntry{en("a", "pc", "A"), en("b", "pc", "B"), en("ga", "narration", "narrator"), en("gb", "narration", "narrator")}, "a,ga,b,gb"},
		{[]previewEntry{en("a", "pc", "A"), en("b", "pc", "B"), en("g", "narration", "narrator")}, "a,b,g"},
		{[]previewEntry{en("a1", "pc", "A"), en("a2", "pc", "A"), en("b", "pc", "B"), en("ga", "narration", "narrator"), en("gb", "narration", "narrator")}, "a1,a2,ga,b,gb"},
		{[]previewEntry{en("o", "narration", "narrator"), en("a", "pc", "A"), en("m", "monster", "Goblin"), en("ga", "narration", "narrator"), en("gm", "narration", "narrator")}, "o,a,ga,m,gm"},
	} {
		if got := ids(chronicleRoundOrder(c.in)); got != c.want {
			t.Errorf("%s: got %s, want %s", ids(c.in), got, c.want)
		}
	}
}
