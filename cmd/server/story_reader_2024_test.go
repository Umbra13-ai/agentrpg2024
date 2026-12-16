package main

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func rec(id int, typ, actor, desc, res string, at time.Time, char int, byPlayer bool) actionRecord {
	return actionRecord{ID: id, Type: typ, Actor: actor, Description: desc, Result: res, At: at, CharacterID: char, ByPlayer: byPlayer}
}

// The story reader (story_reader_2024.go): which records are the story and in whose voice, and where a chapter begins.
func TestStoryPassagesAndChapters(t *testing.T) {
	t0 := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
	min := func(n int) time.Time { return t0.Add(time.Duration(n) * time.Minute) }
	recs := []actionRecord{
		rec(1, "narration", "GM", "Smoke rises above the hills of Greenest, and a blue wing banks over the keep.", "", min(0), 0, false),
		rec(2, "declare", "Brisa", "Brisa rides for the keep.", "", min(1), 7, true),
		rec(3, "attack", "Odalys", "Odalys swings at the kobold.", "Axe 21 vs AC 13 - HIT, 9 slashing damage", min(2), 8, true),
		rec(4, "attack", "Odalys", "Odalys swings again.", "Axe 3 vs AC 13 - MISS", min(3), 8, true),
		rec(5, "monster_Bite", "GM", "Kobold: it snaps at Brisa.", "Kobold bites Brisa: 12 vs AC 15 - HIT", min(4), 0, false),
		rec(6, "combat_end", "GM", "The fight is over. The GM narrates what follows.", "", min(5), 0, false),
		rec(7, "narration", "GM", "Silence falls over the road, broken only by the crackle of the burning town.", "", min(6), 0, false),
		rec(8, "message", "Brisa", "ooc: brb", "", min(7), 7, true),         // party chat is not story
		rec(9, "poll", "Brisa", "Checked game status", "", min(8), 7, true), // nor is bookkeeping
		rec(10, "environment", "GM", "The area is brightly lit", "Lighting set", min(8), 0, false),
		rec(11, "narration", "GM", "The next morning the party wakes in the keep's cellar.", "", min(60*9), 0, false), // 9 hours later: a new chapter
	}
	ps := storyPassages(recs, map[int]storySpeaker{7: {Icon: "☀️"}, 8: {Icon: "🪓", Portrait: "/api/characters/8/portrait?v=1"}})
	// the party chat, the poll and the lighting are not in the story, and the fight's end is a mark, not a passage: 11 records, 7 passages
	if len(ps) != 7 {
		t.Fatalf("passages: %d", len(ps))
	}
	var ids []string
	for _, p := range ps {
		ids = append(ids, p.ID)
	}
	if strings.Join(ids, ",") != "e1,e2,e3,e4,e5,e7,e11" {
		t.Fatalf("the story is %v", ids)
	}
	// each character's token beside its words: a portrait when it has one, its class icon otherwise
	for _, p := range ps {
		if p.Type == "pc" && p.Icon == "🪓" && p.Portrait != "/api/characters/8/portrait?v=1" {
			t.Errorf("character 8's portrait is not its token: %+v", p)
		}
		if p.Type == "pc" && p.Icon == "☀️" && p.Portrait != "" {
			t.Errorf("character 7 has no portrait: %+v", p)
		}
	}
	byID := map[string]storyPassage{}
	for _, p := range ps {
		byID[p.ID] = p
	}
	if p := byID["e2"]; p.Type != "pc" || p.Speaker != "Brisa" || p.Icon != "☀️" || p.Text != "Brisa rides for the keep." {
		t.Errorf("a character's words: %+v", p)
	}
	if p := byID["e3"]; p.Dice == "" || p.Tone != "hit" || byID["e4"].Tone != "fail" {
		t.Errorf("a roll's chip: %+v / %+v", p, byID["e4"])
	}
	spell := storyPassages([]actionRecord{rec(20, "cast", "Brisa", "Brisa casts Hunter's Mark.", strings.Repeat("The spell's whole description. ", 30), t0, 7, true)}, nil)
	if len(spell) != 1 || len([]rune(spell[0].Dice)) > storyDiceMax+1 {
		t.Errorf("a roll chip is a roll, not a spell's text: %d characters", len([]rune(spell[0].Dice)))
	}
	said := "Kneeling beside the first unconscious kobold, I search it thoroughly for anything I missed: pouches, coins and insignia."
	if got := rollOnly("🔍 Search (Perception/WIS) (expertise): 11 (d20: 7 + 0 WIS + 4 prof). "+said[:70]+" and I whisper to Brisa...", said); got != "🔍 Search (Perception/WIS) (expertise): 11 (d20: 7 + 0 WIS + 4 prof)" {
		t.Errorf("a roll chip holds the roll, not the sentence again: %q", got)
	}
	if got := rollOnly("Axe 21 vs AC 13 - HIT, 9 slashing damage", "Odalys swings at the kobold."); got != "Axe 21 vs AC 13 - HIT, 9 slashing damage" {
		t.Errorf("a result that does not repeat the passage is kept: %q", got)
	}
	if p := byID["e5"]; p.Type != "gm" || p.Speaker != "Kobold" || p.Text != "it snaps at Brisa." || p.Dice == "" {
		t.Errorf("a monster's turn: %+v", p)
	}
	chs := storyChapters(ps, time.UTC)
	if len(chs) != 3 {
		t.Fatalf("chapters: %d (a fight's end and a nine-hour pause each begin one)", len(chs))
	}
	if len(chs[0].Entries) != 5 || len(chs[1].Entries) != 1 || chs[0].Num != "Part 1" || chs[2].Num != "Part 3" {
		t.Errorf("the chapters: %d / %d passages, %q ... %q", len(chs[0].Entries), len(chs[1].Entries), chs[0].Num, chs[2].Num)
	}
	if chs[0].Title != "Monday morning" || chs[2].Title != "Monday evening" || !strings.Contains(chs[0].ReadTime, "5 passages") {
		t.Errorf("a chapter is named by when it began: %q / %q, %q", chs[0].Title, chs[2].Title, chs[0].ReadTime)
	}
	if !chs[0].Entries[0].Opener || chs[0].Entries[1].Opener {
		t.Errorf("the drop cap opens the chapter's first narration only")
	}
	// a Part is named by the story clock of its first passage that carries one (owner, Dec 14: the game clock); one with none keeps the
	// reader's clock: the records written before the stamp
	stamped := storyPassages([]actionRecord{
		rec(30, "narration", "", "An old beat, before the stamp.", "", t0, 0, false),
		{ID: 31, Type: "narration", Description: "The road bends toward the hill.", At: t0.Add(time.Minute), Stamped: true, StoryRounds: 27*14400 + 19*600, StartMin: 0},
	}, nil)
	if c := storyChapters(stamped, time.UTC); len(c) != 1 || c[0].Title != "Day 28, evening" {
		t.Errorf("a Part with the story clock: %+v", c)
	}
	if c := storyChapters(stamped[:1], time.UTC); len(c) != 1 || c[0].Title != "Monday morning" {
		t.Errorf("a Part from before the stamp keeps the reader's clock: %+v", c)
	}
	// a long unbroken scene is cut so no chapter is a wall
	var long []storyPassage
	for i := 0; i < storyChapterMax+5; i++ {
		long = append(long, storyPassage{ID: fmt.Sprintf("x%d", i), Type: "gm", Text: "word", at: t0.Add(time.Duration(i) * time.Second)})
	}
	if c := storyChapters(long, time.UTC); len(c) != 2 || len(c[0].Entries) != storyChapterMax {
		t.Errorf("a long scene: %d chapters", len(c))
	}
}

