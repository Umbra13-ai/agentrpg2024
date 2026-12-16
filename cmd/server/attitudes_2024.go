package main

// Attitudes (SRD 5.2.1 Rules Glossary): a monster or NPC is Friendly, Indifferent (the default) or Hostile toward the characters
// ("a starting attitude toward a player character": one attitude can differ from one character to another).
// Friendly gives Advantage on an ability check to influence it, Hostile gives Disadvantage. The GM records attitudes here; the
// Influence action then uses the right one, and attitude shifts persist.
//   - One attitude per creature (story-flow plan stage 8). resolveAttitudeTarget is the one place that decides whose attitude a
//     request means, and so its key: a campaign NPC by its record (npcid:<id>, by its id or its one name; a name two NPCs share is
//     refused, never guessed), a creature of the fight by its combat id (id:<n>), a name with no NPC record as written (npc:<name>).
//     A creature of the fight added as a campaign NPC (combat/add's npc) is linked to it (fight_npcs) and has the NPC's attitude: one,
//     not two. setAttitude is the one writer.
//   - Toward one character (owner, Dec 14 2026): a creature's own attitude (character_id 0) is toward everyone; the GM may set a
//     different one toward one character (toward). An Influence reads the influencing character's, else the creature's own
//     (attitudeFor); setting either rolls the Influence checks it decides (rollWaitingInfluences). The sides of a fight read the
//     creature's own only (fightAttitudes). An attitude toward a character no longer in the campaign is never read or listed.
//   - A fight's own attitudes and links end with the fight; an NPC's attitude stays, through a rename too (its key is its id).
//   - No attitude recorded is unknown, not Indifferent: the GM's list says which NPCs have none.
//   - The dispositions written before (campaign_npcs.disposition) were never turned into attitudes: each is on the GM's review list
//     (npc_store_2024.go, attitudeReviewDue) until the GM sets or clears that NPC's attitude.

import (
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
)

// attitudeWords: the attitudes a creature can have (Indifferent is the default of a creature with none recorded).
var attitudeWords = []string{"friendly", "indifferent", "hostile"}

// attitudeRekeySchema: an attitude recorded by a name that is now one campaign NPC's moves to that NPC's record (its key is its id),
// unless the NPC already has one; a name two NPCs share stays as it was. An Influence still waiting on that name moves with it.
const attitudeRekeySchema = `UPDATE attitudes a SET target_key = 'npcid:' || n.id, name = n.name
	FROM campaign_npcs n
	WHERE n.lobby_id = a.lobby_id AND a.target_key = 'npc:' || lower(btrim(n.name))
	AND (SELECT count(*) FROM campaign_npcs m WHERE m.lobby_id = n.lobby_id AND lower(btrim(m.name)) = lower(btrim(n.name))) = 1
	AND NOT EXISTS (SELECT 1 FROM attitudes b WHERE b.lobby_id = a.lobby_id AND b.target_key = 'npcid:' || n.id);
UPDATE influence_waiting w SET creature_key = 'npcid:' || n.id
	FROM campaign_npcs n
	WHERE w.settled_at IS NULL AND n.lobby_id = w.lobby_id AND w.creature_key = 'npc:' || lower(btrim(n.name))
	AND (SELECT count(*) FROM campaign_npcs m WHERE m.lobby_id = n.lobby_id AND lower(btrim(m.name)) = lower(btrim(n.name))) = 1`

// attitudeTarget: whose attitude a request means (resolveAttitudeTarget), and toward whom.
type attitudeTarget struct {
	Key        string // the attitudes row: npcid:<npc id>, id:<combat id> or npc:<name, lower case>
	Name       string // the creature's name as players and the GM know it
	NPCID      string // the campaign NPC, when it is one
	Toward     int    // the one character the attitude is toward (0: the creature's own attitude, toward everyone)
	TowardName string // that character's name
}

