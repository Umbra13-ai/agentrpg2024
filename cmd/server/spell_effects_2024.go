package main

// Spells that leave a lasting effect on creatures instead of a condition (SRD 5.2.1):
//	Bless           up to three creatures (+1 per slot level above 1) add 1d4 to attack rolls and saving throws.
//	Bane            up to three creatures (+1 per slot level above 1) that fail a Charisma save subtract 1d4 from attack rolls and saves.
//	Faerie Fire     creatures in a 20-foot Cube that fail a Dexterity save are outlined: attack rolls against them have Advantage
//	                and they can't benefit from the Invisible condition.
//	Slow            up to six creatures in a 40-foot Cube that fail a Wisdom save: Speed halved, -2 to AC and Dexterity saves, no
//	                Reactions, only one attack with the Attack action; the save repeats at the end of each of their turns.
//	Shield of Faith one creature gets +2 to AC.
//	Haste           a willing creature: +2 AC, Advantage on Dexterity saves, Speed doubled, one extra action on each of its turns
//	                (Attack with one attack only, Dash, Disengage, Hide or Utilize). When the spell ends it is Incapacitated
//	                with a Speed of 0 until the end of its next turn.
//	Heroism         immune to Frightened; Temporary Hit Points equal to the caster's spellcasting modifier at the start of its turns.
//	Resistance      the chosen damage type is reduced by 1d4, once per turn.
//	Guidance        +1d4 to ability checks with the chosen skill.
//	Mage Armor      a creature wearing no armor: base AC 13 + its Dexterity modifier for 8 hours (mage_armor_2024.go).
//	Command         creatures (one, +1 per slot level above 1) that fail a Wisdom save follow the command on their next turn:
//	                Approach, Drop, Flee, Grovel (Prone, then the turn ends) or Halt. None of them leaves room to attack.
// The effects of a Concentration spell last while the caster still concentrates on it (characters.concentrating_on) and for
// at most the spell's duration in rounds, counted down at the end of the caster's turns. Monsters (negative ids) and characters
// (positive ids) use the same table.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

type activeSpellEffect struct {
	ID          int
	TargetID    int
	CasterID    int
	Spell       string
	Kind        string
	Detail      string
	RoundsLeft  int
	SaveAbility string
	SaveDC      int
}

// spellEffectLabel is what the table sees on an affected creature.
var spellEffectLabel = map[string]string{
	"bless":           "blessed",
	"bane":            "baned",
	"faerie_fire":     "outlined (Faerie Fire)",
	"slowed":          "slowed",
	"shield_of_faith": "shield of faith",
	"shield_spell":    "Shield (+5 AC)",
	"mage_armor":      "Mage Armor",
	"effect_immune":   "immune (saved against a monster's effect)",
	"commanded":       "commanded",
	"hasted":          "hasted",
	"lethargic":       "lethargic (Haste ended)",
	"heroism":         "heroism",
	"resistance":      "resistance",
	"guidance":        "guidance",
	"large_form":      "Large Form",
	"draconic_flight": "flying (Draconic Flight)",
	"stonecunning":    "tremorsense (Stonecunning)",
	"giant_strength":  "giant strength (potion)",
}

// spellEffectText is what the effect does, for the GM view.
var spellEffectText = map[string]string{
	"bless":           "Adds 1d4 to attack rolls and saving throws",
	"bane":            "Subtracts 1d4 from attack rolls and saving throws",
	"faerie_fire":     "Attack rolls against it have Advantage if the attacker can see it; it can't benefit from the Invisible condition",
	"slowed":          "Speed halved, -2 to AC and Dexterity saves, no Reactions, an action or a Bonus Action (not both), one attack with the Attack action; repeats the Wisdom save at the end of each of its turns",
	"shield_of_faith": "+2 bonus to AC",
	"shield_spell":    "+5 bonus to AC until the start of its next turn (the Shield spell)",
	"mage_armor":      "Base AC 13 + Dexterity modifier while it wears no armor (8 hours; ends if it dons armor)",
	"effect_immune":   "Immune to the named effect from this monster for the remaining duration",
	"commanded":       "Follows a one-word command on its next turn",
	"hasted":          "+2 AC, Advantage on Dexterity saves, Speed doubled, one extra action each turn (one attack, Dash, Disengage, Hide or Utilize)",
	"lethargic":       "Incapacitated with a Speed of 0 until the end of its next turn",
	"heroism":         "Immune to Frightened; Temporary Hit Points at the start of each of its turns",
	"resistance":      "Damage of the chosen type is reduced by 1d4, once per turn",
	"guidance":        "+1d4 to ability checks with the chosen skill",
	"large_form":      "Large: Advantage on Strength checks, Speed +10 feet (Goliath)",
	"draconic_flight": "Fly Speed equal to its Speed (Dragonborn)",
	"stonecunning":    "Tremorsense 60 feet while on or touching stone (Dwarf)",

	// potions
	"giant_strength":    "Strength score raised by a Potion of Giant Strength",
	"damage_resistance": "Resistance to a damage type (a potion)",
	"potion":            "A potion's effect (the GM runs it)",
}

// noConcentration are effects that outlast the spell that made them.
var noConcentration = map[string]bool{"mage_armor": true, "shield_spell": true, "defender_ac": true, "metal_shell": true, "ethereal": true, "commanded": true, "lethargic": true, "holy_nimbus": true, "large_form": true, "draconic_flight": true, "stonecunning": true}

var commandText = map[string]string{
	"approach": "moves toward the caster by the shortest and most direct route, ending its turn if it moves within 5 feet of the caster",
	"drop":     "drops whatever it is holding and then ends its turn",
	"flee":     "spends its turn moving away from the caster by the fastest available means",
	"grovel":   "has the Prone condition and then ends its turn",
	"halt":     "doesn't move and takes no action or Bonus Action",
}

// commandTextYou is the same command told to the character who obeys it.
var commandTextYou = map[string]string{
	"approach": "move toward the caster by the shortest and most direct route, ending your turn if you move within 5 feet of the caster",
	"drop":     "drop whatever you are holding and then end your turn",
	"flee":     "spend your turn moving away from the caster by the fastest available means",
	"grovel":   "have the Prone condition and then end your turn",
	"halt":     "don't move and take no action or Bonus Action",
}

