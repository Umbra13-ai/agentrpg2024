package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresNPCStatesAndPlayerReads (story-flow plan stage 4 part 2): a prepared NPC (state prepared, or the older gm_only true) is
// the GM's alone: no player read shows it (the campaign, its document, the NPC list, my-turn) and a notice naming it is refused. Once
// the GM marks it met, players read it, never with its gm_notes. A refused write changes nothing, and the campaign document keeps no
// copy of the list (Release B).
func TestPostgresNPCStatesAndPlayerReads(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "npc states", 1)
	tok := toks[0]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	add := func(body map[string]interface{}) map[string]interface{} {
		t.Helper()
		c, j := pgCall(t, "POST", base+"/campaign/npcs", gm, body)
		if c != 200 {
			t.Fatalf("add %v: %d %v", body, c, j)
		}
		return j["npc"].(map[string]interface{})
	}
	vessa := add(map[string]interface{}{"name": "Vessa Quillmark", "state": "prepared", "gm_notes": "QZV the cult's paymaster"})
	odo := add(map[string]interface{}{"name": "Odo Fernwhistle", "gm_only": true})
	bren := add(map[string]interface{}{"name": "Bren Tallowby", "notes": "the ferryman", "gm_notes": "QZV owes the cult"})
	if vessa["state"] != npcPrepared || odo["state"] != npcPrepared || bren["state"] != npcMet || odo["gm_only"] != true || bren["gm_only"] != false {
		t.Errorf("the states as added: %v / %v / %v", vessa, odo, bren)
	}
	if c, j := pgCall(t, "POST", base+"/campaign/npcs", gm, map[string]interface{}{"name": "Wen", "state": "hidden"}); c != 400 || j["error"] != "invalid_state" {
		t.Errorf("an unknown state: %d %v", c, j)
	}

	playerReads := func() string {
		t.Helper()
		var all []string
		for _, path := range []string{base, base + "/campaign", base + "/campaign/npcs", fmt.Sprintf("/api/my-turn?campaign_id=%d", camp)} {
			c, j := pgCall(t, "GET", path, tok, nil)
			if c != 200 {
				t.Fatalf("player GET %s: %d %v", path, c, j)
			}
			b, _ := json.Marshal(j)
			all = append(all, path+": "+string(b))
		}
		return strings.Join(all, "\n")
	}
	seen := playerReads()
	for _, hidden := range []string{"Vessa Quillmark", "Odo Fernwhistle", "QZV"} {
		if strings.Contains(seen, hidden) {
			t.Errorf("a player read shows %q (a prepared NPC or the GM's notes)", hidden)
		}
	}
	if !strings.Contains(seen, "Bren Tallowby") || !strings.Contains(seen, "the ferryman") {
		t.Errorf("the players don't read the met NPC")
	}
	_, gmList := pgCall(t, "GET", base+"/campaign/npcs", gm, nil)
	if gmList["count"] != float64(3) || !strings.Contains(fmt.Sprint(gmList["npcs"]), "QZV the cult's paymaster") {
		t.Errorf("the GM's list: %v", gmList)
	}
	notice := func(text string) (int, map[string]interface{}) {
		return pgCall(t, "POST", base+"/gm/player-notices", gm, map[string]interface{}{"character_id": chars[0], "kind": "other", "text": text})
	}
	if c, j := notice("Vessa Quillmark wants a word."); c != 400 || j["error"] != "notice_names_gm_only" {
		t.Errorf("a notice naming a prepared NPC: %d %v", c, j)
	}

	// a refused edit changes nothing
	if c, j := pgCall(t, "PUT", base+"/campaign/npcs/"+vessa["id"].(string), gm, map[string]interface{}{"name": "  ", "state": "met"}); c != 400 || j["error"] != "name_required" {
		t.Errorf("an edit to an empty name: %d %v", c, j)
	}
	if strings.Contains(playerReads(), "Vessa Quillmark") {
		t.Errorf("a refused edit still marked the NPC met")
	}
	if c, j := pgCall(t, "PUT", base+"/campaign/npcs/"+vessa["id"].(string), gm, map[string]interface{}{"state": "met"}); c != 200 || j["npc"].(map[string]interface{})["state"] != npcMet {
		t.Fatalf("mark met: %d %v", c, j)
	}
	seen = playerReads()
	if !strings.Contains(seen, "Vessa Quillmark") || strings.Contains(seen, "QZV") || strings.Contains(seen, "Odo Fernwhistle") {
		t.Errorf("after Vessa is met: the players read her, never the GM's notes, and Odo stays prepared")
	}
	if c, j := pgCall(t, "PUT", base+"/campaign/npcs/"+odo["id"].(string), gm, map[string]interface{}{"gm_only": false}); c != 200 || j["npc"].(map[string]interface{})["state"] != npcMet {
		t.Errorf("gm_only false marks met: %d %v", c, j)
	}

	// the table is the only copy: the stored document has no list, and the GM's read of the document shows the table's
	if _, had := pgCampaignDocument(t, camp)["npcs"]; had {
		t.Errorf("the stored document still holds an NPC list after the writes")
	}
	gmEntries, err := npcEntries(db, camp, false)
	if err != nil {
		t.Fatal(err)
	}
	_, read := pgCall(t, "GET", base+"/campaign", gm, nil)
	a, _ := json.Marshal(gmEntries)
	if !strings.Contains(fmt.Sprint(read), "Odo Fernwhistle") || len(gmEntries) != 3 {
		t.Errorf("the GM's read of the document: %v (table %s)", read, a)
	}
}