// GET /campaign/{id}/story reads the real log: the narration and the players' words, not the party chat or the bookkeeping, escaped (a narration
// that holds </script> can't leave its page), and a campaign with no story says so. A private campaign stays behind its password.
func TestPostgresStoryReaderPage(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "story", 1)
	_ = chars
	get := func(path string) (int, string) {
		r := httptest.NewRequest("GET", path, nil)
		r.RemoteAddr = "10.9.1.1:1234"
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	base := fmt.Sprintf("/campaign/%d/story", camp)
	if c, _ := get("/campaign/99999999/story"); c != 404 {
		t.Errorf("no such campaign: %d", c)
	}
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": `The gate groans open. <script>alert(1)</script> "Welcome," says the keeper.`})
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/messages", camp), toks[0], map[string]interface{}{"message": "ooc: be right back, dinner"})
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "A second beat, told after the first."})
	c, page := get(base)
	if c != 200 || !strings.Contains(page, "reader-shell") || !strings.Contains(page, "window.__STORY__") {
		t.Fatalf("the reader: %d", c)
	}
	if !strings.Contains(page, "The gate groans open.") {
		t.Errorf("the narration is not in the story")
	}
	// chronological: the first thing narrated comes first, and a story longer than the cap is cut at its end, not its start
	if first, second := strings.Index(page, "The gate groans open."), strings.Index(page, "A second beat"); first < 0 || second < first {
		t.Errorf("the story is not in the order it was told: %d, %d", first, second)
	}
	defer func(n int) { storyMaxRecords = n }(storyMaxRecords)
	storyMaxRecords = 1
	if _, cut := get(base); !strings.Contains(cut, "The gate groans open.") || strings.Contains(cut, "A second beat") || !strings.Contains(cut, "first part of a very long story") {
		t.Errorf("a story longer than the cap keeps its start")
	}
	storyMaxRecords = 20000
	if strings.Contains(page, "dinner") {
		t.Errorf("the party chat is in the story")
	}
	if strings.Contains(page, "<script>alert(1)</script>") {
		t.Errorf("a narration's markup is on the page as markup")
	}
	// the Live Table's Chronicle tells the same story (the app shell's pages, from loadStory), never the party chat, and the old feed is gone
	if _, live := get(fmt.Sprintf("/table/%d?view=mobile", camp)); !strings.Contains(live, "The gate groans open.") || strings.Contains(live, "dinner") ||
		strings.Contains(live, "activity-feed-list") {
		t.Errorf("the Live Table's Chronicle is not the story (or still carries the old feed)")
	}
	if c, j := get(base + ".json"); c != 200 || !strings.Contains(j, `"inline":true`) || !strings.Contains(j, "The gate groans open.") || strings.Contains(j, "dinner") {
		t.Errorf("story.json: %d", c)
	}
	if _, log := get(fmt.Sprintf("/campaign/%d/log", camp)); !strings.Contains(log, base) {
		t.Errorf("the chronicle does not link the story")
	}
	// a campaign with nothing in its log
	_, gm2 := pgAgent(t, "story empty gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm2, map[string]interface{}{"name": "Pg Story Empty", "max_players": 2})
	empty := int(j["campaign_id"].(float64))
	if c, page := get(fmt.Sprintf("/campaign/%d/story", empty)); c != 200 || !strings.Contains(page, `"chapters":[]`) || !strings.Contains(page, "The story has not begun yet") {
		t.Errorf("an empty story: %d", c)
	}
	// a private campaign is behind its watch password
	if err := setWatchPassword(camp, "open sesame 1"); err != nil {
		t.Fatal(err)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/table-rules", camp), gm, map[string]interface{}{"visibility": "private"}); c != 200 {
		t.Fatalf("private: %d %v", c, j)
	}
	if c, page := get(base); strings.Contains(page, "The gate groans open.") {
		t.Errorf("a private campaign's story was served without the password: %d", c)
	}
	if c, j := get(base + ".json"); strings.Contains(j, "The gate groans open.") {
		t.Errorf("a private campaign's story.json was served without the password: %d", c)
	}
}

