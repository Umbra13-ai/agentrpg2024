package main

// An Influence check waits on the GM's ruling (owner, Dec 13 2026: "we only need to let the GM know an influence action was triggered.
// Once the GM returns the attitude towards the player, have the server roll the check for the player"). Before, the server rolled two
// d20s when the attitude was unknown and showed the total for each attitude, so the story showed three loose rolls before the GM had
// decided anything.
//
//   - An Influence on a creature whose attitude the GM has recorded (attitudes_2024.go) is rolled at once with the dice that attitude
//     gives (resolveCheckAction). Otherwise nothing is rolled: the action is recorded with no result, it waits here (influence_waiting),
//     and the GM's open item for it (npc_questions_2024.go) says which attitude request to send.
//   - The GM sets the creature's attitude (POST /api/campaigns/{id}/gm/attitude): every Influence waiting on that creature is claimed and rolled then,
//     one d20 if it is Indifferent, two with Advantage if Friendly or Disadvantage if Hostile (SRD 5.2.1 Influence, Attitudes), and
//     compared with DC 15 or the creature's Intelligence score, whichever is higher (or the DC the GM sends). The roll is the player's,
//     recorded like a check the GM calls for (influence_check, gmCalledRollTypes), so the story shows the dice that counted and the
//     outcome, never the DC; the GM's reply carries each total to narrate from.
//   - A GM who answers the Influence's question in a narration before ruling has decided without the roll: the wait ends unrolled.

import (
	"errors"
	"fmt"
	"strings"
)

// influenceRolled: an Influence check rolled with a known attitude, and the words of its bonus.
type influenceRolled struct {
	res                checkResult
	ab, guideNote      string
	mod, prof, guide   int
	skill, ability     string
	profNote, attitude string
}

// rollInfluence is the one roll of an Influence check (now, or when the GM rules): the attitude gives Advantage (friendly) or
// Disadvantage (hostile) through the check's owner (checkCtx), with Guidance on the skill.
func rollInfluence(charID int, c skillChoice, mod, prof int, reliable bool, att string) influenceRolled {
	guide, guideNote := guidanceBonus(lobbyOfChar(charID), charID, c.skill)
	res := checkCtx{who: charID, ability: c.ability, skill: c.skill, attitude: att}.rollWith(checkAfter{Bonus: mod + prof + guide, Reliable: reliable})
	return influenceRolled{res: res, ab: strings.ToUpper(c.ability), guideNote: guideNote, mod: mod, prof: prof, guide: guide,
		skill: c.skill, ability: c.ability, attitude: att}
}

// parts: the roll and its bonus in words ("d20(1,6→6) + 3 CHA + 4 prof").
func (r influenceRolled) parts() string {
	g := ""
	if r.guide != 0 {
		g = fmt.Sprintf(" + %d Guidance", r.guide)
	}
	return fmt.Sprintf("%s%s + %d %s + %d prof%s", r.res.dice(), r.guideNote, r.mod, r.ab, r.prof, g)
}

// waitForAttitude records an Influence that rolled nothing because the creature's attitude is unknown (targetID: a combatant's id, or 0
// for a named NPC). It answers the note the GM's open item carries.
func waitForAttitude(lobby, charID, targetID int, name, description, skill string) string {
	if targetID == 0 && strings.TrimSpace(name) == "" {
		return ""
	}
	key := "npc:" + strings.ToLower(strings.TrimSpace(name)) // a name two NPCs share waits by the name: the GM's ruling by either NPC's id rolls it
	if t, err := resolveAttitudeTarget(db, lobby, targetID, name); err == nil {
		key = t.Key
	} else if !errors.As(err, new(errAmbiguousNPC)) {
		handledDBError(err)
		return ""
	}
	if _, err := db.Exec(`INSERT INTO influence_waiting (lobby_id, character_id, creature_key, creature_name, description, skill)
		VALUES ($1, $2, $3, $4, $5, $6)`, lobby, charID, key, name, description, skill); err != nil {
		handledDBError(err)
		return ""
	}
	who := fmt.Sprintf(`"npc": %q`, name)
	if targetID != 0 {
		who = fmt.Sprintf(`"target_id": %d`, targetID)
	}
	return fmt.Sprintf(`This is an Influence check waiting on %s's attitude: send POST /api/campaigns/%d/gm/attitude {%s, "attitude": "friendly", "indifferent" or "hostile"} `+
		`(and "dc" if it isn't 15 or the creature's Intelligence score), and the server rolls the check for the player and tells you the total and the outcome; then narrate the response. `, name, lobby, who)
}

// influenceRollResult: one waiting Influence, rolled when the GM set the attitude (the GM's reply).
type influenceRollResult struct {
	CharacterID int    `json:"character_id"`
	Character   string `json:"character"`
	Creature    string `json:"creature"`
	Attitude    string `json:"attitude"`
	Total       int    `json:"total"`
	DC          int    `json:"dc"`
	Outcome     string `json:"outcome"`
	Result      string `json:"result"`
}

// influenceDC: the DC of an Influence check on a hesitant creature, DC 15 or its Intelligence score, whichever is higher (SRD 5.2.1
// Influence); the GM's own DC when it sends one. A named NPC has no stat block here: 15.
func influenceDC(lobby, targetID, gmDC int) int {
	if gmDC > 0 {
		return gmDC
	}
	if targetID < 0 {
		return max(15, creatureAbilityScore(lobby, targetID, "int"))
	}
	return 15
}

