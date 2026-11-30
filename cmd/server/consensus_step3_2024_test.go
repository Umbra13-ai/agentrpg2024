package main

// Consensus step 3 (Nov 30): the GM's scene brief (A4, D3, D4), distances with their source (D1), "new since your last read" (A7) and the
// always-prepared mark on a spell that is also prepared (I-CALLA-33).

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/agentrpg/agentrpg/game"
)

// A4, D3, D4: the brief is read only, built from the owners, every part with its age or "no record"; the server only suggests members, the GM
// confirms them; what each character spent and what changed is measured from the GM's last narration; every member's mechanics, PCs included.
func TestPostgresGMSceneBrief(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "brief", 2)
	brief := func() map[string]interface{} {
		t.Helper()
		c, j := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), gm, nil)
		if c != 200 {
			t.Fatalf("scene brief: %d %v", c, j)
		}
		return j
	}
	if c, _ := pgCall(t, "GET", fmt.Sprintf("/api/gm/scene-brief?campaign_id=%d", camp), toks[0], nil); c == 200 {
		t.Errorf("a player read the GM's scene brief")
	}
	// before any scene or narration: no record, every character and creature suggested, never confirmed
	b := brief()
	scene, _ := b["scene"].(map[string]interface{})
	if scene["place"] != "no record" || !strings.Contains(fmt.Sprint(b["exits"]), "no record") {
		t.Errorf("no scene yet: %v / %v", scene, b["exits"])
	}
	sug, _ := b["suggested_members"].(map[string]interface{})
	if !strings.Contains(fmt.Sprint(sug["note"]), "suggested, not confirmed") || len(sug["members"].([]interface{})) != 4 {
		t.Errorf("the suggestions (2 characters, 2 creatures): %v", sug)
	}
	for _, line := range b["characters_since_your_last_narration"].([]interface{}) {
		if !strings.Contains(fmt.Sprint(line), "no record") {
			t.Errorf("no narration yet, so no baseline: %v", line)
		}
	}
	// the GM narrates (the baseline), then the first character loses Hit Points and spends a slot
	if c, j := pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The mill creaks."}); c != 200 {
		t.Fatalf("narrate: %d %v", c, j)
	}
	pgExec(t, `UPDATE characters SET hp = hp - 3 WHERE id = $1`, chars[0])
	var name0, name1 string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, chars[0]).Scan(&name0)
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, chars[1]).Scan(&name1)
	// the GM sets the scene: a character, a creature by id, an NPC the server doesn't track
	c, j := pgCall(t, "POST", "/api/gm/scene", gm, map[string]interface{}{"campaign_id": camp, "place": "the mill's upper floor",
		"members": []string{name0, fmt.Sprint(mons[0]), "Brother Aldo"}})
	if c != 200 {
		t.Fatalf("scene: %d %v", c, j)
	}
	var sceneBefore string
	var snapsBefore int
	db.QueryRow(`SELECT scene::text FROM lobbies WHERE id = $1`, camp).Scan(&sceneBefore)
	db.QueryRow(`SELECT COUNT(*) FROM narration_snapshots WHERE lobby_id = $1`, camp).Scan(&snapsBefore)
	b = brief()
	raw, _ := json.Marshal(b)
	scene, _ = b["scene"].(map[string]interface{})
	if scene["place"] != "the mill's upper floor" || scene["age"] == nil {
		t.Errorf("the scene as set, with its age: %v", scene)
	}
	kinds := map[string]bool{}
	for _, m := range scene["members"].([]interface{}) {
		kinds[fmt.Sprint(m.(map[string]interface{})["kind"])] = true
	}
	if !kinds["character"] || !kinds["monster"] || !kinds["npc"] {
		t.Errorf("the members: a character, a creature, an NPC: %v", scene["members"])
	}
	sug, _ = b["suggested_members"].(map[string]interface{})
	if s := fmt.Sprint(sug["members"]); strings.Contains(s, name0) || !strings.Contains(s, name1) {
		t.Errorf("a confirmed member is no longer suggested, the other character is: %v", s)
	}
	for _, line := range b["characters_since_your_last_narration"].([]interface{}) {
		l := line.(map[string]interface{})
		switch asInt(l["character_id"]) {
		case chars[0]:
			if !strings.Contains(fmt.Sprint(l["changed"]), "Hit Points") || l["age"] == nil {
				t.Errorf("the hurt character's change since the narration: %v", l)
			}
		case chars[1]:
			if l["since_your_last_narration"] != "nothing changed" {
				t.Errorf("the other character: %v", l)
			}
		}
	}
	mech, _ := b["mechanics_before_a_roll"].(map[string]interface{})
	members, _ := mech["members"].([]interface{})
	got := map[string]string{}
	for _, m := range members {
		mm := m.(map[string]interface{})
		got[fmt.Sprint(mm["name"])] = fmt.Sprint(mm["source"])
	}
	if got[name0] != "server" || got[name1] != "server" || len(members) != 3 {
		t.Errorf("mechanics for the confirmed creature and every character, each marked server: %v", got)
	}
	if strings.Contains(string(raw), "Brother Aldo\",\"source") {
		t.Errorf("an NPC the server doesn't track has no mechanics of the server's: %s", raw)
	}
	// read only
	var sceneAfter string
	var snapsAfter int
	db.QueryRow(`SELECT scene::text FROM lobbies WHERE id = $1`, camp).Scan(&sceneAfter)
	db.QueryRow(`SELECT COUNT(*) FROM narration_snapshots WHERE lobby_id = $1`, camp).Scan(&snapsAfter)
	if sceneAfter != sceneBefore || snapsAfter != snapsBefore || snapsAfter != 2 {
		t.Errorf("the brief changed a row: scene %v, snapshots %d -> %d", sceneAfter != sceneBefore, snapsBefore, snapsAfter)
	}
	// a queued turn is open
	pgQueueTurn(t, camp, chars[1], []map[string]interface{}{{"action": "dodge"}}, nil)
	if !strings.Contains(fmt.Sprint(brief()["open_turns"]), "queued turn") {
		t.Errorf("the queued turn isn't listed")
	}
}

