package main

// A monster's Action in its turn (owner, Nov 30: "fix it the right way even if it's more work"): a creature takes one Action a turn. A
// Multiattack is that one Action, whether the GM sends it whole or its parts one by one ("Claw", then "Claw", then "Bite"): each part is
// checked against the Multiattack's reading (readMultiattack's partsFit, monster_multiattack_form_2024.go) and counted in the turn's record
// until no reading has room for it; another entry of the stat block's Actions takes the Action whole. A second Action is refused before
// anything is rolled, unless the GM said this monster takes more (monster-features' actions: its stat block gives it more). The record is
// per monster in the fight (combat_monster_state.action_used, multi_parts), cleared at the start of its turn (resetMonsterTurnUses); a
// Reaction, a Legendary Action and an Opportunity Attack are outside the turn's Action. Changed in one locked step, given back for a
// refusal or a stop before anything was rolled (turnActionHold.release); a preview (apply_damage false) only reads it.

import (
	"database/sql"
	"fmt"
	"strings"
)

// turnActionHold: what one request took of the monster's turn Action (to give back when it ran nothing).
type turnActionHold struct {
	ID       int
	Started  bool   // it took the turn's Action
	Appended string // the Multiattack part it added ("" for none)
}

// turnHold: what one narrate request took of the monster's turn (its Action, or a Bonus Action), to give back when it ran nothing.
type turnHold struct {
	bonus  int // the monster whose Bonus Action it took
	action turnActionHold
}

// takeMonsterTurnUse is what narrate asks before it runs a monster's entry: an entry of the stat block's Actions takes the turn's Action
// (takeMonsterAction), one of its Bonus Actions the turn's Bonus Action (reserveBonusAction); a Reaction, a Legendary Action or a name the stat
// block doesn't hold takes neither.
func takeMonsterTurnUse(lobbyID int, monster, action string, apply bool) (turnHold, string) {
	id := aliveMonsterID(lobbyID, monster)
	if id == 0 {
		return turnHold{}, ""
	}
	_, meta, ok := monsterCombatant(lobbyID, id)
	if !ok || meta == nil {
		return turnHold{}, ""
	}
	_, kind, found := findMonsterEntry(meta, action)
	switch {
	case !found:
		return turnHold{}, ""
	case kind == "action":
		h, why := takeMonsterAction(lobbyID, id, meta, action, apply)
		return turnHold{action: h}, why
	case kind != "bonus action":
		return turnHold{}, ""
	case !apply: // a preview only reads it
		return turnHold{}, bonusActionRefusal(lobbyID, id)
	case !reserveBonusAction(lobbyID, id):
		return turnHold{}, bonusActionRefusal(lobbyID, id)
	}
	return turnHold{bonus: id}, ""
}

// release gives back what the request took (it ran nothing).
func (h turnHold) release(lobbyID int) {
	if h.bonus != 0 {
		releaseBonusAction(lobbyID, h.bonus)
	}
	h.action.release(lobbyID)
}

// monsterActionRows: a stat block's Actions as the Multiattack reader reads them.
func monsterActionRows(meta *monsterMeta) ([]monsterActionRow, string) {
	var rows []monsterActionRow
	multi := ""
	for _, e := range meta.Actions {
		rows = append(rows, entryActionRow(e))
		if strings.EqualFold(stripUsage(e.Name), "Multiattack") {
			multi = e.Text
		}
	}
	return rows, multi
}

func splitMade(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return strings.Split(s, "|")
}

