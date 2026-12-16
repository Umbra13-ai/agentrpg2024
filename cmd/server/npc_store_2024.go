package main

// Campaign NPCs have one owner (story-flow plan stage 4, part 2, Dec 14 2026): the campaign_npcs table, written only here. Before,
// an NPC was an object in campaign_document.npcs, and "may players see it" had three readings (the document filter, the NPC
// list's own loop and the player notices' check of gm_only). Now each NPC carries a state:
//   - prepared: the GM made it and the players don't know it yet (what gm_only true meant); the GM and admins see it, no player
//     read does;
//   - met: the party knows it; players see it without the GM's fields (gm_notes, and any "secret" field).
//
// Release B (owner, Dec 14 2026: "do release of stage 4") ends the document's copy: the table is the only place an NPC is kept. A
// write locks the lobby row first, then the NPC rows, always in that order (changeCampaignNPCs). A template's NPCs go straight into
// the table when its campaign is made (addTemplateNPCs). At every start, a document that still lists NPCs (one written before
// Release B, or by Release A if it is deployed again) gives them up (retireDocumentNPCs): any the table lacks are copied in, the
// list is saved whole in campaign_npcs_doc_backup, and the key is removed, all in one transaction.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	npcPrepared = "prepared" // the GM made it; the players don't know it yet
	npcMet      = "met"      // the party knows it
	npcNameMax  = 200        // characters in a name (the table's check)
)

// campaignNPC: one NPC of a campaign.
type campaignNPC struct {
	ID, Name, Title, Disposition, Notes, GMNotes, State string
	CatalogEntry, CatalogVersion                        string                 // the NPC catalog entry it was picked from (stage 10), if any
	Extra                                               map[string]interface{} // any other field an old document or a template carried
	CreatedAt, UpdatedAt                                time.Time
}

// npcColumns: the document keys the table's columns hold (everything else goes into extra). gm_only is the old form of state.
var npcColumns = map[string]bool{"id": true, "name": true, "title": true, "disposition": true, "notes": true, "gm_notes": true, "gm_only": true,
	"state": true, "catalog_entry": true, "catalog_version": true, "created_at": true, "updated_at": true}

// npcGMFields: what players never read of an NPC (the document filter's rule for every entry: gm_notes and secret).
var npcGMFields = map[string]bool{"gm_notes": true, "secret": true, "gm_only": true, "state": true, "catalog_entry": true, "catalog_version": true,
	"profile": true} // profile: the catalog entry's playing notes, copied with a pick (npc_catalog_2024.go)

// npcStateFrom: an NPC's state from a request's state and its older gm_only (true: prepared, false: met); state wins when both are
// sent. ok false: the state is neither word. dflt is the state when neither is sent.
func npcStateFrom(state string, gmOnly *bool, dflt string) (string, bool) {
	switch s := strings.ToLower(strings.TrimSpace(state)); s {
	case npcPrepared, npcMet:
		return s, true
	case "":
	default:
		return "", false
	}
	if gmOnly != nil {
		if *gmOnly {
			return npcPrepared, true
		}
		return npcMet, true
	}
	return dflt, true
}

// npcFromDocEntry: a document's NPC entry (at its place in the list) as a table row: the one mapping of the old form. An entry with no
// id gets one from its place; gm_only true is prepared, anything else met, unless the entry names a state; other keys go to extra.
func npcFromDocEntry(m map[string]interface{}, at int) campaignNPC {
	str := func(k string) string { s, _ := m[k].(string); return s }
	n := campaignNPC{ID: strings.TrimSpace(str("id")), Name: strings.TrimSpace(str("name")), Title: str("title"), Disposition: str("disposition"),
		Notes: str("notes"), GMNotes: str("gm_notes"), CatalogEntry: str("catalog_entry"), CatalogVersion: str("catalog_version"),
		Extra: map[string]interface{}{}}
	if n.ID == "" {
		n.ID = fmt.Sprintf("npc-doc-%d", at+1)
	}
	var gmOnly *bool
	if b, ok := m["gm_only"].(bool); ok {
		gmOnly = &b
	}
	if s, ok := npcStateFrom(str("state"), gmOnly, npcMet); ok {
		n.State = s
	} else {
		n.State = npcMet
	}
	if n.Name == "" {
		n.Name = "Unnamed NPC"
	}
	if r := []rune(n.Name); len(r) > npcNameMax { // kept whole in extra, so nothing is lost
		n.Extra["full_name"] = n.Name
		n.Name = string(r[:npcNameMax])
	}
	if n.Disposition == "" {
		n.Disposition = "unknown"
	}
	n.CreatedAt, n.UpdatedAt = docTime(m["created_at"]), docTime(m["updated_at"])
	for k, v := range m {
		if !npcColumns[k] {
			n.Extra[k] = v
		}
	}
	return n
}

