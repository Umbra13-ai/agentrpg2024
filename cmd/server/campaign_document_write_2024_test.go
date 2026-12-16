package main

// The campaign document's one writer (campaign_document_write_2024.go): no other code writes the column, writes at once all land,
// a refused change writes nothing, and a stored document that isn't an object is never written over.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

func TestNoOtherCampaignDocumentWriter(t *testing.T) {
	allowed := map[string]bool{"campaign_document_write_2024.go:updateCampaignDocument": true}
	writer := regexp.MustCompile("(?is)UPDATE\\s+lobbies\\s+SET[^;`\"]{0,300}?\\bcampaign_document\\b")
	funcName := regexp.MustCompile(`(?m)^func (?:\([^)]*\) )?(\w+)`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		src := string(b)
		for _, m := range writer.FindAllStringIndex(src, -1) {
			fn := ""
			for _, d := range funcName.FindAllStringSubmatchIndex(src[:m[0]], -1) {
				fn = src[d[2]:d[3]]
			}
			if !allowed[f+":"+fn] {
				t.Errorf("%s:%d (%s) writes the campaign document itself: use updateCampaignDocument (campaign_document_write_2024.go)",
					f, strings.Count(src[:m[0]], "\n")+1, fn)
			}
		}
	}
}

// pgCampaignDocument reads the stored document.
func pgCampaignDocument(t *testing.T, camp int) map[string]interface{} {
	t.Helper()
	var raw []byte
	if err := db.QueryRow(`SELECT COALESCE(campaign_document, '{}') FROM lobbies WHERE id = $1`, camp).Scan(&raw); err != nil {
		t.Fatalf("read the document: %v", err)
	}
	doc := map[string]interface{}{}
	json.Unmarshal(raw, &doc)
	return doc
}

func TestPostgresCampaignDocumentWritesAtOnceAllLand(t *testing.T) {
	testPostgres(t)
	_, gm := pgAgent(t, "docwrite gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": fmt.Sprintf("Pg docwrite %d", testStamp()), "max_players": 2})
	camp := int(j["campaign_id"].(float64))
	base := fmt.Sprintf("/api/campaigns/%d/campaign", camp)
	before := pgCampaignDocument(t, camp)

	// 12 NPCs, 12 quests and 12 sections sent at once. The campaign's request gate may refuse some (409, nothing changed);
	// every one answered 200 is kept: a quest or section in the document, an NPC in its table (npc_store_2024.go).
	const each = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	landed := map[string]int{}
	codes := make(chan string, 3*each)
	for i := 0; i < each; i++ {
		for _, call := range []struct {
			path string
			body map[string]interface{}
		}{
			{base + "/npcs", map[string]interface{}{"name": fmt.Sprintf("Npc %d", i)}},
			{base + "/quests", map[string]interface{}{"title": fmt.Sprintf("Quest %d", i)}},
			{base + "/sections", map[string]interface{}{"type": "notes", "title": fmt.Sprintf("Note %d", i), "content": "x"}},
		} {
			wg.Add(1)
			go func(path string, body map[string]interface{}) {
				defer wg.Done()
				c, j := pgCall(t, "POST", path, gm, body)
				switch {
				case c == 200:
					mu.Lock()
					landed[path[strings.LastIndex(path, "/")+1:]]++
					mu.Unlock()
				case c != 409 || j["error"] != "combat_operation_in_progress":
					codes <- fmt.Sprintf("%s: %d %v", path, c, j)
				}
			}(call.path, call.body)
		}
	}
	wg.Wait()
	close(codes)
	for c := range codes {
		t.Errorf("a write at once failed: %s", c)
	}
	doc := pgCampaignDocument(t, camp)
	for _, key := range []string{"quests", "sections"} {
		if got, want := len(docList(doc, key)), len(docList(before, key))+landed[key]; got != want {
			t.Errorf("%s: %d in the document after %d answered 200, want %d (a write was lost)", key, got, landed[key], want)
		}
	}
	if npcs, err := campaignNPCs(db, camp, false); err != nil || len(npcs) != landed["npcs"] {
		t.Errorf("npcs: %d in the table after %d answered 200 (%v): a write was lost", len(npcs), landed["npcs"], err)
	}
}

