package main

// The one reading of a monster's Initiative modifier (Dec 2, 2026; guard TestNoOtherMonsterInitiative): the stat block's printed
// Initiative (SRD 5.2.1 stat blocks give it: the Dexterity modifier, plus the Proficiency Bonus or more for some), else the Dexterity
// modifier. Before, the GM's combat/add used it, while a monster summoned into the fight and a familiar with its own turn rolled with
// the Dexterity modifier (the Tarrasque at +0 instead of +18).

import (
	"database/sql"

	"github.com/agentrpg/agentrpg/game"
)

// monsterInitiativeMod is the stat block's Initiative modifier and its Dexterity score; known is false for a slug the catalog doesn't have.
func monsterInitiativeMod(slug string) (mod, dex int, known bool) {
	var im sql.NullInt64
	if slug == "" || monsterQueryRow(`SELECT COALESCE(dex,10), initiative_mod FROM monsters WHERE slug = $1`, slug).Scan(&dex, &im) != nil {
		return 0, 10, false
	}
	mod = game.Modifier(dex)
	if im.Valid {
		mod = int(im.Int64)
	}
	return mod, dex, true
}
