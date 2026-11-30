package main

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
		if sp, known := srdSpellsMemory[normalizeSpellSlug(r.Source)]; known && !sp.Concentration { // a spell that needs none never ends with it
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