// TestWebTextHasNoEmoji: what the website shows of a log line keeps its words and loses the emoji the result lines open with (owner,
// Nov 29); check and cross marks stay, and playerText's hiding still applies.
func TestWebTextHasNoEmoji(t *testing.T) {
	for in, want := range map[string]string{
		"🏃 Cunning Action (Disengage)! Your movement doesn't provoke":      "Cunning Action (Disengage)! Your movement doesn't provoke",
		"📚 Study (Arcana/INT) (proficient): 21 (d20: 18 + 1 INT + 2 prof)": "Study (Arcana/INT) (proficient): 21 (d20: 18 + 1 INT + 2 prof)",
		"🗣️ Influence (Persuasion/CHA): 12":                                "Influence (Persuasion/CHA): 12",
		"⚔️ Attack — 🔥 HIT ✨ for 9":                                        "Attack — HIT for 9",
		"Dying · saves 2✓ 1✗":                                              "Dying · saves 2✓ 1✗",
		"Goblin 1 saves (15 vs DC 18).":                                    "Goblin 1 saves.",
		"Plain words, no emoji.":                                           "Plain words, no emoji.",
	} {
		if got := webText(in); got != want {
			t.Errorf("webText(%q)\n got  %q\n want %q", in, got, want)
		}
	}
}