// resolveAttitudeTarget: the creature a request means, a creature of the fight by targetID (linked to its NPC when it was added as
// one) or an NPC by npc (its id or its one name). A name no NPC record has is kept as written.
func resolveAttitudeTarget(q interface {
	rowsQuerier
	rowQuerier
}, lobby, targetID int, npc string) (attitudeTarget, error) {
	if targetID != 0 {
		var npcID, name string
		err := q.QueryRow(`SELECT f.npc_id, n.name FROM fight_npcs f JOIN campaign_npcs n ON n.lobby_id = f.lobby_id AND n.id = f.npc_id
			WHERE f.lobby_id = $1 AND f.combat_id = $2`, lobby, targetID).Scan(&npcID, &name)
		switch {
		case err == nil:
			return attitudeTarget{Key: "npcid:" + npcID, Name: name, NPCID: npcID}, nil
		case err != sql.ErrNoRows:
			return attitudeTarget{}, err
		}
		return attitudeTarget{Key: fmt.Sprintf("id:%d", targetID), Name: creatureName(lobby, targetID)}, nil
	}
	npc = strings.TrimSpace(npc)
	npcs, err := campaignNPCs(q, lobby, false)
	if err != nil {
		return attitudeTarget{}, err
	}
	n, found, err := npcNamed(npcs, npc)
	switch {
	case err != nil:
		return attitudeTarget{}, err
	case !found:
		return attitudeTarget{Key: "npc:" + strings.ToLower(npc), Name: npc}, nil
	}
	return attitudeTarget{Key: "npcid:" + n.ID, Name: n.Name, NPCID: n.ID}, nil
}

// setAttitude is the one writer of an attitude ("clear" forgets it): the GM's attitude request and combat/add. t.Toward names the one
// character it is toward (0: the creature's own). Clearing the creature's own leaves its attitudes toward single characters, and
// clearing one of those leaves its own. Setting or clearing an NPC's own attitude takes it off the review list (the GM has ruled on it).
func setAttitude(ex execer, lobby int, t attitudeTarget, att string) error {
	var err error
	if att == "clear" {
		_, err = ex.Exec(`DELETE FROM attitudes WHERE lobby_id = $1 AND target_key = $2 AND character_id = $3`, lobby, t.Key, t.Toward)
	} else {
		_, err = ex.Exec(`INSERT INTO attitudes (lobby_id, target_key, name, attitude, character_id) VALUES ($1,$2,$3,$4,$5)
			ON CONFLICT (lobby_id, target_key, character_id) DO UPDATE SET attitude = EXCLUDED.attitude, name = EXCLUDED.name`, lobby, t.Key, t.Name, att, t.Toward)
	}
	if err == nil && t.NPCID != "" && t.Toward == 0 {
		err = markAttitudeReviewed(ex, lobby, t.NPCID)
	}
	return err
}

// forgetAttitudes: every attitude of the creature, its own and toward single characters (an NPC removed from the campaign).
func forgetAttitudes(ex execer, lobby int, key string) error {
	_, err := ex.Exec(`DELETE FROM attitudes WHERE lobby_id = $1 AND target_key = $2`, lobby, key)
	return err
}

// linkFightNPC: a creature of the fight is the campaign NPC npcID (combat/add's npc): it has the NPC's attitude while the fight lasts.
// The NPC is in a fight once (fight_npcs' unique key): a second link fails.
func linkFightNPC(ex execer, lobby, combatID int, npcID string) error {
	_, err := ex.Exec(`INSERT INTO fight_npcs (lobby_id, combat_id, npc_id) VALUES ($1, $2, $3)`, lobby, combatID, npcID)
	return err
}

// npcInFight: the combat id of the creature of the fight that is the NPC (0 for none).
func npcInFight(q rowQuerier, lobby int, npcID string) (int, error) {
	var id int
	err := q.QueryRow(`SELECT combat_id FROM fight_npcs WHERE lobby_id = $1 AND npc_id = $2`, lobby, npcID).Scan(&id)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return id, err
}

// clearFightAttitudes: the attitudes of a fight's monsters and their links to NPCs end with the fight (a new fight gives its ids again
// from -1), called when a fight starts and when it ends (combat_state_2024.go). An NPC's own attitude stays.
func clearFightAttitudes(ex execer, lobby int) {
	clearFightAttitudesIn(ex, lobby)
}

// clearFightAttitudesIn: the same, with its result for a caller in a transaction.
func clearFightAttitudesIn(ex execer, lobby int) (sql.Result, error) {
	if _, err := ex.Exec(`DELETE FROM fight_npcs WHERE lobby_id = $1`, lobby); err != nil {
		return nil, err
	}
	return ex.Exec(`DELETE FROM attitudes WHERE lobby_id = $1 AND target_key LIKE 'id:-%'`, lobby)
}