// addSpellEffect puts an effect on a creature. The same spell from the same caster replaces its earlier effect on that creature.
func addSpellEffect(lobbyID, targetID, casterID int, spell, kind, detail string, rounds int, saveAbility string, saveDC int) {
	rounds = extendRounds(casterID, rounds) // Extended Spell (F194)
	if db == nil || lobbyID == 0 {
		return
	}
	db.Exec(`DELETE FROM spell_effects WHERE lobby_id = $1 AND target_id = $2 AND caster_id = $3 AND kind = $4`, lobbyID, targetID, casterID, kind)
	db.Exec(`INSERT INTO spell_effects (lobby_id, target_id, caster_id, spell, kind, detail, rounds_left, save_ability, save_dc)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, lobbyID, targetID, casterID, spell, kind, detail, rounds, saveAbility, saveDC)
}

// A successful save grants immunity to a particular action from a particular
// source. Keep distinct actions independent even when they share a source.
func storeEffectImmunity(lobby, target, source int, entry string, rounds int) error {
	const kind = "effect_immune"
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM spell_effects
		WHERE lobby_id=$1 AND target_id=$2 AND caster_id=$3 AND kind=$4 AND lower(detail)=lower($5)`,
		lobby, target, source, kind, entry); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO spell_effects
		(lobby_id, target_id, caster_id, spell, kind, detail, rounds_left, save_ability, save_dc)
		VALUES ($1,$2,$3,$4,$5,$4,$6,'',0)`, lobby, target, source, entry, kind, rounds); err != nil {
		return err
	}
	return tx.Commit()
}

func clearSpellEffectsIn(ex execer, lobbyID int) error {
	// the monsters are gone and turn-bound effects are over; a character's spell keeps its remaining time (6 seconds a round)
	_, err := ex.Exec(`DELETE FROM spell_effects WHERE lobby_id = $1 AND (target_id < 0 OR caster_id < 0 OR kind IN ('commanded','lethargic'))`, lobbyID)
	return err
}

// concentrationHolds: the caster still concentrates on the spell (monsters' spells are kept until the GM or the duration ends them).
func concentrationHolds(casterID int, spell string) bool {
	if casterID <= 0 {
		return true
	}
	if sp, ok := spellNamed(spell); ok && !sp.Concentration { // a spell without Concentration never ends with it (Goodberry, Darkvision ...)
		return true
	}
	return concentratesOn(characterConcentration(casterID), spell)
}

// concentrationBound: the effect lasts only while its caster concentrates on it (potions, the GM's grants, an item's effect and the spells
// that need no Concentration do not).
func concentrationBound(e activeSpellEffect) bool {
	if noConcentration[e.Kind] || itemEffectSource(e.Spell) || gmGrantedEffect(e.Spell) {
		return false
	}
	sp, ok := spellNamed(e.Spell)
	return !ok || sp.Concentration
}

// endConcentrationEffect ends one effect whose caster's Concentration is over (the spell effect end owner, endSpellEffects).
func endConcentrationEffect(lobbyID int, e activeSpellEffect) {
	endSpellEffects(lobbyID, 0, `id = $1`, e.ID)
}

// endedSpellEffect is a spell effect row that has just ended.
type endedSpellEffect struct {
	Spell, Kind, Detail string
	Target, Caster      int
}

// endSpellEffects deletes the spell effect rows `where` matches and runs each one's end (spellEffectEnds): the one way a spell effect
// ends, whatever ended it (Concentration, its duration, a repeated save, Dispel Magic, the GM). endingNow: the creature whose turn is
// ending now, if any (Haste's lethargy then lasts through its next turn). Before Dec 2 each of those five paths ran its own subset: the
// GM's removal of Aid left the raised maximum, a duration's end never reverted a Polymorph, Dispel Magic skipped Haste's lethargy.
func endSpellEffects(lobbyID, endingNow int, where string, args ...interface{}) []endedSpellEffect {
	rows, err := db.Query(`DELETE FROM spell_effects WHERE `+where+` RETURNING spell, kind, detail, target_id, caster_id`, args...)
	if err != nil {
		log.Printf("spell effects: couldn't end (%s): %v", where, err)
		return nil
	}
	var out []endedSpellEffect
	for rows.Next() {
		var e endedSpellEffect
		if rows.Scan(&e.Spell, &e.Kind, &e.Detail, &e.Target, &e.Caster) == nil {
			out = append(out, e)
		}
	}
	rows.Close()
	for _, e := range out {
		spellEffectEnds(lobbyID, e, endingNow)
	}
	return out
}

// spellEffectEnds: what the end of one spell effect does. Aid's and Heroes' Feast's maximum, Barkskin's, Warding Bond's and Mage Armor's
// AC, Giant Strength's score (endItemEffect); Polymorph, Fly, Enlarge/Reduce and the like (moreSpellEnds, told in the feed); Haste's
// lethargy (not the Potion of Speed's).
func spellEffectEnds(lobbyID int, e endedSpellEffect, endingNow int) {
	endItemEffect(e.Kind, e.Target, e.Detail)
	if n := moreSpellEnds(e.Kind, e.Target, e.Detail); n != "" {
		writeAction(db, lobbyID, maxInt(e.Target, 0), "spell_effect", n, "")
	}
	if e.Kind == "hasted" && e.Spell != "Potion of Speed" {
		hasteEnds(lobbyID, e.Target, endingNow)
	}
	if castInvisibleKinds[e.Kind] { // Invisibility's two records end together: the Invisible condition the spell gave (before Dec 2 the GM's removal left it)
		spell := strings.TrimSuffix(strings.TrimSuffix(e.Spell, " (GM)"), " (gm)")
		removeConditionsWhere(lobbyID, e.Target, func(r conditionRecord) bool {
			return r.Condition == "invisible" && strings.EqualFold(r.Source, spell)
		})
	}
}

// spellEffectsOn lists the effects on a creature that still hold; effects whose caster lost Concentration are removed.
func spellEffectsOn(lobbyID, targetID int) []activeSpellEffect {
	if db == nil || lobbyID == 0 {
		return nil
	}
	rows, err := db.Query(`SELECT id, target_id, caster_id, spell, kind, detail, rounds_left, save_ability, save_dc
		FROM spell_effects WHERE lobby_id = $1 AND target_id = $2 ORDER BY id`, lobbyID, targetID)
	if err != nil {
		return nil
	}
	var all []activeSpellEffect
	for rows.Next() {
		var e activeSpellEffect
		if rows.Scan(&e.ID, &e.TargetID, &e.CasterID, &e.Spell, &e.Kind, &e.Detail, &e.RoundsLeft, &e.SaveAbility, &e.SaveDC) == nil {
			all = append(all, e)
		}
	}
	rows.Close()
	var out []activeSpellEffect
	for _, e := range all {
		if concentrationBound(e) && !concentrationHolds(e.CasterID, e.Spell) {
			endConcentrationEffect(lobbyID, e)
			continue
		}
		out = append(out, e)
	}
	return out
}

func hasSpellEffect(lobbyID, targetID int, kind string) bool {
	for _, e := range spellEffectsOn(lobbyID, targetID) {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

// spellEffectNames are the effect labels everyone can see on a creature.
func spellEffectNames(lobbyID, targetID int) []string {
	var out []string
	for _, e := range spellEffectsOn(lobbyID, targetID) {
		label := spellEffectLabel[e.Kind]
		if (e.Kind == "commanded" || e.Kind == "resistance" || e.Kind == "guidance") && e.Detail != "" {
			label = e.Kind + ": " + e.Detail
		}
		switch e.Kind {
		case "potion":
			label = e.Spell
		case "damage_resistance":
			label = "resistance to " + e.Detail + " damage (" + e.Spell + ")"
		}
		if itemEffectSource(e.Spell) && e.Kind != "potion" && e.Kind != "damage_resistance" {
			label += " (" + e.Spell + ")"
		}
		out = append(out, label)
	}
	return out
}

// spellEffectViews are the effects with their meaning and caster, for the GM.
func spellEffectViews(lobbyID, targetID int) []map[string]interface{} {
	var out []map[string]interface{}
	for _, e := range spellEffectsOn(lobbyID, targetID) {
		text := spellEffectText[e.Kind]
		if e.Kind == "commanded" {
			text = "On its next turn it " + commandText[e.Detail]
		}
		if (e.Kind == "resistance" || e.Kind == "guidance") && e.Detail != "" {
			text += ": " + e.Detail
		}
		v := map[string]interface{}{"effect": spellEffectLabel[e.Kind], "spell": e.Spell, "text": text, "caused_by": e.CasterID}
		if e.SaveAbility != "" {
			v["end_save"] = fmt.Sprintf("%s DC %d", strings.ToUpper(e.SaveAbility), e.SaveDC)
		}
		out = append(out, v)
	}
	return out
}

// spellRollAdjust is the change Bless, Bane and Slow make to a d20 roll. roll is "attack" or "save:<ability>" (str, dex ...).
func spellRollAdjust(lobbyID, id int, roll string) (int, string) {
	adj := 0
	var notes []string
	if strings.HasPrefix(roll, "save:") && deckBoon(id, "euryale") { // the Mysterious Deck's Euryale card (legendary_items_2024.go)
		adj -= 2
		notes = append(notes, "Euryale curse -2")
	}
	for _, e := range spellEffectsOn(lobbyID, id) {
		switch e.Kind {
		case "bless":
			d := game.RollDie(4)
			adj += d
			notes = append(notes, fmt.Sprintf("Bless +%d", d))
		case "bane":
			d := game.RollDie(4)
			adj -= d
			notes = append(notes, fmt.Sprintf("Bane -%d", d))
		case "slowed":
			if roll == "save:dex" {
				adj -= 2
				notes = append(notes, "Slow -2")
			}
		}
	}
	if len(notes) == 0 {
		return 0, ""
	}
	return adj, " [" + strings.Join(notes, ", ") + "]"
}

// spellACAdjust is the change to a creature's Armor Class: Slow -2, Shield of Faith +2.
func spellACAdjust(lobbyID, id int) int {
	adj := 0
	for _, e := range spellEffectsOn(lobbyID, id) {
		switch e.Kind {
		case "slowed":
			adj -= 2
		case "shield_of_faith", "hasted":
			adj += 2
		case "shield_spell": // the Shield spell, until the start of the caster's next turn (reactions_2024.go)
			adj += 5
		case "defender_ac": // Defender's bonus moved to AC, while the weapon is held (legendary_more_2024.go)
			if id > 0 {
				if m, o := equippedWeapons(id); strings.HasPrefix(strings.ToLower(m), "defender") || strings.HasPrefix(strings.ToLower(o), "defender") {
					adj += atoiSafe(e.Detail)
				}
			}
		}
	}
	adj += buffACBonus(lobbyID, id) // Warding Bond +1 (buff_spells_2024.go)
	return adj
}

// outlined: Faerie Fire is on the creature (attack rolls against it have Advantage, and Invisible does not help it).
func outlined(lobbyID, id int) bool { return hasSpellEffect(lobbyID, id, "faerie_fire") }

// withoutInvisible drops the Invisible condition from a creature's conditions while Faerie Fire outlines it.
func withoutInvisible(lobbyID, id int, conds []string) []string {
	if !outlined(lobbyID, id) {
		return conds
	}
	out := conds[:0:0]
	for _, c := range conds {
		if !strings.EqualFold(c, "invisible") {
			out = append(out, c)
		}
	}
	return out
}

// commandBlock says why a commanded creature can't attack this turn ("" when it can).
func commandBlock(lobbyID, id int, name string) string {
	for _, e := range spellEffectsOn(lobbyID, id) {
		if e.Kind == "commanded" && e.RoundsLeft == 0 { // its turn has started
			return fmt.Sprintf("%s is under a Command (%s): this turn it %s. It can't attack.", name, titleCase(e.Detail), commandText[e.Detail])
		}
	}
	return ""
}

// slowedAttackLimit: a slowed creature makes only one attack with the Attack action.
func slowedAttackLimit(lobbyID, id int) bool { return hasSpellEffect(lobbyID, id, "slowed") }

// ---- casting

var commandWordRe = regexp.MustCompile(`\b(approach|drop|flee|grovel|halt)\b`)

func spellExtraTargets(slotLevel, spellLevel, base int) int {
	if slotLevel > spellLevel {
		return base + slotLevel - spellLevel
	}
	return base
}

// hostileSpellTargets are the creatures an enemy-affecting spell is aimed at: monsters first, then characters other than the caster.
func hostileSpellTargets(charID int) []int {
	out := spellMonsterTargets(charID)
	for _, id := range spellCharacterTargets(charID) {
		if id != charID {
			out = append(out, id)
		}
	}
	return out
}

func creatureName(lobbyID, id int) string {
	if id < 0 {
		return monsterName(lobbyID, id)
	}
	if isCompanionCombatID(id) {
		if c, ok := loadCompanion(id - companionIDBase); ok {
			return companionDisplayName(c)
		}
	}
	var n string
	db.QueryRow(`SELECT name FROM characters WHERE id = $1`, id).Scan(&n)
	if n == "" {
		return "the creature"
	}
	return n
}

func joinNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// resolveEffectSpell applies Bless, Bane, Faerie Fire, Slow, Shield of Faith and Command. It returns "" for other spells.
func resolveEffectSpell(charID int, spell SRDSpell, spellKey string, slotLevel, saveDC int, description string) string {
	lobby := lobbyOfChar(charID)
	if lobby == 0 {
		return ""
	}
	if t := resolveBuffSpell(charID, lobby, spell, spellKey, slotLevel, saveDC, description); t != "" {
		return t // Aid, Barkskin, Death Ward, Foresight ... (buff_spells_2024.go, F71)
	}
	switch spellKey {
	case "shield":
		return shieldReaction(charID)
	case "mage-armor":
		return mageArmorCast(charID, lobby, spell, description)
	case "false-life":
		return falseLifeCast(charID, slotLevel) // temp_hp_2024.go (F68)
	case "spare-the-dying": // F242: the spell's text only; the creature never became Stable
		for _, id := range spellAllyTargets(charID, description) { // living_target_2024.go (the caster, when none is named: not at 0)
			if changed, err := stabilizeCharacter(id); err != nil {
				return " Spare the Dying: " + dbFailureError(err, "the target's Hit Points").Error()
			} else if changed {
				return fmt.Sprintf(" Spare the Dying: %s is Stable (no more death saves; 1 Hit Point after 1d4 hours).", creatureName(lobby, id))
			}
		}
		if spellAllyAim(charID, description).Others {
			return " Spare the Dying:" + othersNote
		}
		return " Spare the Dying: no creature at 0 Hit Points was named (target_id), so nothing happens."
	case "bless", "shield-of-faith":
		kind, rounds, limit, _, _ := lastingSpellEffect(spellKey, slotLevel)                                                                             // gmSpellKinds (monster_cast_effects_2024.go)
		ids, refusal := lastingSpellTargets(charID, lobby, spell, kind, false, func() []int { return parseTargetsFromDescription(description, charID) }) // F229
		if refusal != "" {
			return refusal
		}
		note := ""
		if len(ids) > limit {
			note = fmt.Sprintf(" (only the first %d targets: the spell affects %d at this level)", limit, limit)
			ids = ids[:limit]
		}
		db.Exec(`DELETE FROM spell_effects WHERE lobby_id = $1 AND caster_id = $2 AND kind = $3`, lobby, charID, kind) // a new casting ends the old one (F231)
		var names []string
		for _, id := range ids {
			addSpellEffect(lobby, id, charID, spell.Name, kind, "", rounds, "", 0)
			names = append(names, creatureName(lobby, id))
		}
		if kind == "bless" {
			verb := "add"
			if len(names) == 1 {
				verb = "adds"
			}
			return fmt.Sprintf(" Bless: %s %s 1d4 to attack rolls and saving throws while you keep Concentration (up to 1 minute)%s.", joinNames(names), verb, note)
		}
		return fmt.Sprintf(" Shield of Faith: %s gains a +2 bonus to AC while you keep Concentration (up to 10 minutes).", joinNames(names))

	case "haste", "heroism", "resistance", "guidance":
		kind, _, _, _, _ := lastingSpellEffect(spellKey, slotLevel)
		ids, refusal := lastingSpellTargets(charID, lobby, spell, kind, false, func() []int { // the one reading of who a lasting spell lands on (buff_spells_2024.go)
			if id := aimedCharacter(description, charID); id > 0 {
				return []int{id}
			}
			return nil
		})
		if refusal != "" {
			return refusal
		}
		id := ids[0] // each of these spells affects one creature
		name := creatureName(lobby, id)
		dl := strings.ToLower(description)
		switch spellKey {
		case "haste":
			addSpellEffect(lobby, id, charID, spell.Name, "hasted", "", 10, "", 0)
			return fmt.Sprintf(" Haste: %s gains +2 AC, Advantage on Dexterity saves, double Speed (from its next turn) and one extra action on each of its turns (one attack, Dash, Disengage, Hide or Utilize) while you keep Concentration. When the spell ends it is Incapacitated with a Speed of 0 until the end of its next turn.", name)
		case "heroism":
			var level int
			db.QueryRow(`SELECT level FROM characters WHERE id = $1`, charID).Scan(&level)
			mod := saveDC - 8 - game.ProficiencyBonus(level)
			if mod < 0 {
				mod = 0
			}
			addSpellEffect(lobby, id, charID, spell.Name, "heroism", strconv.Itoa(mod), 10, "", 0)
			freed := ""
			if len(endCondition(lobby, id, "frightened", "")) > 0 {
				freed = " The Frightened condition ends."
			}
			if id > 0 {
				grantTempHP(id, mod)
			}
			return fmt.Sprintf(" Heroism: %s is immune to the Frightened condition and gains %d Temporary Hit Points now and at the start of each of its turns while you keep Concentration.%s", name, mod, freed)
		case "resistance":
			dtype := ""
			for _, t := range []string{"acid", "bludgeoning", "cold", "fire", "lightning", "necrotic", "piercing", "poison", "radiant", "slashing", "thunder"} {
				if strings.Contains(dl, t) {
					dtype = t
					break
				}
			}
			if dtype == "" {
				return " Resistance: name the damage type in the description (Acid, Bludgeoning, Cold, Fire, Lightning, Necrotic, Piercing, Poison, Radiant, Slashing or Thunder); no type was chosen, so the spell has no effect."
			}
			addSpellEffect(lobby, id, charID, spell.Name, "resistance", dtype, 10, "", 0)
			return fmt.Sprintf(" Resistance: when %s takes %s damage, the damage is reduced by 1d4 (once per turn) while you keep Concentration.", name, dtype)
		case "guidance":
			skill := ""
			for _, w := range game.SkillNames() {
				if strings.Contains(dl, w) && len(w) > len(skill) {
					skill = w
				}
			}
			if skill == "" {
				return " Guidance: name the skill in the description (for example \"cast guidance for perception\"); no skill was chosen, so the spell has no effect."
			}
			addSpellEffect(lobby, id, charID, spell.Name, "guidance", skill, 10, "", 0)
			return fmt.Sprintf(" Guidance: %s adds 1d4 to ability checks using %s while you keep Concentration.", name, titleCase(skill))
		}

	}
	if h, ok := hostileEffects[spellKey]; ok {
		ids := hostileSpellTargets(charID)
		if len(ids) == 0 {
			return ""
		}
		var areaNote string
		if spell.AoEShape != "" {
			ids, areaNote = areaFilter(lobby, charID, spell, ids)
		}
		save, kind, limit, rounds, endSave := h.Save, h.Kind, h.limit(slotLevel, len(ids)), h.Rounds, h.EndSave
		word := ""
		if kind == "commanded" {
			word = "halt"
			if m := commandWordRe.FindStringSubmatch(strings.ToLower(description)); m != nil {
				word = m[1]
			}
		}
		note := ""
		if len(ids) > limit {
			note = fmt.Sprintf(" Only the first %d targets are affected at this level.", limit)
			ids = ids[:limit]
		}
		var lines []string
		for _, id := range ids {
			name := creatureName(lobby, id)
			sv := creatureSave(lobby, id, save, saveDC)
			if sv.Success {
				lines = append(lines, sv.LineAgainst(name)+".")
				continue
			}
			addSpellEffect(lobby, id, charID, spell.Name, kind, word, rounds, endSave, saveDC)
			what := map[string]string{
				"bane":        "subtracts 1d4 from its attack rolls and saving throws",
				"faerie_fire": "is outlined in light: attack rolls against it have Advantage, and it can't benefit from the Invisible condition",
				"slowed":      "is slowed (Speed halved, -2 to AC and Dexterity saves, no Reactions, one attack, an action or a Bonus Action)",
			}[kind]
			if kind == "commanded" {
				what = "must obey \"" + titleCase(word) + "\": on its next turn it " + commandText[word]
			}
			lines = append(lines, sv.LineAgainst(name)+" and "+what+".")
		}
		return " " + strings.Join(lines, " ") + note + areaNote
	}
	return ""
}

// hostileEffect is a lasting spell whose cast is a saving throw by each creature it is aimed at, character or monster alike: the
// creatures that fail hold its effect (spell_effects), read by owners that serve any creature (spellRollAdjust for Bane, attackSources'
// outlined for Faerie Fire, spellACAdjust and slowedAttackLimit for Slow, the commanded turn start). Its resolver reads the creature the
// cast is aimed at itself, so lastingKindOf leaves these spells out of the characters-only refusal (I-PEM-10: Bane, Faerie Fire and
// Slow at a monster were refused there, though this resolver serves monsters).
type hostileEffect struct {
	Save, Kind, EndSave string
	Rounds              int
	Most                func(slot int) int // creatures it reaches at a slot level; nil: every creature in its area
}

func (h hostileEffect) limit(slot, inArea int) int {
	if h.Most == nil {
		return inArea
	}
	return h.Most(slot)
}

// hostileEffects: the spells resolveEffectSpell casts as a saving throw by each target (SRD 5.2.1).
var hostileEffects = map[string]hostileEffect{
	"bane":        {Save: "cha", Kind: "bane", Rounds: 10, Most: func(slot int) int { return spellExtraTargets(slot, 1, 3) }},
	"faerie-fire": {Save: "dex", Kind: "faerie_fire", Rounds: 10},
	"slow":        {Save: "wis", Kind: "slowed", Rounds: 10, EndSave: "wis", Most: func(int) int { return 6 }},
	"command":     {Save: "wis", Kind: "commanded", Rounds: 1, Most: func(slot int) int { return spellExtraTargets(slot, 1, 1) }},
}

// ---- turns

// spellEffectsTurnStart runs when a creature's turn starts: a commanded creature obeys (Grovel knocks it Prone).
func spellEffectsTurnStart(lobbyID, id int, name string) []string {
	var log []string
	if id > 0 { // the Shield spell lasts until the start of the caster's next turn
		db.Exec(`DELETE FROM spell_effects WHERE lobby_id = $1 AND target_id = $2 AND kind IN ('shield_spell','defender_ac')`, lobbyID, id) // Shield; Defender's AC
	}
	if id < 0 {
		if s := monsterStandsUp(lobbyID, id, name); s != "" {
			log = append(log, s)
		}
		restore, err := armCombatFrame(lobbyID, "spell-turn-start-tail", spellStartTail{ID: id, Name: name})
		if err != nil {
			addGMNotice(lobbyID, "Turn effects could not save their continuation; no further automatic effects were run.")
			return log
		}
		log = append(log, holyNimbusDamage(lobbyID, id)...)
		restore()
		if combatResolutionPaused(lobbyID) {
			return log
		}
	}
	return append(log, spellEffectsStartTail(lobbyID, id, name)...)
}

type spellStartTail struct {
	ID   int
	Name string
}

func init() {
	combatResumeHandlers["spell-turn-start-tail"] = func(lobby int, raw json.RawMessage) (map[string]interface{}, error) {
		var c spellStartTail
		if err := json.Unmarshal(raw, &c); err != nil {
			return nil, err
		}
		lines := spellEffectsStartTail(lobby, c.ID, c.Name)
		for _, line := range lines {
			recordGMAction(db, lobby, "condition", line, line)
		}
		return map[string]interface{}{"turn_effects": lines}, nil
	}
}
func spellEffectsStartTail(lobbyID, id int, name string) []string {
	var log []string
	for _, e := range spellEffectsOn(lobbyID, id) {
		if e.Kind == "lethargic" && e.RoundsLeft == 1 {
			db.Exec(`UPDATE spell_effects SET rounds_left = 0 WHERE id = $1`, e.ID)
			log = append(log, name+" is lethargic after Haste: Incapacitated with a Speed of 0 this turn.")
			continue
		}
		if e.Kind != "commanded" || e.RoundsLeft != 1 {
			continue
		}
		db.Exec(`UPDATE spell_effects SET rounds_left = 0 WHERE id = $1`, e.ID)
		if e.Detail == "grovel" {
			applyCondition(lobbyID, id, "prone", "Command", 0, "", 0)
		}
		log = append(log, fmt.Sprintf("%s obeys the Command \"%s\": it %s.", name, titleCase(e.Detail), commandText[e.Detail]))
	}
	if hasSpellEffect(lobbyID, id, "slowed") {
		log = append(log, name+" is slowed: Speed halved, no Reactions, an action or a Bonus Action this turn (not both), and only one attack.")
	}
	return log
}

// spellEffectsTurnEnd runs when a creature's turn ends: its Command is over, a slowed creature repeats its save, and the spells it
// concentrates on count down.
func spellEffectsTurnEnd(lobbyID, id int, name string) []string {
	var log []string
	if id > 0 {
		if s := wildShapeTick(id, 1); s != "" { // Wild Shape lasts half the Druid level in hours
			log = append(log, s)
		}
	}
	for _, e := range spellEffectsOn(lobbyID, id) {
		switch {
		case (e.Kind == "commanded" || e.Kind == "lethargic") && e.RoundsLeft == 0:
			db.Exec(`DELETE FROM spell_effects WHERE id = $1`, e.ID)
		case e.SaveAbility != "":
			sv := creatureSave(lobbyID, id, e.SaveAbility, e.SaveDC)
			if sv.Success {
				endSpellEffects(lobbyID, id, `id = $1`, e.ID)
				log = append(log, fmt.Sprintf("%s repeats the save against %s: %s: the spell ends on it.", name, e.Spell, sv.Line(name)))
			} else {
				log = append(log, fmt.Sprintf("%s repeats the save against %s: %s.", name, e.Spell, sv.Line(name)))
			}
		}
	}
	// the caster's spells: one round of their duration has passed
	db.Exec(`UPDATE spell_effects SET rounds_left = rounds_left - 1 WHERE lobby_id = $1 AND caster_id = $2 AND kind NOT IN ('commanded','lethargic')`, lobbyID, id)
	var ended []string
	seen := map[string]bool{}
	for _, e := range endSpellEffects(lobbyID, id, `lobby_id = $1 AND caster_id = $2 AND kind NOT IN ('commanded','lethargic') AND rounds_left <= 0`, lobbyID, id) {
		if !seen[e.Spell] {
			seen[e.Spell] = true
			ended = append(ended, e.Spell)
		}
	}
	for _, s := range ended {
		log = append(log, fmt.Sprintf("%s's %s reaches the end of its duration.", name, s))
		if id > 0 {
			breakConcentrationOn(id, s) // the Concentration owner (concentration_start_2024.go)
		}
	}
	return log
}

// ---- Haste, Heroism, Resistance, Guidance, and what a creature may do on its turn

// hasteEnds: "When the spell ends, the target is Incapacitated and has a Speed of 0 until the end of its next turn." endingNow is the id of
// the creature whose turn is ending right now (its condition then lasts through its next turn).
func hasteEnds(lobbyID, id, endingNow int) {
	rounds := 1
	if id == endingNow {
		rounds = 2
	}
	pending := 1 // waits for the start of its next turn
	if id != endingNow && currentTurnID(lobbyID) == id {
		pending = 0 // this turn is its next turn
	}
	db.Exec(`DELETE FROM spell_effects WHERE lobby_id = $1 AND target_id = $2 AND kind = 'lethargic'`, lobbyID, id)
	db.Exec(`INSERT INTO spell_effects (lobby_id, target_id, caster_id, spell, kind, rounds_left) VALUES ($1,$2,$2,'Haste','lethargic',$3)`, lobbyID, id, pending)
	applyCondition(lobbyID, id, "incapacitated", "Haste ends", rounds, "", 0)
	if id > 0 {
		stopMovement(id) // the Speed owner
	}
	line := creatureName(lobbyID, id) + ": Haste ends; a wave of lethargy leaves it Incapacitated with a Speed of 0 until the end of its next turn."
	recordGMAction(db, lobbyID, "condition", line, line)
}

// currentTurnID is the id of the creature whose turn it is (0 outside combat).
func currentTurnID(lobbyID int) int {
	t, err := readTurnNow(lobbyID) // the one reader of whose turn it is (combat_state_2024.go)
	if err != nil || !t.Active {
		return 0
	}
	return t.CurrentID
}

// spellTurnStart is called by resetTurnFlags: Slow halves movement and takes the Reaction, Haste doubles movement, Haste's lethargy
// sets it to 0, Heroism gives Temporary Hit Points.
func spellTurnStart(charID int) {
	lobby := lobbyOfChar(charID)
	for _, e := range spellEffectsOn(lobby, charID) {
		switch e.Kind {
		case "slowed":
			db.Exec(`UPDATE characters SET reaction_used = true WHERE id = $1`, charID) // Slow: no Reactions (its Speed halving is the Speed owner's, speed_owner_2024.go)
		case "heroism":
			if n, _ := strconv.Atoi(e.Detail); n > 0 {
				grantTempHP(charID, n)
			}
		}
	}
}

// resistanceSpellReduction: Resistance reduces damage of the chosen type by 1d4, once per turn.
func resistanceSpellReduction(charID int, dtype string) (int, string) {
	if dtype == "" {
		return 0, ""
	}
	lobby := lobbyOfChar(charID)
	for _, e := range spellEffectsOn(lobby, charID) {
		if e.Kind != "resistance" || !strings.EqualFold(e.Detail, dtype) {
			continue
		}
		if !takeTurnUse(charID, useResistance) { // "a creature can benefit from this spell only once per turn" (turn_uses_2024.go)
			return 0, ""
		}
		d := game.RollDie(4)
		return d, fmt.Sprintf("Resistance reduces the %s damage by %d", strings.ToLower(dtype), d)
	}
	return 0, ""
}

// guidanceBonus: Guidance adds 1d4 to an ability check with the chosen skill.
func guidanceBonus(lobbyID, charID int, skill string) (int, string) {
	if skill == "" {
		return 0, ""
	}
	norm := func(s string) string {
		return strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(s, " ", ""), "_", ""))
	}
	for _, e := range spellEffectsOn(lobbyID, charID) {
		if e.Kind == "guidance" && norm(e.Detail) == norm(skill) {
			d := game.RollDie(4)
			return d, fmt.Sprintf(" [Guidance +%d]", d)
		}
	}
	return 0, ""
}

// hasteActions: the actions Haste's extra action can take (the SRD's list in the spell: Attack, Dash, Disengage, Hide, Utilize).
var hasteActions = map[string]bool{"attack": true, "dash": true, "disengage": true, "hide": true, "use_item": true}

// hasteExtraAction: after its action is spent, a hasted character may take one more action on its turn: an Attack (one attack only),
// Dash, Disengage, Hide or Utilize. It returns true and marks it used when the action qualifies.
func hasteExtraAction(charID int, action string) bool {
	if !hasteActions[canonicalAction(action)] || !hasSpellEffect(lobbyOfChar(charID), charID, "hasted") {
		return false
	}
	return takeOwnTurnUse(charID, useHasteAction) // turn_uses_2024.go
}

// turnLimitProblem says why a spell effect stops this action on the character's turn ("" when nothing does): a Command being obeyed,
// Haste's lethargy, and Slow (an action or a Bonus Action, not both; one attack).
func turnLimitProblem(charID int, action string) string {
	if action == "death_save" {
		return "" // a Death Saving Throw isn't an action: Command, Haste's lethargy and Slow don't stop it (F92)
	}
	lobby := lobbyOfChar(charID)
	rt := getActionResourceType(action)
	acting := rt == "action" || rt == "bonus_action" || rt == "reaction"
	if rt == "movement" {
		if why := speedRulingNeeded(charID); why != "" {
			return why // effects on the Speed the rules supplied do not combine: the GM rules first (speed_owner_2024.go)
		}
	}
	for _, e := range spellEffectsOn(lobby, charID) {
		switch e.Kind {
		case "commanded":
			if e.RoundsLeft != 0 {
				continue
			}
			word := e.Detail
			if acting {
				return fmt.Sprintf("You are obeying a Command (%s): this turn you %s. You can't take actions, Bonus Actions or Reactions.", titleCase(word), commandTextYou[word])
			}
			if rt == "movement" && (word == "halt" || word == "grovel" || word == "drop") {
				return fmt.Sprintf("You are obeying a Command (%s): you can't move this turn.", titleCase(word))
			}
		case "lethargic":
			if acting {
				return "Haste has ended: you are Incapacitated until the end of your next turn."
			}
			if rt == "movement" {
				return "Haste has ended: your Speed is 0 until the end of your next turn."
			}
		case "slowed":
			use, _ := turnSpent(db, charID)
			tookAction, bonusUsed := use.actionTaken(), use.Bonus
			if strings.EqualFold(action, "attack") && tookAction {
				return "You are slowed: you make only one attack with the Attack action."
			}
			if rt == "action" && bonusUsed {
				return "You are slowed: you already took a Bonus Action this turn, and you can take an action or a Bonus Action, not both."
			}
			if rt == "bonus_action" && tookAction {
				return "You are slowed: you already took an action this turn, and you can take an action or a Bonus Action, not both."
			}
		}
	}
	return ""
}

// monsterStandsUp: at the start of its turn a Prone monster stands up (it spends half its movement), unless something stops it from moving.
func monsterStandsUp(lobbyID, id int, name string) string {
	prone := false
	for _, c := range conditionNames(lobbyID, id) {
		switch {
		case c == "prone":
			prone = true
		case game.SpeedZero(c) || game.IsIncapacitatingCondition(c): // it can't move or can't act (game/conditions.go)
			return ""
		}
	}
	if !prone || hasSpellEffect(lobbyID, id, "lethargic") {
		return ""
	}
	endCondition(lobbyID, id, "prone", "")
	return name + " stands up from Prone (half its movement)."
}

// ---- a hasted monster's extra action, and time passing outside combat

// passSpellTime moves the spell clock forward by a number of rounds (10 rounds = 1 minute) outside the turn order: a rest, or the GM
// saying that time passes. Effects that run out end (with their caster's Concentration), and turn-bound effects (Command, Haste's
// lethargy) are over. It returns what ended.
func passSpellTime(lobbyID, rounds int) []string { return passSpellTimeOn(lobbyID, rounds, 0) }

// passSpellTimeOn: with onlyTarget > 0 (that character's rest) only the effects and conditions on that character move forward.
// Each character's rest used to move the whole campaign's clock, so a party of four resting one after another passed 32 hours for
// every effect, not 8 (F72).
func passSpellTimeOn(lobbyID, rounds, onlyTarget int) []string {
	if db == nil || lobbyID == 0 || rounds <= 0 {
		return nil
	}
	release, ok := claimCampaignClock(lobbyID)
	if !ok {
		return []string{"Game time did not advance: combat resolution is paused for GM adjudication."}
	}
	defer release()
	if onlyTarget == 0 { // the campaign's story clock (a character's own rest moves only its effects, F72)
		db.Exec(`UPDATE lobbies SET story_rounds = story_rounds + $2 WHERE id = $1`, lobbyID, rounds)
	}
	return ageCampaignEffects(lobbyID, rounds, onlyTarget)
}

// ageCampaignEffects moves every effect of the campaign rounds forward (onlyTarget > 0: only that character's): a Stable creature's
// recovery, a curse's daily tick, repeated saves, a Wild Shape running out, spell effects and conditions with a duration, and the spells
// that end. The one aging of effects over time: the caller holds the campaign clock's claim (claimCampaignClock) and has moved the
// story clock itself (passSpellTimeOn, or a party rest in the same transaction as its marker: restOnStoryClock).
func ageCampaignEffects(lobbyID, rounds, onlyTarget int) []string {
	if db == nil || lobbyID == 0 || rounds <= 0 {
		return nil
	}
	recovered := stableRecovery(lobbyID, rounds)
	if onlyTarget == 0 {
		recovered = append(recovered, cursedHPMaxTick(lobbyID)...) // a curse's Hit Point maximum falls every 24 story hours (curse_records_2024.go)
		recovered = append(recovered, dryCurseTick(lobbyID)...)    // a curse's damage out of water (underwater_rules_2024.go)
		recovered = append(recovered, drawDayRations(lobbyID)...)  // the days' food under a daily or thirds rule (rations_daily_2024.go)
	}
	recovered = append(recovered, repeatSavesOverTime(lobbyID, rounds, onlyTarget)...) // repeated saves roll each round (F227)
	wildShapeTickLobby(lobbyID, rounds)                                                // a form that runs out ends (posted to the feed)
	defer sweepCampaignSpellItems(lobbyID)                                             // a spell's items go with it (Goodberry: spell_created_items_2024.go)
	db.Exec(`DELETE FROM spell_effects WHERE lobby_id = $1 AND kind IN ('commanded','lethargic')`, lobbyID)
	db.Exec(`UPDATE spell_effects SET rounds_left = rounds_left - $2 WHERE lobby_id = $1 AND ($3 = 0 OR target_id = $3)`, lobbyID, rounds, onlyTarget)
	passConditionTime(lobbyID, rounds, onlyTarget) // conditions with a duration run out too (the condition owner)
	type ended struct {
		spell  string
		caster int
	}
	var list []ended
	seen := map[string]bool{}
	for _, x := range endSpellEffects(lobbyID, 0, `lobby_id = $1 AND rounds_left <= 0`, lobbyID) { // the end owner: every end step
		k := fmt.Sprintf("%s#%d", x.Spell, x.Caster)
		if !seen[k] {
			seen[k] = true
			list = append(list, ended{x.Spell, x.Caster})
		}
	}
	var out []string
	for _, e := range list {
		if e.caster > 0 {
			breakConcentrationOn(e.caster, e.spell) // the Concentration owner (concentration_start_2024.go)
		}
		if isSpeciesTraitName(e.spell) || itemEffectSource(e.spell) {
			out = append(out, fmt.Sprintf("%s's %s has ended.", creatureName(lobbyID, e.caster), e.spell))
			continue
		}
		out = append(out, fmt.Sprintf("%s (cast by %s) has ended.", e.spell, creatureName(lobbyID, e.caster)))
	}
	return append(recovered, out...)
}

// isSpeciesTraitName: the effect comes from a species trait (Large Form, Draconic Flight, Stonecunning), not a spell.
func isSpeciesTraitName(name string) bool {
	for _, n := range speciesTraitEffects {
		if n == name {
			return true
		}
	}
	return false
}

// stableRounds is 1d4 hours in rounds: how long a Stable creature that isn't healed stays at 0 Hit Points.
func stableRounds() string {
	return fmt.Sprint(game.RollDie(4) * 600)
}

// stableRecovery: a Stable creature that isn't healed regains 1 Hit Point after 1d4 hours (SRD 5.2.1, Damage and Healing).
func stableRecovery(lobbyID, rounds int) []string {
	rows, err := db.Query(`UPDATE characters SET stable_rounds_left = stable_rounds_left - $2
		WHERE lobby_id = $1 AND hp = 0 AND COALESCE(is_stable,false) AND NOT COALESCE(is_dead,false) AND COALESCE(stable_rounds_left,0) > 0
		RETURNING id, stable_rounds_left`, lobbyID, rounds)
	if err != nil {
		return nil
	}
	var ready []int
	for rows.Next() {
		var id, left int
		if rows.Scan(&id, &left) == nil && left <= 0 {
			ready = append(ready, id)
		}
	}
	rows.Close()
	var out []string
	for _, id := range ready {
		db.Exec(`UPDATE characters SET stable_rounds_left = 0 WHERE id = $1`, id)
		if name, _, after := healCharacter(id, 1); after > 0 {
			out = append(out, fmt.Sprintf("%s has been Stable long enough to regain 1 Hit Point and wakes up.", name))
		}
	}
	return out
}

// handleGMPassTime: POST /api/campaigns/{id}/gm/pass-time {"minutes": 10} (or "rounds") tells the server that game time passes outside combat, so
// spells such as Bless (1 minute) or Shield of Faith (10 minutes) end when their time is up. Rests do this by themselves.
// @Summary Let game time pass outside combat
// @Description Also available as POST /api/campaigns/{id}/gm/time {"advance": "1 hour"} (the one time command: advance or set). Out of combat the GM decides how much time passes. Send minutes (or rounds; a round is 6 seconds, 10 rounds = 1 minute). Spell effects whose duration has run out end, with their caster's Concentration. Refused during combat (the turn order moves the clock). Rests pass time by themselves (Short Rest 1 hour, Long Rest 8 hours). "for_rest": true marks this time as the party's Long Rest (the night): the Long Rests you apply right after it then don't pass it again; an unmarked pass never holds a rest, so a rest after a day's travel still passes its own 8 hours. time_now says when the time of day or the day changed ("Time is now day 2, evening."): the players' where-you-are line reads the same clock. The reply has clock_before and clock_after, the exact clock ("Day 20, 19:00 (evening)"). "preview": true says where the clock would land (clock_now, clock_after) and changes nothing.
// @Tags GM
// @Body How much time passes
// @Router /gm/pass-time [post]
func handleGMPassTime(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		Minutes int  `json:"minutes"`  // the minutes that pass
		Rounds  int  `json:"rounds"`   // or rounds (6 seconds each; 10 rounds = 1 minute)
		Preview bool `json:"preview"`  // true: say where the clock would land, change nothing
		ForRest bool `json:"for_rest"` // true: this time is the party's Long Rest (the night), so the Long Rests you apply right after don't pass it again
	}
	_, campaignID, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	rounds := req.Rounds + req.Minutes*10
	if rounds <= 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "minutes_required", "message": "Send minutes (or rounds; 10 rounds = 1 minute). POST /api/campaigns/{id}/gm/time {\"advance\": \"1 hour\"} does the same."})
		return
	}
	if req.Preview {
		writeJSONStatus(w, 200, previewStoryTime(campaignID, rounds))
		return
	}
	resp, code, msg := passStoryTime(campaignID, rounds, "", req.ForRest)
	if code != "" {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": code, "message": msg})
		return
	}
	writeJSONStatus(w, 200, resp)
}

// passStoryTime: story time passes outside combat (pass-time, and gm/time's advance: gm_time_2024.go): spell effects and conditions age,
// open time requests are answered, the table is told, a full day is a dawn. note (the GM's, optional) goes with the action log line.
// forRest: the GM marked this time as the party's rest, so the Long Rests the GM applies right after it don't pass it again
// (restHeldByLastPass). It refuses during combat (code "combat_active").
func passStoryTime(campaignID, rounds int, note string, forRest bool) (map[string]interface{}, string, string) {
	var active bool
	db.QueryRow(`SELECT COALESCE(active,false) FROM combat_state WHERE lobby_id = $1`, campaignID).Scan(&active)
	if active {
		return nil, "combat_active", "During combat time passes with the turn order (POST /api/campaigns/{id}/combat/next). Nothing was changed."
	}
	clockBefore := storyRoundsOf(campaignID)
	ended := passSpellTime(campaignID, rounds)
	db.Exec(`UPDATE lobbies SET last_pass_end = story_rounds, last_pass_rounds = $2, last_pass_for_rest = $3 WHERE id = $1`, campaignID, rounds, forRest) // restHeldByLastPass (rests_2024.go)
	for _, line := range ended {
		recordGMAction(db, campaignID, "condition", line, line)
	}
	resp := map[string]interface{}{"success": true, "rounds_passed": rounds, "ended": ended}
	// the exact clock both sides (ticket #21: "evening" alone hid the 8 hours a Long Rest had already moved it)
	_, clockAfter, clockStart := whereState(campaignID)
	resp["clock_before"], resp["clock_after"] = storyClockExact(clockBefore, clockStart), storyClockExact(clockAfter, clockStart)
	if note := timeOfDayNote(campaignID, clockBefore); note != "" { // the players' where-you-are line moves with it (where_you_are_2024.go)
		resp["time_now"] = note
	}
	if asked := answerTimeRequests(campaignID, rounds/10); len(asked) > 0 { // the players' requests are answered (time_request_2024.go)
		resp["time_requests_answered"] = asked
	}
	passed := fmt.Sprintf("%d rounds", rounds)
	if rounds%10 == 0 {
		passed = storyLengthText(rounds / 10)
	}
	// the table sees the clock move
	recordGMAction(db, campaignID, "pass_time", note, passed+" of story time pass.")
	if recharged := dawnsPassed(campaignID, rounds); len(recharged) > 0 {
		resp["magic_items_recharged"] = recharged
	}
	return resp, "", ""
}

// dawnsPassed: for each full 24 hours in rounds a dawn has passed and magic items regain charges (once per day, up to a week); what did.
func dawnsPassed(campaignID, rounds int) []string {
	var recharged []string
	for i := 0; i < rounds/14400 && i < 7; i++ {
		recharged = append(recharged, rechargeCampaignAtDawn(campaignID)...)
	}
	return recharged
}