// The writer itself, called at once from 24 goroutines (no request gate between them): every change lands. Before it, each
// writer read the document and wrote the whole of it back, so a change made between another's read and write was lost.
func TestPostgresUpdateCampaignDocumentAtOnce(t *testing.T) {
	testPostgres(t)
	_, gm := pgAgent(t, "docrace gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": fmt.Sprintf("Pg docrace %d", testStamp()), "max_players": 2})
	camp := int(j["campaign_id"].(float64))
	const n = 24
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- updateCampaignDocument(camp, func(_ *sql.Tx, doc map[string]interface{}) error {
				doc["npcs"] = append(docList(doc, "npcs"), map[string]interface{}{"id": fmt.Sprintf("npc-race-%d", i)})
				return nil
			})
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Errorf("a change at once failed: %v", err)
		}
	}
	npcs := docList(pgCampaignDocument(t, camp), "npcs")
	for i := 0; i < n; i++ {
		if docEntryIndex(npcs, fmt.Sprintf("npc-race-%d", i)) < 0 {
			t.Errorf("npc-race-%d was lost (%d of %d in the document)", i, len(npcs), n)
		}
	}
}

func TestPostgresCampaignDocumentEditsAndRefusals(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "docedit", 1)
	base := fmt.Sprintf("/api/campaigns/%d/campaign", camp)
	id := func(j map[string]interface{}, key string) string {
		m, _ := j[key].(map[string]interface{})
		return fmt.Sprint(m["id"])
	}
	_, a := pgCall(t, "POST", base+"/npcs", gm, map[string]interface{}{"name": "Odo", "notes": "a ferryman"})
	_, b := pgCall(t, "POST", base+"/npcs", gm, map[string]interface{}{"name": "Wen"})
	odo, wen := id(a, "npc"), id(b, "npc")

	// an edit changes only what it names; a delete removes only its NPC
	if c, j := pgCall(t, "PUT", base+"/npcs/"+odo, gm, map[string]interface{}{"disposition": "friendly"}); c != 200 {
		t.Fatalf("edit: %d %v", c, j)
	}
	if c, j := pgCall(t, "DELETE", base+"/npcs/"+wen, gm, nil); c != 200 || j["deleted_id"] != wen {
		t.Fatalf("delete: %d %v", c, j)
	}
	npcs, err := npcEntries(db, camp, false) // the NPCs' one place (npc_store_2024.go)
	if err != nil {
		t.Fatal(err)
	}
	if at := docEntryIndex(npcs, odo); at < 0 {
		t.Fatalf("the edited NPC is gone: %v", npcs)
	} else if m := npcs[at].(map[string]interface{}); m["disposition"] != "friendly" || m["notes"] != "a ferryman" || m["name"] != "Odo" {
		t.Errorf("the edit changed more or less than it named: %v", m)
	}
	if docEntryIndex(npcs, wen) >= 0 {
		t.Errorf("the deleted NPC is still there")
	}

	// a missing NPC, section, quest or observation is refused with its code, and nothing is written
	before := pgCampaignDocument(t, camp)
	for _, call := range []struct{ method, path, code string }{
		{"PUT", base + "/npcs/npc-0", "npc_not_found"},
		{"DELETE", base + "/npcs/npc-0", "npc_not_found"},
		{"PUT", base + "/sections/sec-0", "section_not_found"},
		{"DELETE", base + "/sections/sec-0", "section_not_found"},
		{"PATCH", base + "/quests/quest-0", "quest_not_found"},
		{"POST", fmt.Sprintf("/api/campaigns/%d/observations/0/promote", camp), "observation_not_found"},
	} {
		body := map[string]interface{}{"name": "Bram", "title": "t", "status": "completed", "section": "story_so_far"}
		if call.method == "DELETE" {
			body = nil
		} else if strings.Contains(call.path, "/sections/") {
			body = map[string]interface{}{"title": "t"}
		} else if strings.Contains(call.path, "/quests/") {
			body = map[string]interface{}{"status": "completed"}
		} else if strings.Contains(call.path, "/promote") {
			body = map[string]interface{}{"section": "story_so_far"}
		} else {
			body = map[string]interface{}{"name": "Bram"}
		}
		if c, j := pgCall(t, call.method, call.path, gm, body); c != 404 || j["error"] != call.code {
			t.Errorf("%s %s: %d %v, want 404 %s", call.method, call.path, c, j, call.code)
		}
	}
	if after := pgCampaignDocument(t, camp); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Errorf("a refused change wrote the document:\nbefore %v\nafter  %v", before, after)
	}

	// a player is refused before anything is read or written
	if c, _ := pgCall(t, "POST", base+"/npcs", toks[0], map[string]interface{}{"name": "Tessa"}); c == 200 {
		t.Errorf("a player added an NPC")
	}

	// a promoted observation is marked and added to story_so_far together
	var obs int
	if err := db.QueryRow(`INSERT INTO observations (lobby_id, observer_id, target_id, observation_type, content) VALUES ($1, $2, $2, 'world', 'QZV the bell rang twice') RETURNING id`, camp, chars[0]).Scan(&obs); err != nil {
		t.Fatalf("insert an observation: %v", err)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/observations/%d/promote", camp, obs), gm, map[string]interface{}{"section": "story_so_far"}); c != 200 {
		t.Fatalf("promote: %d %v", c, j)
	}
	var promoted bool
	db.QueryRow(`SELECT promoted FROM observations WHERE id = $1`, obs).Scan(&promoted)
	if story, _ := pgCampaignDocument(t, camp)["story_so_far"].(string); !promoted || !strings.Contains(story, "QZV the bell rang twice") {
		t.Errorf("promote: marked %v, story_so_far %q", promoted, story)
	}
}

