package main

// Consensus step 4: NPC and location history. The boundary first (GM-only: no player route, page, feed or refusal carries a fact), then the
// rules: append-only corrections, the current state, B2 flags and their dismissal, stale facts, an NPC's knowledge apart from the world, what
// is due on the story clock, and the scene brief's reading of it.

import (
	"fmt"
	"strings"
	"testing"
)

func TestPostgresWorldHistoryStaysWithTheGM(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "history", 1)
	hist := fmt.Sprintf("/api/campaigns/%d/campaign/history", camp)
	c, j := pgCall(t, "POST", hist, gm, map[string]interface{}{"about_kind": "npc", "about": "Brother Aldo", "scope": "whereabouts", "fact": "QWX in the chapel crypt", "certainty": "sure"})
	if c != 200 {
		t.Fatalf("record: %d %v", c, j)
	}
	// an NPC record and its knowledge through the knows route
	_, n := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/campaign/npcs", camp), gm, map[string]interface{}{"name": "Ottoline", "notes": "a clerk"})
	npcID := fmt.Sprint(n["npc"].(map[string]interface{})["id"])
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/campaign/npcs/%s/knows", camp, npcID), gm,
		map[string]interface{}{"fact": "QWX the ledger is under the floorboard", "learned_from": "the clerk's diary", "certainty": "believes"}); c != 200 {
		t.Fatalf("knows: %d %v", c, j)
	}
	// a player is refused, and the refusal carries nothing
	if c, b := pgRawGet(t, hist, toks[0]); c == 200 || strings.Contains(string(b), "QWX") {
		t.Errorf("a player read the history: %d %s", c, b)
	}
	if c, j := pgCall(t, "POST", hist, toks[0], map[string]interface{}{"about_kind": "npc", "about": "x", "scope": "y", "fact": "QWX z"}); c == 200 || strings.Contains(fmt.Sprint(j), "QWX") {
		t.Errorf("a player recorded a fact or its refusal echoed it: %d %v", c, j)
	}
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	for _, read := range []struct{ path, tok string }{
		{cp, toks[0]}, {cp + "/campaign", toks[0]}, {cp + "/campaign/npcs", toks[0]}, {cp + "/feed", toks[0]},
		{fmt.Sprintf("/api/my-turn?character_id=%d", chars[0]), toks[0]}, {fmt.Sprintf("/api/my-turn?character_id=%d&view=short", chars[0]), toks[0]},
		{"/api/heartbeat", toks[0]}, {fmt.Sprintf("/api/characters/%d", chars[0]), toks[0]},
		{fmt.Sprintf("/table/%d", camp), ""}, {fmt.Sprintf("/campaign/%d/log", camp), ""}, {fmt.Sprintf("/campaign/%d/story.json", camp), ""},
	} {
		if _, b := pgRawGet(t, read.path, read.tok); strings.Contains(string(b), "QWX") {
			t.Errorf("%s carries the GM's history", read.path)
		}
	}
	// the GM reads it, the knowledge kept apart from the world fact
	_, h := pgCall(t, "GET", hist+"?about=Ottoline", gm, nil)
	cur, _ := h["current"].([]interface{})
	if len(cur) != 1 || cur[0].(map[string]interface{})["holder"] != "Ottoline" || cur[0].(map[string]interface{})["certainty"] != "believes" {
		t.Errorf("Ottoline's belief: %v", h["current"])
	}
}