// fightAttitudes: the attitude the GM recorded for each creature of the fight, by its combat id (a creature added as a campaign NPC
// has the NPC's): its own attitude, toward everyone, which decides its side; one toward a single character doesn't.
func fightAttitudes(lobby int) map[int]string {
	out := map[int]string{}
	if db == nil || lobby == 0 {
		return out
	}
	rows, err := db.Query(`SELECT target_key, attitude FROM attitudes WHERE lobby_id = $1 AND target_key LIKE 'id:%' AND character_id = 0
		UNION ALL
		SELECT 'id:' || f.combat_id, a.attitude FROM fight_npcs f JOIN attitudes a ON a.lobby_id = f.lobby_id AND a.target_key = 'npcid:' || f.npc_id
		WHERE f.lobby_id = $1 AND a.character_id = 0`, lobby)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var k, a string
		var id int
		if rows.Scan(&k, &a) == nil {
			if _, err := fmt.Sscanf(k, "id:%d", &id); err == nil {
				out[id] = a
			}
		}
	}
	return out
}

// hostileInFight: a creature of the fight is the party's enemy unless the GM recorded it as Friendly or Indifferent (the guards the
// party defends, a merchant caught in the fight). my-turn's enemies and its hints read it.
func hostileInFight(attitude string) bool { return attitude == "" || attitude == "hostile" }

// fightSide: the side of a fight a creature is on (owner, Nov 30: a monster's "creature of its choice" is its enemies): "party" for a character,
// a companion and a creature the GM recorded Friendly; "foe" for a creature hostile to the party (hostileInFight); "" for an Indifferent one,
// which chooses no side and is chosen by none. att is fightAttitudes'.
func fightSide(id int, att map[int]string) string {
	if id > 0 {
		return "party" // a character, or a companion (its combat id is positive too)
	}
	a := att[id]
	switch {
	case a == "friendly":
		return "party"
	case hostileInFight(a):
		return "foe"
	}
	return ""
}

// attitudeFor finds the attitude toward character charID of the creature an Influence action is aimed at: the combatant in target_id
// (its NPC's, when it is one), or an NPC whose name appears in the description (an NPC's name as its record has it now). A creature's
// attitude toward that character comes before its own. ok is false when none is recorded, or when two creatures with different
// attitudes answer to the name found.
func attitudeFor(lobbyID, charID, targetID int, description string) (attitude, name string, ok bool) {
	if db == nil || lobbyID == 0 {
		return "", "", false
	}
	if targetID != 0 {
		t, err := resolveAttitudeTarget(db, lobbyID, targetID, "")
		if err == nil && db.QueryRow(`SELECT attitude FROM attitudes WHERE lobby_id = $1 AND target_key = $2 AND character_id IN (0, $3)
			ORDER BY character_id DESC LIMIT 1`, lobbyID, t.Key, charID).Scan(&attitude) == nil {
			return attitude, t.Name, true
		}
	}
	rows, err := db.Query(`SELECT DISTINCT ON (a.target_key) a.attitude, COALESCE(n.name, a.name) FROM attitudes a
		LEFT JOIN campaign_npcs n ON n.lobby_id = a.lobby_id AND a.target_key = 'npcid:' || n.id
		WHERE a.lobby_id = $1 AND (a.target_key LIKE 'npc:%' OR a.target_key LIKE 'npcid:%') AND a.character_id IN (0, $2)
		ORDER BY a.target_key, a.character_id DESC`, lobbyID, charID)
	if err != nil {
		return "", "", false
	}
	defer rows.Close()
	d := strings.ToLower(description)
	best, clash := "", false
	for rows.Next() {
		var a, n string
		if rows.Scan(&a, &n) != nil || n == "" || !strings.Contains(d, strings.ToLower(n)) {
			continue
		}
		switch {
		case len(n) > len(best):
			attitude, name, best, clash = a, n, n, false
		case strings.EqualFold(n, best) && a != attitude:
			clash = true // two creatures of that name, two attitudes: the GM decides which one is meant
		}
	}
	return attitude, name, best != "" && !clash
}