// takeMonsterAction is what narrate asks before it runs an entry of the monster's Actions: the turn's Action is taken (or a part of the
// Multiattack in progress is added), or the refusal given.
func takeMonsterAction(lobbyID, id int, meta *monsterMeta, entry string, apply bool) (turnActionHold, string) {
	rows, multi := monsterActionRows(meta)
	name := strings.ToLower(stripUsage(entry))
	var f maForm
	part := false
	if multi != "" && name != "multiattack" {
		f = readMultiattack(multi, rows)
		a, s, u, unknown := f.splitParts([]string{name}, rows)
		part = unknown == "" && f.partsFit(a, s, u, false) == ""
	}
	fits := func(made []string) bool {
		a, s, u, unknown := f.splitParts(made, rows)
		return unknown == "" && f.partsFit(a, s, u, false) == ""
	}
	hold := turnActionHold{ID: id}
	refused, refusedPart := false, []string(nil)
	allowedNow := 1
	err := inTx(func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO combat_monster_state (lobby_id, monster_id) VALUES ($1, $2) ON CONFLICT (lobby_id, monster_id) DO NOTHING`, lobbyID, id); err != nil {
			return err
		}
		var used, allowed int
		var parts string
		if err := tx.QueryRow(`SELECT action_used, GREATEST(action_allowed, 1), multi_parts FROM combat_monster_state WHERE lobby_id = $1 AND monster_id = $2 FOR UPDATE`,
			lobbyID, id).Scan(&used, &allowed, &parts); err != nil {
			return err
		}
		made := splitMade(parts)
		switch {
		case part && len(made) > 0 && fits(append(append([]string{}, made...), name)):
			made, hold.Appended = append(made, name), name
		case used < allowed:
			used, hold.Started = used+1, true
			made = nil
			if part {
				made, hold.Appended = []string{name}, name
			}
		default:
			refused, refusedPart, allowedNow = true, made, allowed
			return nil
		}
		if !apply {
			return nil
		}
		_, err := tx.Exec(`UPDATE combat_monster_state SET action_used = $3, multi_parts = $4 WHERE lobby_id = $1 AND monster_id = $2`,
			lobbyID, id, used, strings.Join(made, "|"))
		return err
	})
	if err != nil {
		return turnActionHold{}, "" // the record couldn't be read: the database guard answers the request (guardDB)
	}
	if refused { // worded outside the transaction: its reads are the database's, not the locked row's
		return turnActionHold{}, monsterActionRefusal(lobbyID, id, refusedPart, part, allowedNow)
	}
	if !apply {
		return turnActionHold{}, ""
	}
	return hold, ""
}

// monsterActionRefusal: why the monster can take no more of its Action this turn.
func monsterActionRefusal(lobbyID, id int, made []string, part bool, allowed int) string {
	name := creatureName(lobbyID, id)
	how := fmt.Sprintf("[GM: a creature takes one Action a turn. A Multiattack is that one Action, sent whole or as its attacks one by one; its next turn gives it back. If its stat block gives it more Actions, POST /api/campaigns/{id}/gm/monster-features {\"combatant_id\": %d, \"actions\": 2}.]", id)
	switch {
	case len(made) > 0 && part:
		return fmt.Sprintf("%s's Multiattack has no room for that this turn (it has made %s of it). Nothing was rolled. %s", name, titleCaseList(made), how)
	case allowed > 1:
		return fmt.Sprintf("%s has already taken its %d Actions this turn. Nothing was rolled. %s", name, allowed, how)
	}
	return fmt.Sprintf("%s has already taken its Action this turn. Nothing was rolled. %s", name, how)
}

func titleCaseList(names []string) string {
	out := make([]string, len(names))
	for k, n := range names {
		out[k] = titleCase(n)
	}
	return strings.Join(out, ", ")
}

// release gives back what the request took (it ran nothing).
func (h turnActionHold) release(lobbyID int) {
	if h.ID == 0 || (!h.Started && h.Appended == "") {
		return
	}
	inTx(func(tx *sql.Tx) error {
		var used int
		var parts string
		if err := tx.QueryRow(`SELECT action_used, multi_parts FROM combat_monster_state WHERE lobby_id = $1 AND monster_id = $2 FOR UPDATE`, lobbyID, h.ID).Scan(&used, &parts); err != nil {
			return err
		}
		made := splitMade(parts)
		if h.Appended != "" {
			for k := len(made) - 1; k >= 0; k-- {
				if made[k] == h.Appended {
					made = append(made[:k], made[k+1:]...)
					break
				}
			}
		}
		if h.Started {
			used, made = max(used-1, 0), nil
		}
		_, err := tx.Exec(`UPDATE combat_monster_state SET action_used = $3, multi_parts = $4 WHERE lobby_id = $1 AND monster_id = $2`, lobbyID, h.ID, used, strings.Join(made, "|"))
		return err
	})
}

// setActionsAllowed: the GM says how many Actions this monster takes in a turn (its stat block gives it more than one).
func setActionsAllowed(lobbyID, id, n int) error {
	_, err := db.Exec(`INSERT INTO combat_monster_state (lobby_id, monster_id, action_allowed) VALUES ($1, $2, $3)
		ON CONFLICT (lobby_id, monster_id) DO UPDATE SET action_allowed = EXCLUDED.action_allowed`, lobbyID, id, n)
	return err
}

// monsterActionsView: the GM's view of the monster's Action this turn.
func monsterActionsView(lobbyID, id int) map[string]interface{} {
	var used, allowed int
	var parts string
	db.QueryRow(`SELECT action_used, GREATEST(action_allowed, 1), multi_parts FROM combat_monster_state WHERE lobby_id = $1 AND monster_id = $2`, lobbyID, id).Scan(&used, &allowed, &parts)
	if allowed < 1 {
		allowed = 1
	}
	out := map[string]interface{}{"allowed_per_turn": allowed, "taken_this_turn": used}
	if made := splitMade(parts); len(made) > 0 {
		out["multiattack_parts_made"] = made
	}
	return out
}