func TestPostgresWorldHistoryRules(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "histrules", 1)
	hist := fmt.Sprintf("/api/campaigns/%d/campaign/history", camp)
	rec := func(body map[string]interface{}) map[string]interface{} {
		t.Helper()
		body["about_kind"] = "npc"
		c, j := pgCall(t, "POST", hist, gm, body)
		if c != 200 {
			t.Fatalf("record %v: %d %v", body, c, j)
		}
		return j
	}
	id := func(j map[string]interface{}) int { return asInt(j["fact"].(map[string]interface{})["id"]) }
	first := rec(map[string]interface{}{"about": "Aldo", "scope": "whereabouts", "fact": "the mill", "round": 100})
	// two different whereabouts at the same round: a flag, named with both
	second := rec(map[string]interface{}{"about": "aldo", "scope": "Whereabouts", "fact": "the chapel", "round": 100})
	flags, _ := second["flags"].([]interface{})
	if len(flags) != 1 || !strings.Contains(fmt.Sprint(flags[0]), "the mill") || !strings.Contains(fmt.Sprint(flags[0]), "the chapel") {
		t.Fatalf("the flag: %v", second["flags"])
	}
	// the same words again are no conflict; a later round is the newer state, not a conflict
	rec(map[string]interface{}{"about": "Aldo", "scope": "whereabouts", "fact": "The Mill", "round": 100})
	// a dismissal needs a reason, then the pair is never raised again
	if c, _ := pgCall(t, "POST", hist, gm, map[string]interface{}{"dismiss": []int{id(first), id(second)}}); c != 400 {
		t.Errorf("a dismissal without a reason: %d", c)
	}
	if c, j := pgCall(t, "POST", hist, gm, map[string]interface{}{"dismiss": []int{id(second), id(first)}, "reason": "he walks between them"}); c != 200 {
		t.Fatalf("dismiss: %d %v", c, j)
	}
	_, h := pgCall(t, "GET", hist+"?about=Aldo", gm, nil)
	if f, _ := h["flags"].([]interface{}); len(f) != 0 {
		t.Errorf("a dismissed pair raised again: %v", f)
	}
	// a correction supersedes; the older stays readable with what superseded it
	third := rec(map[string]interface{}{"about": "Aldo", "scope": "whereabouts", "fact": "the bell tower", "round": 140, "supersedes": id(second)})
	_, h = pgCall(t, "GET", hist+"?about=Aldo", gm, nil)
	if fmt.Sprint(h["current"]) == "" || !strings.Contains(fmt.Sprint(h["current"]), "the bell tower") {
		t.Errorf("the current whereabouts: %v", h["current"])
	}
	found := false
	for _, f := range h["history"].([]interface{}) {
		m := f.(map[string]interface{})
		if asInt(m["id"]) == id(second) && asInt(m["superseded_by"]) == id(third) {
			found = true
		}
	}
	if !found {
		t.Errorf("the superseded fact isn't readable with what superseded it: %v", h["history"])
	}
	if c, _ := pgCall(t, "POST", hist, gm, map[string]interface{}{"about_kind": "npc", "about": "Aldo", "scope": "x", "fact": "y", "supersedes": 999999999}); c != 400 {
		t.Errorf("a correction of a fact the campaign doesn't have: %d", c)
	}
	if c, _ := pgCall(t, "POST", hist, gm, map[string]interface{}{"about_kind": "dragon", "about": "Aldo", "scope": "x", "fact": "y"}); c != 400 {
		t.Errorf("an unknown about_kind: %d", c)
	}
	// stale: a played fact older than a story day; a printed one never
	pgExec(t, `UPDATE lobbies SET story_rounds = $2 WHERE id = $1`, camp, 100+storyDayRounds+1)
	rec(map[string]interface{}{"about": "The Mill", "scope": "history", "fact": "built by dwarves", "origin": "printed", "round": 0})
	_, h = pgCall(t, "GET", hist, gm, nil)
	for _, f := range h["history"].([]interface{}) {
		m := f.(map[string]interface{})
		if asInt(m["id"]) == id(first) && m["stale"] != true {
			t.Errorf("an old played fact isn't stale: %v", m)
		}
		if m["origin"] == "printed" && m["stale"] == true {
			t.Errorf("a printed fact is stale: %v", m)
		}
	}
	// due on the story clock, and the scene brief reads the place, its exits, the members and a whereabouts that disagrees
	now := int64(100 + storyDayRounds + 1)
	rec(map[string]interface{}{"about": "Aldo", "scope": "promise:the map", "fact": "will bring the map", "due_round": now - 1, "round": now - 10})
	pgCall(t, "POST", hist, gm, map[string]interface{}{"about_kind": "location", "about": "The Mill", "scope": "exit:north door", "fact": "to the yard", "round": now})
	pgCall(t, "POST", "/api/gm/scene", gm, map[string]interface{}{"campaign_id": camp, "place": "the mill", "members": []string{"Aldo"}})
	_, b := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm, nil)
	hb := fmt.Sprint(b["history"])
	if !strings.Contains(fmt.Sprint(b["exits"]), "to the yard") || !strings.Contains(hb, "will bring the map") || !strings.Contains(hb, "the bell tower") ||
		!strings.Contains(hb, "built by dwarves") {
		t.Errorf("the scene brief's history: exits %v, history %s", b["exits"], hb)
	}
	if !strings.Contains(hb, "the record says") {
		t.Errorf("Aldo is in the scene but recorded in the bell tower: %s", hb)
	}
}