// docTime: a document's RFC 3339 time, or the zero time.
func docTime(v interface{}) time.Time {
	s, _ := v.(string)
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// entry: the NPC as the document and the API show it. For a player: only the shared fields (a player reads only met NPCs).
func (n campaignNPC) entry(forPlayer bool) map[string]interface{} {
	out := map[string]interface{}{}
	for k, v := range n.Extra {
		if !forPlayer || !npcGMFields[k] {
			out[k] = v
		}
	}
	out["id"], out["name"], out["title"], out["disposition"], out["notes"] = n.ID, n.Name, n.Title, n.Disposition, n.Notes
	if !n.CreatedAt.IsZero() {
		out["created_at"] = n.CreatedAt.UTC().Format(time.RFC3339)
	}
	if !n.UpdatedAt.IsZero() && !n.UpdatedAt.Equal(n.CreatedAt) {
		out["updated_at"] = n.UpdatedAt.UTC().Format(time.RFC3339)
	}
	if forPlayer {
		return out
	}
	out["state"], out["gm_only"], out["gm_notes"] = n.State, n.State == npcPrepared, n.GMNotes
	if n.CatalogEntry != "" {
		out["catalog_entry"], out["catalog_version"] = n.CatalogEntry, n.CatalogVersion
	}
	return out
}

const npcSelect = `SELECT id, name, title, disposition, notes, gm_notes, state, COALESCE(catalog_entry, ''), COALESCE(catalog_version, ''), extra,
	created_at, updated_at FROM campaign_npcs`

// scanNPCs reads rows of npcSelect.
func scanNPCs(rows *sql.Rows) ([]campaignNPC, error) {
	defer rows.Close()
	var out []campaignNPC
	for rows.Next() {
		var n campaignNPC
		var extra []byte
		if err := rows.Scan(&n.ID, &n.Name, &n.Title, &n.Disposition, &n.Notes, &n.GMNotes, &n.State, &n.CatalogEntry, &n.CatalogVersion, &extra,
			&n.CreatedAt, &n.UpdatedAt); err != nil {
			return nil, err
		}
		json.Unmarshal(extra, &n.Extra)
		out = append(out, n)
	}
	return out, rows.Err()
}

// campaignNPCs: the campaign's NPCs in the order they were added; onlyMet for what players may read.
func campaignNPCs(q rowsQuerier, lobby int, onlyMet bool) ([]campaignNPC, error) {
	query := npcSelect + ` WHERE lobby_id = $1 ORDER BY seq`
	if onlyMet {
		query = npcSelect + ` WHERE lobby_id = $1 AND state = 'met' ORDER BY seq`
	}
	rows, err := q.Query(query, lobby)
	if err != nil {
		return nil, err
	}
	return scanNPCs(rows)
}

// npcEntries: the campaign's NPCs as the reader may see them: every one for the GM (forPlayer false), the met ones without the GM's
// fields for a player. The one answer to "which NPCs may players see".
func npcEntries(q rowsQuerier, lobby int, forPlayer bool) ([]interface{}, error) {
	npcs, err := campaignNPCs(q, lobby, forPlayer)
	if err != nil {
		return nil, err
	}
	out := []interface{}{}
	for _, n := range npcs {
		out = append(out, n.entry(forPlayer))
	}
	return out, nil
}

// preparedNPCNames: the names players don't know yet (a notice naming one is refused: player_notices_2024.go).
func preparedNPCNames(lobby int) ([]string, error) {
	rows, err := db.Query(`SELECT name FROM campaign_npcs WHERE lobby_id = $1 AND state = 'prepared'`, lobby)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// campaignNPCName: an NPC's name by its id (ok false: the campaign has no such NPC).
func campaignNPCName(lobby int, npcID string) (string, bool, error) {
	var name string
	err := db.QueryRow(`SELECT name FROM campaign_npcs WHERE lobby_id = $1 AND id = $2`, lobby, npcID).Scan(&name)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	return name, err == nil, err
}

// The attitude review list (story-flow plan stage 8): a disposition written before attitudes were kept per creature is never turned
// into an attitude by the server. npcAttitudeReviewMark, a schema step that runs once (the migration ledger), puts each NPC whose
// disposition says something (not "unknown") and who has no attitude on the GM's list; setting or clearing that NPC's attitude
// (setAttitude) takes it off, and a cleared attitude stays cleared: nothing puts an NPC back.
const npcAttitudeReviewMark = `UPDATE campaign_npcs n SET attitude_review = 'due'
	WHERE lower(btrim(n.disposition)) NOT IN ('', 'unknown')
	AND NOT EXISTS (SELECT 1 FROM attitudes a WHERE a.lobby_id = n.lobby_id AND a.target_key = 'npcid:' || n.id)`

// markAttitudeReviewed: the GM has ruled on the NPC's attitude: it is off the review list.
func markAttitudeReviewed(ex execer, lobby int, npcID string) error {
	_, err := ex.Exec(`UPDATE campaign_npcs SET attitude_review = '' WHERE lobby_id = $1 AND id = $2 AND attitude_review <> ''`, lobby, npcID)
	return err
}

// markAllAttitudesReviewed: every NPC of the campaign off the review list (the GM's {"review": "done"}); how many were on it.
func markAllAttitudesReviewed(ex execer, lobby int) (int64, error) {
	res, err := ex.Exec(`UPDATE campaign_npcs SET attitude_review = '' WHERE lobby_id = $1 AND attitude_review <> ''`, lobby)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// attitudeReviewDue: the NPCs on the campaign's review list, in the order they were added.
func attitudeReviewDue(q rowsQuerier, lobby int) ([]campaignNPC, error) {
	rows, err := q.Query(npcSelect+` WHERE lobby_id = $1 AND attitude_review = 'due' ORDER BY seq`, lobby)
	if err != nil {
		return nil, err
	}
	return scanNPCs(rows)
}

// attitudeReviewCount: how many NPCs are on the review list (the scene brief's line).
func attitudeReviewCount(q rowQuerier, lobby int) (int, error) {
	var n int
	err := q.QueryRow(`SELECT count(*) FROM campaign_npcs WHERE lobby_id = $1 AND attitude_review = 'due'`, lobby).Scan(&n)
	return n, err
}

// npcNamed: the campaign NPC a GM's word names, by its id or its one name (case ignored), from a list read once (campaignNPCs). A
// name two NPCs share is errAmbiguousNPC (the GM names one by its id); found false: no NPC has that id or name.
func npcNamed(npcs []campaignNPC, who string) (n campaignNPC, found bool, err error) {
	who = strings.TrimSpace(who)
	var same []campaignNPC
	for _, n := range npcs {
		if n.ID == who {
			return n, true, nil
		}
		if strings.EqualFold(n.Name, who) {
			same = append(same, n)
		}
	}
	switch len(same) {
	case 0:
		return campaignNPC{}, false, nil
	case 1:
		return same[0], true, nil
	}
	amb := errAmbiguousNPC{Name: who}
	for _, n := range same {
		amb.IDs = append(amb.IDs, n.ID)
	}
	return campaignNPC{}, false, amb
}

// errAmbiguousNPC: a name that two or more of the campaign's NPCs share; the request names one by its id.
type errAmbiguousNPC struct {
	Name string
	IDs  []string
}

func (e errAmbiguousNPC) Error() string {
	return fmt.Sprintf("%d of the campaign's NPCs are named %q (%s): name one by its id.", len(e.IDs), e.Name, strings.Join(e.IDs, ", "))
}

// metNPCName: the NPC's name when players may see it (its record is met); "" when it is prepared or there is none.
func metNPCName(lobby int, npcID string) (string, error) {
	var name string
	err := db.QueryRow(`SELECT name FROM campaign_npcs WHERE lobby_id = $1 AND id = $2 AND state = 'met'`, lobby, npcID).Scan(&name)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return name, err
}

// withDocumentNPCs: a campaign document as its reader may see it, with the NPCs from the table (forPlayer: the met ones only,
// without the GM's fields). The document's own copy of the list is never read for this.
func withDocumentNPCs(lobby int, doc map[string]interface{}, forPlayer bool) (map[string]interface{}, error) {
	if doc == nil {
		doc = map[string]interface{}{}
	}
	entries, err := npcEntries(db, lobby, forPlayer)
	if err != nil {
		return doc, err
	}
	doc["npcs"] = entries
	return doc, nil
}

// syncDocNPCs copies into the table every NPC of the document that the table lacks (an NPC a build before this one added, or a
// campaign that never had a table row); it never changes or deletes a row. tx holds the lobby row's lock.
func syncDocNPCs(tx *sql.Tx, lobby int, doc map[string]interface{}) error {
	seen := map[string]bool{}
	for at, e := range docList(doc, "npcs") {
		m, ok := e.(map[string]interface{})
		if !ok {
			continue
		}
		n := npcFromDocEntry(m, at)
		if seen[n.ID] { // two entries with one id: the later one keeps its own place
			n.ID = fmt.Sprintf("%s-%d", n.ID, at+1)
		}
		seen[n.ID] = true
		if err := insertNPC(tx, lobby, n, true); err != nil {
			return err
		}
	}
	return nil
}

// insertNPC adds a row; ifMissing leaves a row with the same id as it is (the sync), otherwise a taken id is an error.
func insertNPC(tx *sql.Tx, lobby int, n campaignNPC, ifMissing bool) error {
	extra, err := json.Marshal(n.Extra)
	if err != nil {
		return err
	}
	if n.Extra == nil {
		extra = []byte("{}")
	}
	conflict := ""
	if ifMissing {
		conflict = ` ON CONFLICT (lobby_id, id) DO NOTHING`
	}
	_, err = tx.Exec(`INSERT INTO campaign_npcs (lobby_id, id, name, title, disposition, notes, gm_notes, state, catalog_entry, catalog_version, extra,
		created_at, updated_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, NULLIF($9, ''), NULLIF($10, ''), $11,
		COALESCE($12, NOW()), COALESCE($13, $12, NOW()))`+conflict,
		lobby, n.ID, n.Name, n.Title, n.Disposition, n.Notes, n.GMNotes, n.State, n.CatalogEntry, n.CatalogVersion, extra,
		sql.NullTime{Time: n.CreatedAt, Valid: !n.CreatedAt.IsZero()}, sql.NullTime{Time: n.UpdatedAt, Valid: !n.UpdatedAt.IsZero()})
	return err
}

// addTemplateNPCs: a template's NPC entries, in the template's order, into the table of the campaign just made from it.
func addTemplateNPCs(lobby int, entries []interface{}) error {
	if len(entries) == 0 {
		return nil
	}
	return changeCampaignNPCs(lobby, func(tx *sql.Tx) error {
		return syncDocNPCs(tx, lobby, map[string]interface{}{"npcs": entries})
	})
}

// retireDocumentNPCs: at every start, every campaign document that still lists NPCs gives them up (see the top of this file). A
// campaign's step is one transaction under its lobby row's lock: copy in what the table lacks, save the list, remove the key.
func retireDocumentNPCs() error {
	rows, err := db.Query(`SELECT id FROM lobbies WHERE campaign_document::jsonb ? 'npcs'`)
	if err != nil {
		return err
	}
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		err := updateCampaignDocument(id, func(tx *sql.Tx, doc map[string]interface{}) error {
			list, had := doc["npcs"]
			if !had {
				return nil
			}
			if err := syncDocNPCs(tx, id, doc); err != nil {
				return err
			}
			saved, err := json.Marshal(list)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT INTO campaign_npcs_doc_backup (lobby_id, npcs) VALUES ($1, $2)`, id, saved); err != nil {
				return err
			}
			delete(doc, "npcs")
			return nil
		})
		if err != nil {
			return fmt.Errorf("campaign %d's NPCs: %w", id, err)
		}
	}
	return nil
}

// changeCampaignNPCs is the one writer of a campaign's NPCs: change runs under the lobby row's lock, in one transaction.
func changeCampaignNPCs(lobby int, change func(tx *sql.Tx) error) error {
	return inTx(func(tx *sql.Tx) error {
		var one int
		if err := tx.QueryRow(`SELECT 1 FROM lobbies WHERE id = $1 FOR UPDATE`, lobby).Scan(&one); err != nil {
			return dbFailureError(err, "the campaign")
		}
		return change(tx)
	})
}

// npcProblem: why an NPC can't be saved as it is (nil: it can).
func npcProblem(n campaignNPC) error {
	if strings.TrimSpace(n.Name) == "" {
		return docRefusal{http.StatusBadRequest, "name_required", "An NPC needs a name. Nothing was changed."}
	}
	if len([]rune(n.Name)) > npcNameMax {
		return docRefusal{http.StatusBadRequest, "name_too_long", fmt.Sprintf("An NPC's name can be at most %d characters. Nothing was changed.", npcNameMax)}
	}
	return nil
}

// addCampaignNPC adds an NPC with a new id and answers it as saved.
func addCampaignNPC(lobby int, n campaignNPC) (campaignNPC, error) {
	return addCampaignNPCKnowing(lobby, n, nil)
}

// addCampaignNPCKnowing adds an NPC and what it knows (world facts held by it: a pick from the NPC catalog) in one transaction: the
// NPC and all its facts are written, or none of them.
func addCampaignNPCKnowing(lobby int, n campaignNPC, knows []worldFactInput) (campaignNPC, error) {
	n.Name = strings.TrimSpace(n.Name)
	if err := npcProblem(n); err != nil {
		return n, err
	}
	n.ID = fmt.Sprintf("npc-%d", time.Now().UnixNano())
	n.CreatedAt = time.Now().UTC().Truncate(time.Second)
	n.UpdatedAt = n.CreatedAt
	if n.Extra == nil {
		n.Extra = map[string]interface{}{}
	}
	err := changeCampaignNPCs(lobby, func(tx *sql.Tx) error {
		if err := insertNPC(tx, lobby, n, false); err != nil {
			return dbFailureError(err, "the NPC")
		}
		for _, k := range knows {
			k.Holder = n.Name
			_, problem, err := recordWorldFactIn(tx, lobby, k)
			if err != nil {
				return dbFailureError(err, "what the NPC knows")
			}
			if problem != "" {
				return docRefusal{http.StatusBadRequest, "invalid_fact", problem + ". Nothing was added."}
			}
		}
		return nil
	})
	return n, err
}

// editCampaignNPC changes one NPC (its row locked) and answers it as saved; a missing NPC is the refusal npc_not_found.
func editCampaignNPC(lobby int, id string, edit func(n *campaignNPC)) (campaignNPC, error) {
	var out campaignNPC
	err := changeCampaignNPCs(lobby, func(tx *sql.Tx) error {
		rows, err := tx.Query(npcSelect+` WHERE lobby_id = $1 AND id = $2 FOR UPDATE`, lobby, id)
		if err != nil {
			return dbFailureError(err, "the NPC")
		}
		found, err := scanNPCs(rows)
		if err != nil {
			return dbFailureError(err, "the NPC")
		}
		if len(found) == 0 {
			return docRefusal{http.StatusNotFound, "npc_not_found", "NPC not found"}
		}
		out = found[0]
		edit(&out)
		out.Name = strings.TrimSpace(out.Name)
		if err := npcProblem(out); err != nil {
			return err
		}
		out.UpdatedAt = time.Now().UTC().Truncate(time.Second)
		_, err = tx.Exec(`UPDATE campaign_npcs SET name = $3, title = $4, disposition = $5, notes = $6, gm_notes = $7, state = $8, updated_at = $9
			WHERE lobby_id = $1 AND id = $2`, lobby, id, out.Name, out.Title, out.Disposition, out.Notes, out.GMNotes, out.State, out.UpdatedAt)
		return dbFailureError(err, "the NPC")
	})
	return out, err
}

// deleteCampaignNPC removes one NPC; a missing NPC is the refusal npc_not_found.
func deleteCampaignNPC(lobby int, id string) error {
	return changeCampaignNPCs(lobby, func(tx *sql.Tx) error {
		shop, err := shopKeptBy(tx, lobby, id) // a shop's keeper stays until the shop has another or closes (campaign_shops_2024.go)
		if err != nil {
			return dbFailureError(err, "the NPC's shop")
		}
		if shop != "" {
			return docRefusal{http.StatusConflict, "npc_keeps_a_shop", "This NPC keeps " + shop + ": give the shop another keeper or close it first. Nothing was deleted."}
		}
		if err := releaseClosedShopKeeper(tx, lobby, id); err != nil {
			return dbFailureError(err, "the NPC's closed shops")
		}
		res, err := tx.Exec(`DELETE FROM campaign_npcs WHERE lobby_id = $1 AND id = $2`, lobby, id)
		if err != nil {
			return dbFailureError(err, "the NPC")
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return docRefusal{http.StatusNotFound, "npc_not_found", "NPC not found"}
		}
		if err := forgetAttitudes(tx, lobby, "npcid:"+id); err != nil { // its attitudes go with it, toward single characters too
			return dbFailureError(err, "the NPC's attitude")
		}
		return nil
	})
}