// @Summary NPC and monster attitudes
// @Description A creature's attitude toward the characters: friendly, indifferent or hostile. Friendly gives Advantage on Influence checks against it, Hostile Disadvantage. A creature with none recorded is unknown (the GET list names the NPCs with none); in a fight, a creature with none, or a Hostile one, is the party's enemy in what players read (my-turn's enemies): mark the creatures the party fights beside Friendly or Indifferent (here, or with attitude in combat/add). Each creature has one attitude of its own, toward everyone, and may have a different one toward a single character: add toward, a character of the campaign by id or name ({"npc": "npc-17", "attitude": "hostile", "toward": "Ilsabet"}). An Influence uses the influencing character's, else the creature's own; a fight's sides use its own only; clearing one leaves the other. A campaign NPC is named by its id or its name ({"npc": "npc-17", "attitude": "hostile"}; a name two NPCs share is refused with their ids); a creature of the fight by target_id ({"target_id": -2, "attitude": "friendly"}): one added as a campaign NPC (combat/add's npc) has that NPC's attitude, which stays after the fight; another's ends with the fight. A name with no NPC record is kept as written. attitude "clear" forgets it. GET ?campaign_id lists them, the NPCs with none, and the review list: dispositions written before attitudes were kept per creature, which the server never turns into attitudes itself; setting or clearing that NPC's attitude takes it off, and {"review": "done"} takes them all off. Players see the effect in their Influence result, not this list. Every Influence check waiting on this creature's attitude is rolled when you set it, for its player: one d20 if Indifferent, two if Friendly (Advantage) or Hostile (Disadvantage), against DC 15 or the creature's Intelligence score, whichever is higher (send dc for another); the reply's influence_rolls carries each total and outcome to narrate from.
// @Tags GM
// @Body Creature and attitude
// @Router /gm/attitude [get]
// @Router /gm/attitude [post]
func handleGMAttitude(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TargetID int    `json:"target_id"`
		NPC      string `json:"npc"`      // a campaign NPC by its id or name, or any named creature (not a combatant), instead of target_id
		Attitude string `json:"attitude"` // friendly, indifferent, hostile or clear
		Toward   string `json:"toward"`   // one character of the campaign (id or name) the attitude is toward; left out: toward everyone
		DC       int    `json:"dc"`       // an Influence check's DC, when it isn't 15 or the creature's Intelligence score (influence_2024.go)
		Review   string `json:"review"`   // "done": every NPC on the review list is taken off it, attitudes unchanged
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		list, unknown, review, err := attitudeList(lobby)
		if answerDBFailure(w, err, "the attitudes") {
			return
		}
		writeJSONStatus(w, 200, map[string]interface{}{"attitudes": list, "npcs_with_no_attitude": unknown, "review": review})
		return
	}
	if strings.TrimSpace(req.Review) != "" {
		if strings.TrimSpace(req.Review) != "done" || req.TargetID != 0 || strings.TrimSpace(req.NPC) != "" || req.Attitude != "" || strings.TrimSpace(req.Toward) != "" {
			dmBadRequest(w, "invalid_review", `Send {"review": "done"} alone to take every NPC off the review list (their attitudes stay as they are).`)
			return
		}
		n, err := markAllAttitudesReviewed(db, lobby)
		if err != nil {
			writeDBWriteError(w, err, "the review list")
			return
		}
		writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": fmt.Sprintf("%d NPC(s) taken off the attitude review list; no attitude changed.", n)})
		return
	}
	att := strings.ToLower(strings.TrimSpace(req.Attitude))
	if (req.TargetID == 0 && strings.TrimSpace(req.NPC) == "") || (att != "friendly" && att != "indifferent" && att != "hostile" && att != "clear") {
		dmBadRequest(w, "target_and_attitude_required", "Send target_id (a combatant) or npc (an NPC's id or name), and attitude: friendly, indifferent, hostile or clear.")
		return
	}
	t, err := resolveAttitudeTarget(db, lobby, req.TargetID, req.NPC)
	var amb errAmbiguousNPC
	if errors.As(err, &amb) {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "ambiguous_npc", "message": amb.Error() + " Nothing was changed.", "npc_ids": amb.IDs})
		return
	}
	if answerDBFailure(w, err, "the creature") {
		return
	}
	if toward := strings.TrimSpace(req.Toward); toward != "" { // one character of this campaign (campaignCreature: the shared lookup)
		c, found := campaignCreature(lobby, toward)
		if !found || c.Kind != creatureCharacter {
			dmBadRequest(w, "toward_not_a_character", fmt.Sprintf("toward %q is not a character of this campaign: send a character's id or name, or leave toward out for the attitude toward everyone. Nothing was changed.", toward))
			return
		}
		t.Toward, t.TowardName = c.ID, c.Name
	}
	if err := setAttitude(db, lobby, t, att); err != nil {
		writeDBWriteError(w, err, "the attitude")
		return
	}
	result := fmt.Sprintf("%s is %s toward the party.", t.Name, titleCase(att))
	switch {
	case att == "clear" && t.Toward != 0:
		result = fmt.Sprintf("%s's attitude toward %s is no longer recorded: %s's own attitude applies to them again.", t.Name, t.TowardName, t.Name)
	case att == "clear":
		result = fmt.Sprintf("%s's attitude is no longer recorded (unknown; a creature in a fight with none recorded is an enemy). Its attitudes toward single characters stay.", t.Name)
	case t.Toward != 0:
		result = fmt.Sprintf("%s is %s toward %s (toward everyone else, its own attitude applies).", t.Name, titleCase(att), t.TowardName)
	}
	reply := map[string]interface{}{"success": true, "result": result}
	if att != "clear" { // the Influence checks waiting on this creature are rolled now, for their players (influence_2024.go)
		rolled, err := rollWaitingInfluences(lobby, req.TargetID, t, att, req.DC)
		if err != nil {
			log.Printf("ERROR influence rolls (campaign %d): %v", lobby, err)
			handledDBError(err)
		}
		if len(rolled) > 0 {
			reply["influence_rolls"] = rolled
			reply["result"] = result + fmt.Sprintf(" The server rolled %d Influence check(s) waiting on %s: narrate the response from the outcome.", len(rolled), t.Name)
		}
	}
	// the attitude is not written to the campaign feed: players learn it from how the creature acts and from their Influence result
	writeJSONStatus(w, 200, reply)
}