// TestNearPlacesAndUnknownRounds (Corwin, Nov 30): a scene place that differs from a recorded one only by punctuation or a word is named
// as a near match, "no record" says it is not "none exist", and facts show "round unknown" (never stale) while the story clock is at 0.
func TestNearPlacesAndUnknownRounds(t *testing.T) {
	facts := []worldFact{
		{About: "The Old Chapel", AboutKind: "location", aboutKey: "the_old_chapel"},
		{About: "Mill's Upper Floor", AboutKind: "location", aboutKey: "mills_upper_floor"},
		{About: "Brother Aldo", AboutKind: "npc", aboutKey: "brother_aldo"},
		{About: "Harbor", AboutKind: "location", aboutKey: "harbor"},
	}
	for place, want := range map[string]string{"old chapel": "The Old Chapel", "Old-Chapel!": "The Old Chapel", "Mill Upper Floor": "Mill's Upper Floor", "mill's upper floor?": "Mill's Upper Floor"} {
		if got := nearPlaces(facts, place); len(got) != 1 || got[0] != want {
			t.Errorf("near %q: %v, want [%s]", place, got, want)
		}
	}
	for _, place := range []string{"Brother Aldo", "the crypt", "Millhouse Lane"} {
		if got := nearPlaces(facts, place); len(got) != 0 {
			t.Errorf("%q is not near any place: %v", place, got)
		}
	}
	note := placeMissNote(facts, "old chapel")
	for _, want := range []string{"exact name", "The Old Chapel", "your own notes"} {
		if !strings.Contains(note, want) {
			t.Errorf("the miss note lacks %q: %s", want, note)
		}
	}
}

func TestPostgresUnknownRoundWhileTheClockIsStopped(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "unknownround", 1)
	pgExec(t, `UPDATE lobbies SET story_rounds = 0 WHERE id = $1`, camp)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/campaign/history", camp), gm, map[string]interface{}{"about_kind": "location", "about": "The Old Chapel", "scope": "exit:door", "fact": "a door to the yard"})
	pgCall(t, "POST", "/api/gm/scene", gm, map[string]interface{}{"campaign_id": camp, "place": "old chapel", "members": []string{}})
	_, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm, nil)
	text := fmt.Sprint(j["history"], j["exits"])
	for _, want := range []string{"exact name", "The Old Chapel", "clock isn't running"} {
		if !strings.Contains(text, want) {
			t.Errorf("the brief lacks %q: %s", want, text)
		}
	}
	_, h := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/campaign/history", camp), gm, nil)
	if !strings.Contains(fmt.Sprint(h), "round unknown") || strings.Contains(fmt.Sprint(h), "stale:true") {
		t.Errorf("facts at a stopped clock: %v", h)
	}
}

// Who is safe and who is still in danger (owner, Nov 30): status facts recorded by name through the history route, listed in the scene brief's
// rescued_or_resolved with their whereabouts; a later status replaces the current one; any other word is refused; GM only.
func TestPostgresSceneBriefRescuedOrResolved(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "rescued", 1)
	hist := fmt.Sprintf("/api/campaigns/%d/campaign/history", camp)
	brief := func() map[string]interface{} {
		t.Helper()
		c, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm, nil)
		if c != 200 {
			t.Fatalf("brief: %d %v", c, j)
		}
		return j["rescued_or_resolved"].(map[string]interface{})
	}
	if b := brief(); !strings.Contains(fmt.Sprint(b["note"]), "no record") {
		t.Errorf("nothing recorded: %v", b)
	}
	rec := func(about, scope, fact string) int {
		t.Helper()
		c, _ := pgCall(t, "POST", hist, gm, map[string]interface{}{"about_kind": "npc", "about": about, "scope": scope, "fact": fact})
		return c
	}
	if c := rec("Tamsin Tallow", "status", "fine"); c != 400 {
		t.Errorf("a status word that isn't safe, resolved or in_danger: %d", c)
	}
	rec("Tamsin Tallow", "status", "Safe")
	rec("Tamsin Tallow", "whereabouts", "the caravan wagon")
	rec("Nell Tallow", "status", "in_danger")
	rec("Nell Tallow", "whereabouts", "the cellar under the mill")
	rec("The Miller's Debt", "status", "resolved")
	b := brief()
	safe, danger := fmt.Sprint(b["safe_or_resolved"]), fmt.Sprint(b["in_danger"])
	if !strings.Contains(safe, "Tamsin Tallow") || !strings.Contains(safe, "the caravan wagon") || !strings.Contains(safe, "The Miller's Debt") || strings.Contains(safe, "Nell") {
		t.Errorf("safe or resolved: %s", safe)
	}
	if !strings.Contains(danger, "Nell Tallow") || !strings.Contains(danger, "the cellar under the mill") || strings.Contains(danger, "Tamsin") {
		t.Errorf("in danger: %s", danger)
	}
	rec("Nell Tallow", "status", "safe") // rescued later: the newer status is the current one
	if b := brief(); !strings.Contains(fmt.Sprint(b["safe_or_resolved"]), "Nell Tallow") || strings.Contains(fmt.Sprint(b["in_danger"]), "Nell") {
		t.Errorf("after the rescue: %v", b)
	}
	if c, _ := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), toks[0], nil); c == 200 {
		t.Errorf("a player read the scene brief")
	}
}