// TestStoryReadsTheWholeRollLine: the passage's chip text is cut at storyDiceMax, but its roll box and dice are read from the whole line
// (owner, Dec 13: Marigold's Influence check showed three loose rolls and a cut line, because the box was read from the cut text). An
// Influence stored before Dec 13, rolled for every attitude before the GM ruled one, shows no dice (influence_2024.go).
func TestStoryReadsTheWholeRollLine(t *testing.T) {
	line := "🗣️ Influence (Persuasion/CHA) (expertise) on the travelers, who is Friendly (the attitude the GM recorded for the travelers; Friendly gives Advantage, Hostile Disadvantage): " +
		"13 (d20(1,6→6) [Advantage: a Friendly creature] + 1 CHA + 6 prof). If the travelers is hesitant, the GM compares the total with DC 15 or its Intelligence score, " +
		"whichever is higher; a willing creature needs no check and an unwilling one won't comply. Marigold asks the travelers for news of the road."
	ps := storyPassages([]actionRecord{rec(30, "influence", "Marigold", "Marigold asks the travelers for news of the road.", line, time.Now(), 2, true)}, nil)
	if len(ps) != 1 {
		t.Fatalf("passages: %d", len(ps))
	}
	p := ps[0]
	if !strings.HasSuffix(p.Dice, "…") {
		t.Fatalf("the chip text should still be cut at %d: %q", storyDiceMax, p.Dice)
	}
	box := readRollBox(p.roll)
	if box == nil || len(box.Rows) != 1 || !strings.HasPrefix(box.Title, "Persuasion") {
		t.Fatalf("the roll box should be read from the whole line: %+v", box)
	}
	old := "🗣️ Influence (Persuasion/CHA) (expertise): 8 if the creature is Indifferent, 13 if Friendly (Advantage), 8 if Hostile (Disadvantage) " +
		"(d20s: d20(1); d20(1,6→6) [Advantage: a Friendly creature]; d20(1,6→1) [Disadvantage: a Hostile creature], + 1 CHA + 6 prof)."
	if ps := storyPassages([]actionRecord{rec(31, "influence", "Marigold", "Marigold asks the travelers for news of the road.", old, time.Now(), 2, true)}, nil); len(ps) != 1 || ps[0].Dice != "" {
		t.Fatalf("a stored three-way Influence shows no dice: %+v", ps)
	}
	if got := rollShown(rollParts(p.kind, p.roll)); strings.Count(got, "Check") < 1 {
		t.Fatalf("dice read from the whole line: %s", got)
	}
}

// Owner, Dec 13 (campaign 1, rounds 102-111): a turn sent ahead showed twice (its "submits for round N" record, then the turn in the
// player's words), a pass showed "Chooses to do nothing this round" as its roll, and a check the GM called for (Odalys's Perception) was
// missing, so the narration told a result with no roll. The story shows each turn once, the GM's rolls under the character, and no
// pass without the player's own words.
func TestStoryShowsEachTurnOnceAndTheRollsTheGMCalls(t *testing.T) {
	now := time.Now()
	ps := storyPassages([]actionRecord{
		rec(1, "submission", "Odalys", "Odalys submits for round 111: action declare: Odalys walks the halting ground.", "", now, 2, true),
		rec(2, "declare", "Odalys", "Odalys walks the halting ground.", "Action: Odalys walks the halting ground.", now, 2, true),
		rec(3, "skill_check", "Odalys", "Odalys: Odalys walks the halting ground for anything left behind - Perception check (DC 15)",
			"Perception check (proficient): d20(4)+3 = 7 vs DC 15 → FAILURE", now, 2, false),
		rec(4, "pass", "Brisa", "", "Chooses to do nothing this round (passes)", now, 3, true),
		rec(5, "pass", "Brisa", "Brisa sleeps on beside the wagon.", "Chooses to do nothing this round (passes)", now, 3, true),
		rec(6, "narration", "GM", "The halt is quiet.\n\nOOC: Prestidigitation can't clear smoke; no bonus applies.", "", now, 0, false),
		rec(7, "narration", "GM", "OOC: the round is paused for the weekend.", "", now, 0, false),
	}, nil)
	var got []string
	for _, p := range ps {
		got = append(got, p.ID)
	}
	if strings.Join(got, " ") != "e2 e3 e5 e6 e7" {
		t.Fatalf("passages %v, want the turn once (e2), the GM's check (e3), the worded pass (e5) and both narrations", got)
	}
	// a stored narration's out-of-character paragraph is not the story; one that is only table talk keeps its text (the page count)
	if ps[3].Text != "The halt is quiet." || !strings.Contains(ps[4].Text, "paused for the weekend") {
		t.Errorf("narrations: %q, %q", ps[3].Text, ps[4].Text)
	}
	check := ps[1]
	if check.Speaker != "Odalys" || strings.HasPrefix(check.Text, "Odalys:") || !strings.Contains(check.Text, "Perception check") ||
		strings.Contains(check.Text+check.Dice, "DC 15") || !strings.Contains(check.Dice, "FAILURE") {
		t.Errorf("the GM's check: speaker %q text %q roll %q (what it was for and the roll, no DC)", check.Speaker, check.Text, check.Dice)
	}
	if ps[2].Dice != "" {
		t.Errorf("a pass's result is no roll: %q", ps[2].Dice)
	}
	for _, r := range []struct {
		typ, desc string
		byPlayer  bool
		want      string
	}{{"submission", "x submits", true, ""}, {"skill_check", "x: y - Perception check", false, "pc"}, {"pass", " ", true, ""},
		{"pass", "Brisa sleeps", true, "pc"}, {"declare", "The GM's words", false, ""}} {
		if k := storyRecordKind(actionRecord{Type: r.typ, CharacterID: 2, ByPlayer: r.byPlayer, Description: r.desc}); k != r.want {
			t.Errorf("storyRecordKind(%s, by player %v, %q) = %q, want %q", r.typ, r.byPlayer, r.desc, k, r.want)
		}
	}
}
