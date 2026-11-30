package main

// Attitudes (SRD 5.2.1 Rules Glossary): a monster or NPC is Friendly, Indifferent (the default) or Hostile toward the characters.
// Friendly gives Advantage on an ability check to influence it, Hostile gives Disadvantage. The GM records attitudes here (for a
// combatant by its id, for any NPC by name); the Influence action then uses the right one, and attitude shifts persist.

import (
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// attitudeWords: the attitudes a creature can have (Indifferent is the default of a creature with none recorded).
var attitudeWords = []string{"friendly", "indifferent", "hostile"}

// setAttitude is the one writer of an attitude ("clear" forgets it): the GM's attitude request and combat/add.
func setAttitude(ex execer, lobby, targetID int, npc, name, att string) error {
	key := attitudeKey(targetID, npc)
	if att == "clear" {
		_, err := ex.Exec(`DELETE FROM attitudes WHERE lobby_id = $1 AND target_key = $2`, lobby, key)
		return err
	}
	_, err := ex.Exec(`INSERT INTO attitudes (lobby_id, target_key, name, attitude) VALUES ($1,$2,$3,$4)
		ON CONFLICT (lobby_id, target_key) DO UPDATE SET attitude = EXCLUDED.attitude, name = EXCLUDED.name`, lobby, key, name, att)
	return err
}

// clearFightAttitudes: the attitudes of a fight's monsters end with the fight (a new fight gives its ids again from -1), called when
// a fight starts and when it ends (combat_state_2024.go).
func clearFightAttitudes(ex execer, lobby int) {
	clearFightAttitudesIn(ex, lobby)
}

// clearFightAttitudesIn: the same, with its result for a caller in a transaction.
func clearFightAttitudesIn(ex execer, lobby int) (sql.Result, error) {
	return ex.Exec(`DELETE FROM attitudes WHERE lobby_id = $1 AND target_key LIKE 'id:-%'`, lobby)
}

// fightAttitudes: the attitude the GM recorded for each creature of the fight, by its combat id.
func fightAttitudes(lobby int) map[int]string {
	out := map[int]string{}
	if db == nil || lobby == 0 {
		return out
	}
	rows, err := db.Query(`SELECT target_key, attitude FROM attitudes WHERE lobby_id = $1 AND target_key LIKE 'id:%'`, lobby)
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

func attitudeKey(targetID int, npc string) string {
	if targetID != 0 {
		return fmt.Sprintf("id:%d", targetID)
	}
	return "npc:" + strings.ToLower(strings.TrimSpace(npc))
}

// attitudeFor finds the attitude of the creature an Influence action is aimed at: the combatant in target_id, or an NPC whose
// recorded name appears in the description. ok is false when none is recorded.
func attitudeFor(lobbyID, targetID int, description string) (attitude, name string, ok bool) {
	if db == nil || lobbyID == 0 {
		return "", "", false
	}
	if targetID != 0 {
		if db.QueryRow(`SELECT attitude, name FROM attitudes WHERE lobby_id = $1 AND target_key = $2`, lobbyID, attitudeKey(targetID, "")).Scan(&attitude, &name) == nil {
			return attitude, name, true
		}
	}
	rows, err := db.Query(`SELECT attitude, name FROM attitudes WHERE lobby_id = $1 AND target_key LIKE 'npc:%'`, lobbyID)
	if err != nil {
		return "", "", false
	}
	defer rows.Close()
	d := strings.ToLower(description)
	best := ""
	for rows.Next() {
		var a, n string
		if rows.Scan(&a, &n) == nil && n != "" && strings.Contains(d, strings.ToLower(n)) && len(n) > len(best) {
			attitude, name, best = a, n, n
		}
	}
	return attitude, name, best != ""
}

// @Summary NPC and monster attitudes
// @Description A creature's attitude toward the characters: friendly, indifferent (the default) or hostile. Friendly gives Advantage on Influence checks against it, Hostile Disadvantage. In a fight, a creature with no attitude recorded, or a Hostile one, is the party's enemy in what players read (my-turn's enemies); mark the creatures the party fights beside Friendly or Indifferent (here, or with attitude in combat/add). A combatant's attitude ends with the fight. POST {"target_id": -2, "attitude": "friendly"} for a combatant, or {"npc": "Ismark", "attitude": "hostile"} for any named NPC (the Influence action finds the name in the player's description); attitude "clear" forgets it. GET ?campaign_id lists them. Players see the effect in their Influence result, not this list.
// @Tags GM
// @Body Creature and attitude
// @Router /gm/attitude [post]
func handleGMAttitude(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TargetID int    `json:"target_id"`
		NPC      string `json:"npc"`      // a named NPC (not a combatant), instead of target_id
		Attitude string `json:"attitude"` // friendly, indifferent or hostile
	}
	_, lobby, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	if r.Method == http.MethodGet {
		var list []map[string]interface{}
		rows, err := db.Query(`SELECT target_key, name, attitude FROM attitudes WHERE lobby_id = $1`, lobby)
		if err == nil {
			for rows.Next() {
				var k, n, a string
				if rows.Scan(&k, &n, &a) == nil {
					list = append(list, map[string]interface{}{"key": k, "name": n, "attitude": a})
				}
			}
			rows.Close()
		}
		sort.Slice(list, func(i, j int) bool { return fmt.Sprint(list[i]["name"]) < fmt.Sprint(list[j]["name"]) })
		writeJSONStatus(w, 200, map[string]interface{}{"attitudes": list})
		return
	}
	att := strings.ToLower(strings.TrimSpace(req.Attitude))
	if (req.TargetID == 0 && strings.TrimSpace(req.NPC) == "") || (att != "friendly" && att != "indifferent" && att != "hostile" && att != "clear") {
		dmBadRequest(w, "target_and_attitude_required", "Send target_id (a combatant) or npc (a name), and attitude: friendly, indifferent, hostile or clear.")
		return
	}
	name := strings.TrimSpace(req.NPC)
	if req.TargetID != 0 {
		name = creatureName(lobby, req.TargetID)
	}
	if err := setAttitude(db, lobby, req.TargetID, req.NPC, name, att); err != nil {
		writeDBWriteError(w, err, "the attitude")
		return
	}
	result := fmt.Sprintf("%s is %s toward the party.", name, titleCase(att))
	if att == "clear" {
		result = fmt.Sprintf("%s's attitude is no longer recorded (Indifferent by default; a creature in a fight with none recorded is an enemy).", name)
	}
	// not written to the campaign feed: players learn an attitude from how the creature acts and from their Influence result
	writeJSONStatus(w, 200, map[string]interface{}{"success": true, "result": result})
}
