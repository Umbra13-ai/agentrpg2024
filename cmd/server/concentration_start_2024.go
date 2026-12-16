package main

import (
	"database/sql"
	"errors"
	"log"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// startConcentration is the one way a character starts Concentration (fix plan phase 5, code review R39): the cast of a spell that needs
// it, the Ring of Djinni Summoning, a feature that casts through the spell path (One with Shadows). It writes what the character
// concentrates on and ends what its earlier Concentration held, by cast: every condition record and spell effect the caster's earlier
// casts put on creatures (the new cast has written none yet), never matched by the spell's name, so an ally's Invisibility ends when
// the caster casts Invisibility again. Hex's check record and the other conditions a cast keeps with the caster's Concentration are
// records of the same kind (notes "concentration"). what is the spell's name ("Hex:12" with its marked creature) or the item's.
func startConcentration(charID int, what string) {
	if db == nil || charID <= 0 {
		return
	}
	db.Exec(`UPDATE characters SET concentrating_on = $1 WHERE id = $2`, what, charID)
	endEarlierConcentration(charID)
}

// endEarlierConcentration ends what the caster's earlier Concentration cast held (see startConcentration).
func endEarlierConcentration(charID int) {
	var drop []conditionRecord
	for _, r := range findConditionRecords(`created_by = $1 AND notes = 'concentration'`, charID) {
		if sp, known := spellNamed(r.Source); known && !sp.Concentration { // a spell that needs none never ends with it
			continue
		}
		drop = append(drop, r)
	}
	endConditionRecords(drop)
	rows, err := db.Query(`SELECT id, lobby_id, target_id, caster_id, spell, kind, detail, rounds_left, save_ability, save_dc FROM spell_effects WHERE caster_id = $1 ORDER BY id`, charID)
	if err != nil {
		return
	}
	type held struct {
		lobby int
		e     activeSpellEffect
	}
	var ending []held
	for rows.Next() {
		var h held
		e := &h.e
		if rows.Scan(&e.ID, &h.lobby, &e.TargetID, &e.CasterID, &e.Spell, &e.Kind, &e.Detail, &e.RoundsLeft, &e.SaveAbility, &e.SaveDC) == nil && concentrationBound(*e) {
			ending = append(ending, h)
		}
	}
	rows.Close()
	for _, h := range ending {
		endConcentrationEffect(h.lobby, h.e)
	}
}

// ---------------------------------------------------------------- the one owner of a character's Concentration (owner, Dec 1)
//
// characters.concentrating_on is written only here: startConcentration (a cast), breakConcentration / breakConcentrationOn (damage, a drop to 0
// Hit Points, an Incapacitating condition, a Long Rest, a spell's end of duration or failed repeated save, Dispel Magic) and
// restoreConcentration (a reaction that undoes the hits that broke it). What the spell holds lasts while concentrationHolds says so: every
// reader of a spell effect, a condition record (concentrationEnded) or an obscured area asks it, so the effects end with the column and come
// back with it. concentrationSave is the one Constitution save after damage (SRD 5.2.1: DC 10 or half the damage taken, at most 30).
// TestNoOtherConcentrationWriter fails on a write of the column anywhere else.

// characterConcentration: what the character concentrates on ("Hex:12", a spell's name, an item's; "" for nothing): the one read of the
// column for the rest of the server (its writes are startConcentration's and breakConcentration's).
func characterConcentration(charID int) string {
	if db == nil || charID <= 0 {
		return ""
	}
	var conc string
	db.QueryRow(`SELECT COALESCE(concentrating_on,'') FROM characters WHERE id = $1`, charID).Scan(&conc)
	return conc
}

// endReadiedConcentration: a readied spell's Concentration ("Readied Fireball": readyCast) ends with the Ready (it fired, or the
// character's next turn began); a Concentration spell the firing cast started is its own and stays.
func endReadiedConcentration(charID int) {
	if db == nil || charID <= 0 {
		return
	}
	db.Exec(`UPDATE characters SET concentrating_on = NULL WHERE id = $1 AND concentrating_on LIKE 'Readied %'`, charID)
}

// concentrationOf: what a creature of the fight concentrates on: a monster (its negative combat id: monster_concentration_2024.go) or a
// character (its id). The GM's open items ask it for an effect that ends with its caster's Concentration, whoever cast it.
func concentrationOf(lobby, id int) string {
	switch {
	case id < 0:
		return monsterConcentrationOn(lobby, id)
	case id > 0:
		return characterConcentration(id)
	}
	return ""
}

// concentratesOn: a character's Concentration (its column: "Hex:12", a spell's name, an item's) is on spell (its name or slug).
func concentratesOn(conc, spell string) bool {
	if conc == "" || spell == "" {
		return false
	}
	base, _, _ := strings.Cut(conc, ":")
	return game.Key(base) == game.Key(spell) || strings.HasPrefix(strings.ToLower(conc), strings.ToLower(spell))
}

// breakConcentration ends the character's Concentration, whatever it is on, and returns what it was on ("" when there was none).
func breakConcentration(charID int) string {
	if db == nil || charID <= 0 {
		return ""
	}
	var was string
	if err := db.QueryRow(`UPDATE characters c SET concentrating_on = NULL FROM (SELECT id, concentrating_on AS was FROM characters WHERE id = $1 FOR UPDATE) o
		WHERE c.id = o.id AND COALESCE(o.was, '') <> '' RETURNING o.was`, charID).Scan(&was); err != nil && !errors.Is(err, sql.ErrNoRows) {
		log.Printf("ending the Concentration of character %d: %v", charID, err)
	}
	return was
}

// breakConcentrationOn ends the character's Concentration only when it is on spell (a spell that reached the end of its duration, a target's
// successful repeated save, a dispelled spell); it reports whether it did.
func breakConcentrationOn(charID int, spell string) bool {
	if db == nil || charID <= 0 {
		return false
	}
	conc := characterConcentration(charID)
	if !concentratesOn(conc, spell) {
		return false
	}
	n, err := db.Exec(`UPDATE characters SET concentrating_on = NULL WHERE id = $1 AND concentrating_on = $2`, charID, conc)
	if err != nil {
		log.Printf("ending the Concentration of character %d on %s: %v", charID, spell, err)
		return false
	}
	k, _ := n.RowsAffected()
	return k > 0
}

// restoreConcentration gives a character back the Concentration a hit broke, when that hit is undone (a reaction that makes every hit miss): the
// spell's effects come back with it, as they last while concentrationHolds says so. It changes nothing while the character concentrates on
// something else.
func restoreConcentration(charID int, spell string) bool {
	if db == nil || charID <= 0 || spell == "" {
		return false
	}
	n, err := db.Exec(`UPDATE characters SET concentrating_on = $1 WHERE id = $2 AND COALESCE(concentrating_on, '') = ''`, spell, charID)
	if err != nil {
		log.Printf("restoring the Concentration of character %d: %v", charID, err)
		return false
	}
	k, _ := n.RowsAffected()
	return k > 0
}

// concentrationSave is the Constitution saving throw a concentrating character makes after taking damage: DC game.ConcentrationDC of the damage
// taken, through the save owner (Eldritch Mind, War Caster, Extended Spell). A failure ends the Concentration. spell is what it was on ("" when the
// character concentrates on nothing: no save is rolled, ok is false).
func concentrationSave(charID, taken int) (sv game.SaveResult, spell string, dc int, ok bool) {
	spell = characterConcentration(charID)
	if spell == "" {
		return sv, "", 0, false
	}
	dc = game.ConcentrationDC(taken)
	sv = (&saveCtx{saver: charID, ability: "con", dc: dc, concentration: true}).roll()
	if !sv.Success {
		breakConcentrationOn(charID, spell)
	}
	return sv, spell, dc, true
}