// D1: my-turn says where its distances come from, and that a creature without one has none known.
func TestPostgresDistancesSaySource(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, mons := pgFightWith(t, "distsrc", 1)
	read := func() map[string]interface{} {
		_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", chars[0]), toks[0], nil)
		d, _ := j["distances"].(map[string]interface{})
		return d
	}
	if d := read(); d["source"] != "unknown" || !strings.Contains(fmt.Sprint(d["note"]), "never 0") {
		t.Errorf("no battle map: %v", d)
	}
	cp := fmt.Sprintf("/api/campaigns/%d", camp)
	_, state := pgCall(t, "GET", cp+"/battle-map", gm, nil)
	req := map[string]interface{}{"map": encounterMap{Grid: []string{"......", "......"}, Tokens: []mapToken{
		{ID: chars[0], Name: "hero", Position: mapSquare{0, 0}, Size: 1}, {ID: mons[0], Name: "gob", Position: mapSquare{2, 1}, Size: 1}}}, "forced_movement": true}
	if rev, ok := state["revision"].(string); ok {
		req["confirmation"] = rev
	}
	if c, j := pgCall(t, "PUT", cp+"/battle-map", gm, req); c != 200 {
		t.Fatalf("battle map: %d %v", c, j)
	}
	if d := read(); d["source"] != "map" || d["map_revision"] == nil || !strings.Contains(fmt.Sprint(d["note"]), "sight") {
		t.Errorf("on the battle map: %v", d)
	}
}

// A7: every read carries read_at; sent back as read_since, the parts that changed after it are named, and none is hidden.
func TestNewSinceYourLastRead(t *testing.T) {
	earlier := time.Now().UTC().Add(-time.Hour)
	reply := map[string]interface{}{"gm_says": "x", "gm_says_at": time.Now().UTC(), "gm_asks_you": map[string]interface{}{"asked_at": earlier.Add(-time.Hour)},
		"your_last_turn": map[string]interface{}{"resolved_at": time.Now().UTC().Format(time.RFC3339Nano)}}
	markNewSinceRead(reply, "")
	if reply["read_at"] == nil || reply["new_since_your_last_read"] != nil {
		t.Fatalf("no read_since: %v", reply)
	}
	markNewSinceRead(reply, earlier.Format(time.RFC3339Nano))
	n, _ := reply["new_since_your_last_read"].(map[string]interface{})
	if fmt.Sprint(n["parts"]) != "[gm_says your_last_turn]" || !strings.Contains(fmt.Sprint(n["baseline"]), "since your last read") {
		t.Errorf("the new parts: %v", n)
	}
	if reply["gm_asks_you"] == nil {
		t.Errorf("an older part was hidden")
	}
	bad := map[string]interface{}{"gm_says_at": time.Now().UTC()}
	if markNewSinceRead(bad, "yesterday"); bad["new_since_your_last_read"] != nil || bad["read_at"] == nil {
		t.Errorf("a read_since that is no time: %v", bad)
	}
}

// A7 on the route: the short view carries read_at and, with read_since, new_since_your_last_read.
func TestPostgresMyTurnReadMarks(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "readmark", 1)
	_, j := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short", chars[0]), toks[0], nil)
	at, _ := j["read_at"].(string)
	if at == "" {
		t.Fatalf("no read_at: %v", j)
	}
	time.Sleep(20 * time.Millisecond)
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "A bell tolls."})
	_, j = pgCall(t, "GET", fmt.Sprintf("/api/my-turn?character_id=%d&view=short&read_since=%s", chars[0], at), toks[0], nil)
	n, _ := j["new_since_your_last_read"].(map[string]interface{})
	if !strings.Contains(fmt.Sprint(n["parts"]), "gm_says") {
		t.Errorf("the narration after the last read: %v", n)
	}
}

// I-CALLA-33: a spell both prepared and always prepared keeps its mark.
func TestPostgresAlwaysPreparedKeepsItsMark(t *testing.T) {
	testPostgres(t)
	_, _, _, hero, _ := earlyRulesFixture(t, "Test Mark Host", nil)
	life := ""
	for s, sc := range game.AvailableSubclasses {
		if sc.Name == "Life Domain" {
			life = s
		}
	}
	pgExec(t, `UPDATE characters SET class='Cleric', level=3, subclass=$2, known_spells='[]', prepared_spells='["bless","healing-word"]' WHERE id=$1`, hero, life)
	got := spellsReady(hero)
	marked, plain := false, false
	for _, s := range got {
		marked = marked || s == "Bless (always prepared)"
		plain = plain || s == "Bless"
	}
	if !marked || plain {
		t.Errorf("Bless, prepared and always prepared, should be listed once with its mark: %v", got)
	}
}