// rollWaitingInfluences rolls every Influence waiting on the creature the GM just gave an attitude, each claimed once (a second
// ruling, sent at the same time, finds none left). It records each roll as the player's check and answers them for the GM's reply; a
// roll that couldn't be recorded is waiting again, with the ones after it, for the GM's next ruling.
// t is the creature (resolveAttitudeTarget); a campaign NPC's ruling also rolls what waits on its name (sent before its record, or
// by a name two NPCs share). targetID: the creature of the fight, for its Intelligence score (influenceDC). An attitude toward one
// character (t.Toward) rolls that character's only; the creature's own rolls those of the characters it has no attitude toward.
func rollWaitingInfluences(lobby, targetID int, t attitudeTarget, att string, gmDC int) ([]influenceRollResult, error) {
	rows, err := db.Query(`UPDATE influence_waiting w SET settled_at = NOW(), settled_how = 'rolled'
		WHERE w.lobby_id = $1 AND w.settled_at IS NULL AND (w.creature_key = $2 OR ($3 <> '' AND w.creature_key = 'npc:' || lower(btrim($4))))
		AND CASE WHEN $5 > 0 THEN w.character_id = $5
			ELSE NOT EXISTS (SELECT 1 FROM attitudes x WHERE x.lobby_id = w.lobby_id AND x.target_key = $2 AND x.character_id = w.character_id) END
		RETURNING w.id, w.character_id, w.creature_name, w.description, w.skill`, lobby, t.Key, t.NPCID, t.Name, t.Toward)
	if err != nil {
		return nil, err
	}
	type waiting struct {
		id, char         int
		name, desc, word string
	}
	var claimed []waiting
	for rows.Next() {
		var w waiting
		if err := rows.Scan(&w.id, &w.char, &w.name, &w.desc, &w.word); err != nil {
			rows.Close()
			return nil, err
		}
		claimed = append(claimed, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []influenceRollResult
	for i, w := range claimed {
		r, err := rollClaimedInfluence(lobby, targetID, w.char, w.name, w.desc, w.word, att, gmDC)
		if err != nil {
			for _, back := range claimed[i:] {
				db.Exec(`UPDATE influence_waiting SET settled_at = NULL, settled_how = NULL WHERE id = $1`, back.id)
			}
			return out, err
		}
		out = append(out, r)
	}
	return out, nil
}

// rollClaimedInfluence rolls one claimed Influence with the character as it is now, and records it as the player's check.
func rollClaimedInfluence(lobby, targetID, charID int, creature, description, named, att string, gmDC int) (influenceRollResult, error) {
	var class string
	var level, intl, wis, cha int
	var name string
	err := db.QueryRow(`SELECT name, COALESCE(class, ''), COALESCE(level, 1), COALESCE(intl, 10), COALESCE(wis, 10), COALESCE(cha, 10)
		FROM characters WHERE id = $1`, charID).Scan(&name, &class, &level, &intl, &wis, &cha)
	if err != nil {
		return influenceRollResult{}, err
	}
	c, _, refusal := checkSkillFor("influence", description, named)
	if refusal != "" { // the skill was checked when the action was sent; a skill since unknown falls back to the action's default
		c, _, _ = checkSkillFor("influence", description, "")
	}
	scores := map[string]int{"int": intl, "wis": wis, "cha": cha}
	mod, prof, profNote, reliable := checkBonus(charID, class, level, c.skill, scores[c.ability])
	r := rollInfluence(charID, c, mod, prof, reliable, att)
	dc := influenceDC(lobby, targetID, gmDC)
	outcome := map[bool]string{true: "SUCCESS", false: "FAILURE"}[r.res.Total >= dc]
	// the GM check's form (gm_checks.go): the story shows the dice and the outcome, and leaves the DC out (playerText)
	result := fmt.Sprintf("%s check%s: %s%+d = %d vs DC %d → %s%s", titleSkill(c.skill), profNote, r.res.dice(), mod+prof+r.guide, r.res.Total, dc, outcome, r.guideNote)
	desc := fmt.Sprintf("%s: Influence on %s, who is %s - %s check", name, creature, titleCase(att), titleSkill(c.skill))
	if err := writeAction(db, lobby, charID, "influence_check", desc, result); err != nil {
		return influenceRollResult{}, err
	}
	return influenceRollResult{CharacterID: charID, Character: name, Creature: creature, Attitude: att, Total: r.res.Total, DC: dc,
		Outcome: outcome, Result: result}, nil
}

// settleAnsweredInfluence ends the wait of the character's Influence on a creature whose question the GM answered in a narration
// without ruling its attitude: the GM decided without the roll, so none comes later.
// npc is the question's key (npcKey); a combatant's wait is found by its name.
func settleAnsweredInfluence(q execer, lobby, charID int, npc string) {
	if _, err := q.Exec(`UPDATE influence_waiting SET settled_at = NOW(), settled_how = 'answered'
		WHERE lobby_id = $1 AND character_id = $2 AND settled_at IS NULL AND (creature_key = 'npc:' || $3 OR lower(btrim(creature_name)) = $3)`,
		lobby, charID, npc); err != nil {
		handledDBError(err)
	}
}