func TestPostgresCampaignDocumentUnreadableIsKept(t *testing.T) {
	testPostgres(t)
	_, gm := pgAgent(t, "docodd gm")
	_, j := pgCall(t, "POST", "/api/campaigns", gm, map[string]interface{}{"name": fmt.Sprintf("Pg docodd %d", testStamp()), "max_players": 2})
	camp := int(j["campaign_id"].(float64))
	path := fmt.Sprintf("/api/campaigns/%d/campaign/quests", camp) // a write to the document (an NPC is kept in its own table)

	// a document that isn't an object is refused, and left as it is
	if _, err := db.Exec(`UPDATE lobbies SET campaign_document = '[1, 2]' WHERE id = $1`, camp); err != nil {
		t.Fatalf("set an odd document: %v", err)
	}
	if c, j := pgCall(t, "POST", path, gm, map[string]interface{}{"title": "Find Bram"}); c != 409 || j["error"] != "campaign_document_unreadable" {
		t.Errorf("an unreadable document: %d %v, want 409 campaign_document_unreadable", c, j)
	}
	var raw string
	db.QueryRow(`SELECT campaign_document::text FROM lobbies WHERE id = $1`, camp).Scan(&raw)
	if raw != "[1, 2]" {
		t.Errorf("the unreadable document was written over: %s", raw)
	}

	// a stored JSON null is an empty document
	if _, err := db.Exec(`UPDATE lobbies SET campaign_document = 'null' WHERE id = $1`, camp); err != nil {
		t.Fatalf("set a null document: %v", err)
	}
	if c, j := pgCall(t, "POST", path, gm, map[string]interface{}{"title": "Find Bram"}); c != 200 {
		t.Fatalf("a null document: %d %v", c, j)
	}
	if n := len(docList(pgCampaignDocument(t, camp), "quests")); n != 1 {
		t.Errorf("after a quest added to a null document: %d quests", n)
	}
}