// TestPostgresNPCDocumentRetired: NPCs in a campaign document (a campaign from before the table, or one an older build wrote while
// deployed again) are retired at start (retireDocumentNPCs): copied into the table with ids kept (an entry with none, or a repeated
// one, gets its own), gm_only true is prepared, anything else met, other fields kept in extra and shown to the GM; the list is saved
// whole in campaign_npcs_doc_backup and the key removed. A second retirement copies nothing twice and leaves an edited row as it is;
// a campaign made from a template has its NPCs in the table at once and none in its document.
func TestPostgresNPCDocumentRetired(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, _, _ := pgFightWith(t, "npc sync", 1)
	doc := `{"story_so_far": "x", "npcs": [
		{"id": "npc-1", "name": "Ama Reedwick", "gm_only": true, "gm_notes": "QZV a spy", "created_at": "2026-12-01T10:00:00Z", "voice": "low"},
		{"id": "npc-2", "name": "Tam Dunmore", "gm_only": false, "disposition": "friendly"},
		{"name": "Ilse Varrow"},
		{"id": "npc-2", "name": "Tam's twin"},
		"not an npc"]}`
	pgExec(t, `UPDATE lobbies SET campaign_document = $2 WHERE id = $1`, camp, doc)
	if err := retireDocumentNPCs(); err != nil {
		t.Fatal(err)
	}
	if left := pgCampaignDocument(t, camp); left["npcs"] != nil || left["story_so_far"] != "x" {
		t.Errorf("the document after retirement: %v", left)
	}
	var saved string
	if err := db.QueryRow(`SELECT npcs::text FROM campaign_npcs_doc_backup WHERE lobby_id = $1 ORDER BY id DESC LIMIT 1`, camp).Scan(&saved); err != nil ||
		!strings.Contains(saved, "QZV a spy") || !strings.Contains(saved, "not an npc") {
		t.Errorf("the saved list: %q %v", saved, err)
	}
	npcs, err := campaignNPCs(db, camp, false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]campaignNPC{}
	for _, n := range npcs {
		got[n.ID] = n
	}
	if len(npcs) != 4 || got["npc-1"].State != npcPrepared || got["npc-2"].State != npcMet || got["npc-doc-3"].Name != "Ilse Varrow" || got["npc-2-4"].Name != "Tam's twin" {
		t.Fatalf("the copied NPCs: %+v", npcs)
	}
	if got["npc-1"].Extra["voice"] != "low" || got["npc-1"].GMNotes != "QZV a spy" || !got["npc-1"].CreatedAt.Equal(docTime("2026-12-01T10:00:00Z")) || got["npc-2"].Disposition != "friendly" {
		t.Errorf("the fields of the copied NPCs: %+v", got["npc-1"])
	}
	if npcs[0].ID != "npc-1" || npcs[3].ID != "npc-2-4" {
		t.Errorf("the order of the document is not kept: %v %v", npcs[0].ID, npcs[3].ID)
	}
	if _, j := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/campaign/npcs", camp), toks[0], nil); strings.Contains(fmt.Sprint(j), "Ama Reedwick") || !strings.Contains(fmt.Sprint(j), "Tam Dunmore") {
		t.Errorf("a player's list after the sync: %v", j)
	}
	// an edit, then the document is still the old one (a build before this one): the next sync keeps the edit and copies only what's new
	if c, j := pgCall(t, "PUT", fmt.Sprintf("/api/campaigns/%d/campaign/npcs/npc-2", camp), gm, map[string]interface{}{"disposition": "hostile"}); c != 200 {
		t.Fatalf("edit: %d %v", c, j)
	}
	pgExec(t, `UPDATE lobbies SET campaign_document = $2 WHERE id = $1`, camp, strings.Replace(doc, `"not an npc"`, `{"id": "npc-9", "name": "Pell Ashdown"}`, 1))
	if err := retireDocumentNPCs(); err != nil {
		t.Fatal(err)
	}
	npcs, _ = campaignNPCs(db, camp, false)
	got = map[string]campaignNPC{}
	for _, n := range npcs {
		got[n.ID] = n
	}
	if len(npcs) != 5 || got["npc-2"].Disposition != "hostile" || got["npc-9"].Name != "Pell Ashdown" {
		t.Errorf("after a second sync: %+v", npcs)
	}

	// a template's NPCs are in the table from the start
	slug := fmt.Sprintf("pg-npc-template-%d", testStamp())
	pgExec(t, `INSERT INTO campaign_templates (slug, name, description, setting, themes, recommended_levels, session_count_estimate, starting_scene, initial_quests, initial_npcs)
		VALUES ($1, 'Pg NPC Template', 'd', 's', 't', '1-3', 1, 'a quiet road', '[]', $2)`, slug, `[{"name": "Corin Haleby", "title": "the warden"}, {"name": "Mirth Okonedo", "gm_only": true}]`)
	_, gm2 := pgAgent(t, "npc template gm")
	c, j := pgCall(t, "POST", "/api/campaigns", gm2, map[string]interface{}{"template_slug": slug, "max_players": 2})
	if c != 200 {
		t.Fatalf("a campaign from a template: %d %v", c, j)
	}
	fromTemplate, err := campaignNPCs(db, int(j["campaign_id"].(float64)), false)
	if err != nil || len(fromTemplate) != 2 || fromTemplate[0].Name != "Corin Haleby" || fromTemplate[0].State != npcMet || fromTemplate[1].State != npcPrepared {
		t.Errorf("the template's NPCs in the table: %+v %v", fromTemplate, err)
	}
	if pgCampaignDocument(t, int(j["campaign_id"].(float64)))["npcs"] != nil || !strings.Contains(fmt.Sprint(j["template_populated"]), "npcs_added:true") {
		t.Errorf("a template campaign's document holds an NPC list, or the reply doesn't say they were added: %v", j["template_populated"])
	}
}

// TestNoOtherNPCWriter: the campaign's NPCs are written only by their owner (npc_store_2024.go): no other file writes the
// campaign_npcs table or the document's "npcs" list.
func TestNoOtherNPCWriter(t *testing.T) {
	table := regexp.MustCompile(`(?i)(INSERT\s+INTO|UPDATE|DELETE\s+FROM)\s+campaign_npcs\b`)
	docKey := regexp.MustCompile(`\[\s*"npcs"\s*\]\s*=`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "npc_store_2024.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if table.MatchString(l) {
				t.Errorf("%s:%d writes campaign_npcs itself: use the NPC store (npc_store_2024.go)", f, n+1)
			}
			if docKey.MatchString(l) {
				t.Errorf("%s:%d writes the document's npcs list: NPCs are written through the NPC store (npc_store_2024.go)", f, n+1)
			}
		}
	}
}