// attitudeList: the GM's list: each creature's attitude (an NPC's by its name now; "unknown" when it has one only toward single
// characters) and under toward its attitudes toward single characters of the campaign, the campaign's NPCs with no attitude of their
// own, and the review list.
func attitudeList(lobby int) (list []map[string]interface{}, unknown []map[string]string, review []map[string]string, err error) {
	rows, err := db.Query(`SELECT a.target_key, COALESCE(n.name, a.name), a.attitude, COALESCE(n.id, ''), a.character_id, COALESCE(c.name, '')
		FROM attitudes a
		LEFT JOIN campaign_npcs n ON n.lobby_id = a.lobby_id AND a.target_key = 'npcid:' || n.id
		LEFT JOIN characters c ON c.id = a.character_id AND c.lobby_id = a.lobby_id AND c.deleted_at IS NULL
		WHERE a.lobby_id = $1 AND (a.character_id = 0 OR c.id IS NOT NULL)
		ORDER BY a.target_key, a.character_id`, lobby)
	if err != nil {
		return nil, nil, nil, err
	}
	defer rows.Close()
	has := map[string]bool{}
	byKey := map[string]map[string]interface{}{}
	list = []map[string]interface{}{}
	for rows.Next() {
		var k, n, a, id, who string
		var toward int
		if err := rows.Scan(&k, &n, &a, &id, &toward, &who); err != nil {
			return nil, nil, nil, err
		}
		e := byKey[k]
		if e == nil {
			e = map[string]interface{}{"key": k, "name": n, "attitude": "unknown"}
			if id != "" {
				e["npc_id"] = id
			}
			byKey[k] = e
			list = append(list, e)
		}
		if toward == 0 {
			e["attitude"] = a
			if id != "" {
				has[id] = true
			}
			continue
		}
		ts, _ := e["toward"].([]map[string]interface{})
		e["toward"] = append(ts, map[string]interface{}{"character_id": toward, "character": who, "attitude": a})
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	sort.Slice(list, func(i, j int) bool { return fmt.Sprint(list[i]["name"]) < fmt.Sprint(list[j]["name"]) })
	npcs, err := campaignNPCs(db, lobby, false)
	if err != nil {
		return nil, nil, nil, err
	}
	unknown = []map[string]string{}
	for _, n := range npcs {
		if !has[n.ID] {
			unknown = append(unknown, map[string]string{"npc_id": n.ID, "name": n.Name, "state": n.State})
		}
	}
	due, err := attitudeReviewDue(db, lobby)
	if err != nil {
		return nil, nil, nil, err
	}
	review = []map[string]string{}
	for _, n := range due {
		review = append(review, map[string]string{"npc_id": n.ID, "name": n.Name, "disposition_written": n.Disposition,
			"how": fmt.Sprintf(`POST /api/campaigns/%d/gm/attitude {"npc": %q, "attitude": "friendly", "indifferent", "hostile" or "clear"}`, lobby, n.ID)})
	}
	return list, unknown, review, nil
}
