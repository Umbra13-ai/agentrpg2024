package main

// A monster's attack on a character, resolved by the server from the monster's own stat block (2024 data).
// POST /api/campaigns/{id}/gm/narrate with "monster_action": {"monster": "goblin-warrior" (or its name in the fight), "action":
// "Scimitar" (an action of the stat block, or "Multiattack"), "target": "<character name or id>"}.
// The server rolls the attack bonus printed in the stat block against the target's Armor Class, with Advantage and
// Disadvantage from the conditions of both sides (Prone, Restrained, Paralyzed, Poisoned, Sap, ...), doubles the damage
// dice on a critical hit (a natural 20, or a hit on a Paralyzed or Unconscious target within 5 feet) and deals the damage to the
// character through the Hit Point owner, then the hit's own saving throw if its text has one (unless "apply_damage": false:
// damageApplies is the default of every monster action).
// Without a known target the old behaviour remains: the roll and the damage if it hits.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

type monsterActionRow struct {
	FlatDamage  *int   `json:"flat_damage,omitempty"`
	Name        string `json:"name"`
	AttackBonus int    `json:"attack_bonus"`
	DamageDice  string `json:"damage_dice"`
	DamageType  string `json:"damage_type"`
	Desc        string `json:"desc"`
	// ChosenTypes: the damage types the GM picks from in use for the untyped amounts of the Hit (a chosen_damage_type mechanic,
	// monster_mechanics_2024.go); prepareMonsterAttack writes the pick in.
	ChosenTypes []string `json:"chosen_types,omitempty"`
	// OptionalTaken: the hit's optional rider ("can also cause ... If it does so") is in this attack because the GM's use named it
	// (monster_optional_rider_2024.go); never stored.
	OptionalTaken bool `json:"-"`
	// PlainDesc: the hit's text without the optional rider, for an attack that took it (the rider goes when the turn's use was gone by
	// the time it hit: monster_optional_rider_2024.go).
	PlainDesc string `json:"-"`
	// Alts: "..., or 18 (4d6 + 4) Piercing damage if the chimera had Advantage on the attack roll": the damage that replaces the
	// primary one when its condition holds (parsed from Desc by parseMonsterAttack, never stored).
	Alts []damageAlt `json:"-"`
}

var countWords = map[string]int{"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10, "eleven": 11, "twelve": 12}

// maxMultiattackAttacks bounds one Multiattack (the largest printed ones make about eight attacks). An imported number above it is
// refused before anything is allocated or rolled.
const maxMultiattackAttacks = 20

// multiattackOverCapProblem starts the refusal of a Multiattack above the cap (or with a number that is not readable); an import
// refuses such a definition outright, other refusals only stop the attack when it is made.
const multiattackOverCapProblem = "A Multiattack of more than 20 attacks (or an unreadable number) is not supported: "

var (
	multiNumberRe = regexp.MustCompile(`^\d+$`)
)

// statedAttackTotal: the total a Multiattack's text states ("makes two attacks", "makes three attacks"), 0 when it states none.
func statedAttackTotal(low string) int {
	for w, c := range countWords {
		if strings.Contains(low, "makes "+w+" attacks") {
			return c
		}
	}
	return 0
}

// wholeNameIndex: where name stands in text as a whole name (not inside a longer word) outside the claimed spans; -1 when nowhere.
func wholeNameIndex(text, name string, claimed [][2]int) int {
	for from := 0; from <= len(text); {
		i := strings.Index(text[from:], name)
		if i < 0 {
			return -1
		}
		i += from
		end := i + len(name)
		whole := (i == 0 || !isNameByte(text[i-1])) && (end == len(text) || !isNameByte(text[end]))
		inside := false
		for _, c := range claimed {
			if i < c[1] && end > c[0] {
				inside = true
			}
		}
		if whole && !inside {
			return i
		}
		from = i + 1
	}
	return -1
}

func isNameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '\''
}

// multiattackCountWord reads a count word or digit string; ok is false when it is not a readable count.
func multiattackCountWord(w string) (int, bool) {
	w = strings.Trim(w, ",.")
	if c, ok := countWords[w]; ok {
		return c, true
	}
	if multiNumberRe.MatchString(w) {
		if c, err := strconv.Atoi(w); err == nil {
			return c, true
		}
	}
	return 0, false
}

// findActionRow resolves an action by its exact name or its usage-stripped name ("Rend (Bear or Hybrid Form Only)" is "Rend").
func findActionRow(name string, actions []monsterActionRow) *monsterActionRow {
	for i, a := range actions {
		if entryNameIs(a.Name, name) { // stat_block_entry_2024.go
			return &actions[i]
		}
	}
	return nil
}

// multiattackUses resolves the non-attack entries a Multiattack uses (readMultiattack's Uses: "uses Bite", "uses Antennae twice") and the
// replacement options the GM's declaration names: a use with one entry runs as many times as the text says; a use of one of several
// ("uses Pummel or Spellcasting") runs the one the declaration names, else the GM is told to name it (the server never picks); a use that
// stands in place of the attacks ("or uses Holy Burst twice") runs only when declared, never beside them. It runs for every kind of
// target the attacks were made against (a character, another monster or a companion), so no target path drops a listed use.
func multiattackUses(r *http.Request, campaignID, attackerID int, attackerName, action string, actions []monsterActionRow, target string, apply bool) string {
	if rec := execIn(r); rec != nil { // the attacks before it ran: a use that stops leaves the request's record as it was (R5)
		was := rec.targetBlocked
		defer func() { rec.targetBlocked = was }()
	}
	if !strings.EqualFold(stripUsage(action), "Multiattack") || attackerID == 0 {
		return ""
	}
	multi := ""
	for _, m := range actions {
		if strings.EqualFold(stripUsage(m.Name), "Multiattack") {
			multi = m.Desc
		}
	}
	f := readMultiattack(multi, actions)
	_, subs, declaredUses, _ := multiattackChosen(multi, actions, multiattackDeclaredIn(r))
	text := ""
	run := func(entry string) {
		if txt, handled, refusal := resolveMonsterActionByName(r, campaignID, attackerName, entry, target, nil, apply, ""); refusal != "" {
			text += " " + refusal
		} else if handled && txt != "" {
			text += " " + entry + ": " + txt
		}
	}
	entryName := func(n string) string {
		if row := findActionRow(n, actions); row != nil {
			return stripUsage(row.Name)
		}
		return titleCase(n)
	}
	for _, u := range f.Uses {
		var chosen []string
		for _, d := range declaredUses {
			if containsStr(u.Names, d) {
				chosen = append(chosen, d)
			}
		}
		switch {
		case len(chosen) > 0:
		case u.Instead:
			continue
		case len(u.Names) == 1:
			for k := 0; k < u.Count; k++ {
				chosen = append(chosen, u.Names[0])
			}
		default:
			names := make([]string, len(u.Names))
			for k, n := range u.Names {
				names[k] = entryName(n)
			}
			text += " [GM: the Multiattack also uses one of " + strings.Join(names, " or ") + ": name it in attacks, or send it by its own name.]"
			continue
		}
		for _, c := range chosen {
			run(entryName(c))
		}
	}
	for _, sub := range subs { // the replacement options the declaration names, once each
		if o, ok := f.Replace.option(nil, sub); ok {
			entry := o.Entry
			if entry == "" {
				entry = o.Name
			}
			run(entry)
		}
	}
	return text
}

// replaceAttackSentenceRe: the whole "It can replace one attack with a use of Roar." sentence when it leads the
// unautomated remainder. Only the leading sentence is removed; anything after it stays handed to the GM.
var replaceAttackSentenceRe = regexp.MustCompile(`(?i)^\s*it can replace\s+\w+\s+attacks?\s+with\s+(?:a\s+use\s+of\s+)?[a-z][a-z' -]*?\.?\s*$`)

// declaredSubstituteUsed: the validated declaration exercised the text's substitute, so that sentence is automated
// for this resolution rather than an unautomated option.
func declaredSubstituteUsed(r *http.Request, desc string, actions []monsterActionRow) bool {
	_, subs, _, problem := multiattackChosen(desc, actions, multiattackDeclaredIn(r))
	return problem == "" && len(subs) > 0
}

// multiattackExtraText: sentences of a Multiattack after its first ("It can replace one attack with a use of Spellcasting ...") are
// options the server does not plan; the reply hands them to the GM instead of dropping them.
func multiattackExtraText(desc string) string {
	parts := hitSentenceEnd.Split(strings.TrimSpace(desc), 2)
	if len(parts) < 2 {
		return ""
	}
	return strings.Trim(strings.TrimSpace(parts[1]), " .")
}

var meleeRe = regexp.MustCompile(`(?i)melee`)

type extraDamage struct {
	Dice, Type  string
	IfAdvantage bool // "... if the attack roll had Advantage": dealt only when the roll had it
	Flat        *int // a fixed amount ("plus 7 Fire damage"): no dice, no doubling on a critical hit
}

// roll is what the component deals (dice doubled on a critical hit, a fixed amount as it is).
func (x extraDamage) roll(crit bool) int { return rollStatBlockDamage(x.Dice, x.Flat, crit) }

// valid: the component's amount and damage type are ones the server can deal.
func (x extraDamage) valid() bool { return validStatBlockDamage(x.Dice, x.Type, x.Flat) }

// attackExtraDamage lists the extra damage of an attack ("plus 10 (3d6) Fire damage"); only the part after the first "Hit:".
func attackExtraDamage(desc string) []extraDamage { return parseMonsterAttack("", desc).Extras }

var rangedOnlyRe = regexp.MustCompile(`(?i)ranged attack roll`)

func characterByNameOrID(campaignID int, who string) (id int, name string, ac int, ok bool) {
	c, found := campaignCreature(campaignID, who) // the one answer to which creature a request names (campaign_creature_2024.go)
	if !found || c.Kind != creatureCharacter {
		return 0, "", 0, false
	}
	if db.QueryRow(`SELECT COALESCE(ac,10) FROM characters WHERE id = $1`, c.ID).Scan(&ac) != nil {
		return 0, "", 0, false
	}
	return c.ID, c.Name, ac, true
}

// resolveMonsterAttack returns the result text and a structured summary; ok is false when the stat block could not be used.
// damageApplies is the one default of every monster action the GM sends (narrate's monster_action, a Legendary Action): its damage
// and effects are dealt to the targets unless the request says "apply_damage": false (feedback log 62: narrate's default was false,
// so a boss's Multiattack reported 85 damage and the character's Hit Points didn't move, while a Legendary Action dealt its damage).
func damageApplies(p *bool) bool { return p == nil || *p }

// stopAttack is resolveMonsterAttack's answer when it stopped before anything was rolled or spent (a refusal, a target it can't
// attack, out of range): the request's record says so (blockedBeforeRoll), so every caller answers it as a refusal and a Bonus Action,
// a Recharge or a day use it reserved is given back (code review R5: these came back as results, and narrate posted them).
func stopAttack(r *http.Request, why string, info map[string]interface{}) (string, map[string]interface{}, bool) {
	blockedBeforeRoll(r)
	if info == nil {
		info = map[string]interface{}{}
	}
	info["refused"] = true
	return why, info, true
}

// followUpAttack is an attack made after something of the same request already ran (a riposte after its Parry, an option after the
// Multiattack it replaces part of): its stop before the roll leaves the request's record as it was, since the request did run (R5).
// ran is false for a stop or an attack that isn't the stat block's.
func followUpAttack(r *http.Request, campaignID int, monster, action, target string, apply bool) (text string, ran bool) {
	rec := execIn(r)
	was := rec != nil && rec.targetBlocked
	text, info, ok := resolveMonsterAttack(r, campaignID, monster, action, target, apply)
	stopped, _ := info["refused"].(bool)
	if rec != nil {
		rec.targetBlocked = was
	}
	return text, ok && !stopped
}

func resolveMonsterAttack(r *http.Request, campaignID int, monster, action, target string, apply bool) (string, map[string]interface{}, bool) {
	chargeSaidNote := ""
	ids := monsterIDsByKeyOrName(campaignID, monster) // "#-3" names one monster by its combat id (monsterIDsByKeyOrName)
	attackerID, key, attackerName := 0, strings.ToLower(strings.ReplaceAll(monster, " ", "-")), monster
	entries := combatEntries(campaignID)
	for _, id := range ids { // the best match first (F208), not the first in the turn order
		for _, c := range entries {
			if asInt(c["id"]) == id && asInt(c["hp"]) > 0 && attackerID == 0 {
				attackerID, attackerName = id, sprintAny(c["name"])
				if k := sprintAny(c["monster_key"]); k != "" {
					key = k
				}
			}
		}
	}
	var raw []byte
	var str int
	if monsterQueryRow(`SELECT COALESCE(actions,'[]'), COALESCE(str,10) FROM monsters WHERE slug = $1`, key).Scan(&raw, &str) != nil {
		return "", nil, false
	}
	var actions []monsterActionRow
	json.Unmarshal(raw, &actions)
	var chosen []monsterActionRow
	// the exact name first, then the name without its usage note ("Grave Strike (Vampire Form Only)", "Bite (Recharge 5-6)")
	for pass := 0; pass < 2 && len(chosen) == 0; pass++ {
		for _, a := range actions {
			n := a.Name
			if pass == 1 {
				n = stripUsage(a.Name)
			}
			if strings.EqualFold(n, action) || (pass == 1 && strings.EqualFold(n, stripUsage(action))) {
				if strings.EqualFold(stripUsage(a.Name), "Multiattack") {
					// the GM's declared composition, checked against the text before anything is rolled, else the text's plan
					// (monster_multiattack_form_2024.go: the server never chooses for the GM)
					plan, _, _, problem := multiattackChosen(a.Desc, actions, multiattackDeclaredIn(r))
					if problem != "" {
						// a plan/cap problem is a server limit or an adjudication detail: the GM reads the
						// full reason, the shared log the player-safe refusal (docs/skill.md)
						refusal := refusalAudiences("The Multiattack could not be resolved. Nothing was rolled.", problem)
						return stopAttack(r, refusal, map[string]interface{}{"refused": true, "reason": problem})
					}
					chosen = withoutReplaced(campaignID, plan) // less what a replacement option takes (monster_replace_2024.go)
				} else {
					chosen = []monsterActionRow{a}
				}
				break
			}
		}
	}
	if len(chosen) == 0 {
		return "", nil, false
	}
	// An attack limited to a form ("Rend (Bear or Hybrid Form Only)") the monster isn't in refuses the whole request before any
	// roll (monster_shape_shift_2024.go)
	if attackerID != 0 {
		_, meta, _ := monsterCombatant(campaignID, attackerID)
		for _, a := range chosen {
			if why := formRefusal(campaignID, attackerID, meta, a.Name); why != "" {
				return stopAttack(r, why, map[string]interface{}{"refused": true, "reason": why})
			}
		}
	}
	// Validate the whole Multiattack before any part can deal damage.
	for i, a := range chosen {
		prepared, problem := prepareMonsterAttack(a, monsterUseIn(r))
		if problem != "" {
			return stopAttack(r, problem, map[string]interface{}{"refused": true, "reason": problem})
		}
		chosen[i] = prepared
	}
	if why, ok := settleOptionalRiders(r, campaignID, attackerID, apply, chosen, monsterUseIn(r)); !ok { // an optional rider is taken once a turn, before anything is rolled
		return stopAttack(r, why, map[string]interface{}{"refused": true, "reason": why})
	}
	// An attack the stat block locks while it is attached to a creature or swallowing one ("While attached, the
	// stirge can't make Proboscis attacks"): refused here, in the one attack entry every route uses, before a use
	// is reserved or anything is rolled; the lock reads live state.
	if attackerID != 0 {
		for _, a := range chosen {
			if why := monsterAttackLockout(campaignID, attackerID, actions, stripUsage(a.Name)); why != "" {
				return stopAttack(r, why, map[string]interface{}{"refused": true, "reason": why})
			}
		}
	}
	// a "(N/Day)" attack: the limit is checked here, in the one attack entry every route uses (narrate, a Legendary Action's attack,
	// the battle map), and the use is counted below once the attack was made against a target (monster_day_uses.go)
	dayKey, dayLimit := "", 0
	dayReserved := false
	r, rec := ensureExecution(r) // the day use is settled by what the request made (markExecuted, R22)
	madeBefore := rec.count()
	if attackerID != 0 && len(chosen) == 1 {
		dayKey, dayLimit = monsterDayUse(srdMonsterEntry{Name: chosen[0].Name, Text: chosen[0].Desc}, "")
		if dayKey != "" {
			if apply {
				if ok, derr := reserveDayUse(campaignID, attackerID, dayKey, dayLimit); !ok { // checked and reserved in one step (two requests cannot both take the last use)
					why := dayReserveWords(derr, dayUseRefusal(loadMonsterState(campaignID, attackerID), attackerName, srdMonsterEntry{Name: chosen[0].Name}, "", dayKey, dayLimit))
					return stopAttack(r, why, map[string]interface{}{"refused": true, "reason": why})
				}
				dayReserved = true
			} else if why := dayUseRefusal(loadMonsterState(campaignID, attackerID), attackerName, srdMonsterEntry{Name: chosen[0].Name}, "", dayKey, dayLimit); why != "" {
				return stopAttack(r, why, map[string]interface{}{"refused": true, "reason": why})
			}
		}
	}
	if dayReserved { // every way out without an attack made against a target gives the reservation back; one made (it may miss) keeps it
		defer func() {
			if rec.count() == madeBefore {
				releaseDayUse(campaignID, attackerID, dayKey)
			}
		}()
	}
	tid, tname, _, found := characterByNameOrID(campaignID, target)
	redirectNote := ""
	if found && allRangedAttacks(chosen) { // Shield of Missile Attraction's curse (missile_attraction_2024.go, F222)
		if nid, note := missileAttractionRedirect(campaignID, tid); nid != 0 {
			if t2, n2, _, ok := characterByNameOrID(campaignID, strconv.Itoa(nid)); ok {
				tid, tname, redirectNote = t2, n2, note
			}
		}
	}
	if found {
		if why := etherealBlock(campaignID, tid); why != "" { // Plate Armor of Etherealness
			return stopAttack(r, why, map[string]interface{}{"attacks": 0, "ethereal": true})
		}
		if why := charmBlocks(campaignID, attackerID, tid, "attack"); why != "" { // Charmed: can't attack the charmer (charm_2024.go)
			return stopAttack(r, why, map[string]interface{}{"attacks": 0, "charmed": true})
		}
	}
	if key == "avatar-of-death" && attackerID != 0 { // the Mysterious Deck's Avatar of Death (legendary_items_2024.go)
		var scythe monsterActionRow
		for _, a := range actions {
			if strings.EqualFold(a.Name, "Reaping Scythe") {
				scythe = a
			}
		}
		plan, why := avatarAttacks(campaignID, attackerID, tid, scythe)
		if why != "" {
			return stopAttack(r, why, map[string]interface{}{"attacks": 0, "avatar_targets_only_its_summoner": true})
		}
		if strings.EqualFold(stripUsage(action), "Multiattack") {
			chosen = plan
		}
	}
	// the attacker's conditions as every attack reads them (attack_2024.go); used here for what stops the whole attack and for
	// the reactions after a hit. The roll itself gathers both sides' conditions in attackCtx.
	var attackerConds []string
	if attackerID != 0 {
		chargeSaidNote = recordChargeSaid(r, campaignID, attackerID) // the GM said it charged (no battle map: creature_movement_2024.go)
		attackerConds = creatureConditions(campaignID, attackerID)
	}
	if found && seesUnseen(campaignID, tid, distanceOrZero(campaignID, attackerID, tid)) {
		attackerConds = dropInvisible(attackerConds) // See Invisibility, True Seeing, Blindsight: an Invisible monster gains nothing
	}
	if game.IsIncapacitated(attackerConds) {
		return stopAttack(r, attackerName+" is incapacitated (stunned, paralyzed, unconscious or the like) and can't attack.", map[string]interface{}{"attacks": 0, "incapacitated": true})
	}
	if attackerID != 0 {
		if why := commandBlock(campaignID, attackerID, attackerName); why != "" {
			return stopAttack(r, why, map[string]interface{}{"attacks": 0, "commanded": true})
		}
	}
	// "While attached to a target, it can attack only the target": refused here, at the one attack entry,
	// before a use is reserved or anything is rolled; the roll itself grants the Advantage (attack_2024.go).
	if found && attackerID != 0 {
		if why := attachOnlyTargetRefusal(campaignID, attackerID, tid); why != "" {
			return stopAttack(r, why, map[string]interface{}{"attacks": 0, "refused": true, "reason": why})
		}
	}
	// Slow and Haste change how many attacks the Attack action holds, whatever the target (R23: they were read after the monster and
	// companion targets returned); Haste's attack is had on the monster's own turn only (monster_reaction_2024.go).
	var slowNote string
	if attackerID != 0 && len(chosen) > 1 && slowedAttackLimit(campaignID, attackerID) {
		chosen = chosen[:1]
		slowNote = " It is slowed, so it makes only one attack."
	}
	if attackerID != 0 && len(chosen) > 0 && monsterHasteAttack(campaignID, attackerID, apply) {
		chosen = append(chosen, chosen[0]) // Haste: the extra action, used for one attack
		slowNote += " Haste: it uses its extra action for one more attack."
	}
	other, otherFound := campaignCreature(campaignID, target) // a creature of the campaign that is no character: a monster ("-1", "#-1", "Goblin 2") or a companion
	if !found && attackerID != 0 {
		if mid := other.ID; otherFound && other.Kind == creatureMonster && mid != attackerID { // another monster or NPC of the fight (monster_vs_monster.go)
			if why := attachOnlyTargetRefusal(campaignID, attackerID, mid); why != "" {
				return stopAttack(r, why, map[string]interface{}{"attacks": 0, "refused": true, "reason": why})
			}
			text, info := monsterAttacksMonster(r, campaignID, attackerID, attackerName, attackerConds, chosen, actions, mid, apply)
			if made, _ := info["made"].(bool); !made { // every attack out of range: its listed uses still run, else nothing ran (R5, R22)
				return stopOrUses(r, campaignID, attackerID, attackerName, action, actions, target, apply, text, info)
			}
			text += slowNote + multiattackUses(r, campaignID, attackerID, attackerName, action, actions, target, apply) + chargeSaidNote
			return text, info, true
		}
		if c, ok := companionByNameOrID(campaignID, strconv.Itoa(other.ID)); otherFound && other.Kind == creatureCompanion && ok { // a familiar, steed, summon or pet (companions_more_2024.go)
			if why := attachOnlyTargetRefusal(campaignID, attackerID, c.CombatID); why != "" {
				return stopAttack(r, why, map[string]interface{}{"attacks": 0, "refused": true, "reason": why})
			}
			text, info := monsterAttacksCompanion(campaignID, attackerID, attackerName, chosen, c, apply)
			if refused, _ := info["refused"].(bool); refused {
				return stopAttack(r, text, info)
			}
			if made, _ := info["made"].(bool); !made { // every attack out of range: its listed uses still run, else nothing ran (R5, R22)
				return stopOrUses(r, campaignID, attackerID, attackerName, action, actions, target, apply, text, info)
			} else if apply {
				markExecuted(r) // an attack was made against the companion: a limited use counts (R22)
			}
			text += slowNote + multiattackUses(r, campaignID, attackerID, attackerName, action, actions, target, apply) + chargeSaidNote
			return text, info, true
		}
	}
	if found {
		if why := totalCoverRefusal(campaignID, tid); why != "" { // declared Total Cover (cover_2024.go)
			return stopAttack(r, why+" Nothing was rolled.", map[string]interface{}{"attacks": 0, "total_cover": true})
		}
	}
	if found && attackerID != 0 {
		if sees, onMap := monsterSeesTarget(campaignID, attackerID, tid); onMap && !sees {
			return stopAttack(r, fmt.Sprintf("%s has Total Cover from %s (a wall or closed door is in the way): it can't be targeted. Move the monster first.", tname, attackerName),
				map[string]interface{}{"attacks": 0, "total_cover": true})
		}
	}
	var lines []string
	totalDamage := 0
	hits := 0
	rangeRefused := 0 // attacks refused for range before any roll: when every one is, nothing ran (R5)
	for _, a := range chosen {
		isMelee := meleeRe.MatchString(a.Desc) && !rangedOnlyRe.MatchString(a.Desc)
		if isMelee && found {
			setInMeleeRange(tid, true) // a monster attacking it in melee is within 5 feet (used without a battle map)
		}
		withinFive := isMelee
		longRange := false
		_, inReach := opportunityInReach.Load(fmt.Sprintf("%d:%d", campaignID, attackerID))
		if found && attackerID != 0 && !inReach {
			var refusal string
			if withinFive, longRange, refusal = monsterAttackRange(campaignID, attackerID, tid, a.Desc, a.Name, tname, isMelee); refusal != "" {
				lines = append(lines, refusal)
				rangeRefused++
				continue
			}
		}
		// The attack roll: every source of Advantage and Disadvantage, the Armor Class, Bless and Bane, Sanctuary and the
		// judging of the roll are the one attack function's (attack_2024.go). Only what this monster's stat block and the
		// battle map say about this attack is decided here.
		atk := attackCtx{lobby: campaignID, attacker: attackerID, name: a.Name, bonus: a.AttackBonus, melee: isMelee, weapon: true, allySaid: allySaidIn(r),
			opportunity: inReach, longRange: longRange, within5: &withinFive, statBlockAttack: a.Desc, autoHit: autoHitRe.MatchString(a.Desc),
			strength: monsterAttackIsStrength(campaignID, attackerID, a.AttackBonus, isMelee)}
		blockNote := ""
		if found {
			if apply {
				markExecuted(r) // the attack is made against a target (it may miss, be blocked or deal nothing: it is still used)
			}
			atk.target = tid
			if attackerID == 0 && hits > 0 && hunterDefense(tid) == "multiattack_defense" {
				atk.extraDis = append(atk.extraDis, "Multiattack Defense") // a monster outside the turn order: its hits are counted here
			}
			lost, note := atk.blocked()
			if lost {
				lines = append(lines, a.Name+": "+note)
				continue
			}
			blockNote = note // a Sanctuary save that succeeded
		}
		rolled, out, rollNote := atk.roll()
		rollNote = blockNote + rollNote
		if found && apply && attackerID < 0 && !isCompanionCombatID(attackerID) {
			rollNote += endWardsOnOffenseOf(campaignID, attackerID) // its attack roll ends its Invisibility and Sanctuary (after the roll they helped)
		}
		if !found {
			extra := ""
			for _, x := range attackExtraDamage(a.Desc) {
				if x.IfAdvantage && !rolled.HasAdvantage() {
					continue
				}
				extra += fmt.Sprintf(" plus %s %s", x.Dice, x.Type)
			}
			lines = append(lines, fmt.Sprintf("%s: %d%s to hit - %s %s%s damage if it hits", a.Name, out.Total, rolled.Describe()+rollNote, a.DamageDice, a.DamageType, extra))
			continue
		}
		total, ac, crit := out.Total, rolled.AC, out.Critical
		if !out.Hit {
			lines = append(lines, rolled.Line(a.Name, out)+rollNote+hitOrMissNote(a.Desc, false))
			continue
		}
		a = claimOptionalRider(campaignID, attackerID, apply, a) // the optional rider's turn use is spent by a hit, never a miss
		hitLine := rolled.Line(a.Name, out) + rollNote
		if absorbed, note := mirrorImageIntercept(campaignID, attackerID, tid, attackerConds); absorbed { // buff_spells_2024.go
			lines = append(lines, hitLine+", but "+note)
			continue
		} else if note != "" {
			hitLine += note
		}
		if len(a.Alts) > 0 {
			a = applyDamageAlternatives(a, monsterHitCondition(campaignID, attackerID, found, tid, rolled.HasAdvantage()))
		}
		chargeNote := ""
		a.Desc, chargeNote = hitChargeDesc(campaignID, attackerID, tid, a.Desc) // a charge's effect for this hit (creature_movement_2024.go)
		dmg := statBlockDamageIn(campaignID, a.DamageDice, a.FlatDamage, crit)  // the table's rolled or static damage (SRD-GL-StatBlock-30)
		sizeNote := ""
		if dx, dt := damageRollAdjust(campaignID, attackerID, dmg, true); dx != 0 { // Enlarge/Reduce and a weakened die (effect_records_2024.go)
			dmg += dx
			sizeNote = dt
		}
		if dmg < 0 {
			dmg = 0
		}
		hits++
		totalDamage += dmg
		line := hitLine + fmt.Sprintf(", %d %s damage", dmg, a.DamageType) + strings.TrimSuffix(sizeNote, ".")
		parts := []extraDamage{{Type: a.DamageType}}
		amounts := []int{dmg}
		if hitDamageParts(a.Desc, dmg, a.DamageType) == nil { // a hit that deals no damage, only conditions (noDamageHit)
			line, parts, amounts = hitLine, nil, nil
		}
		line += gmJudgedAlternatives(a) + chargeNote
		rider := unappliedHitRider(a.Desc)            // appended after the riders: what they enforce is stripped first
		for _, x := range attackExtraDamage(a.Desc) { // "plus 10 (3d6) Fire damage": rolled (doubled on a critical hit) and dealt as its own type
			if x.IfAdvantage && !rolled.HasAdvantage() {
				continue // "plus 2 (1d4) Slashing damage if the attack roll had Advantage" (Goblin Warrior): only then
			}
			n := x.roll(crit)
			parts, amounts = append(parts, x), append(amounts, n)
			totalDamage += n
			line += fmt.Sprintf(" plus %d %s damage", n, x.Type)
		}
		nat20 := out.Natural == 20 && !out.AutoHit
		if apply && !shieldWouldTurn(tid, total, ac, autoHitRe.MatchString(a.Desc), nat20) { // standing orders (reaction_orders_2024.go, F220)
			types := make([]string, len(parts))
			for i, p := range parts {
				types[i] = p.Type
			}
			if note := reactionBeforeDamage(campaignID, tid, attackerID, attackerConds, types, amounts); note != "" {
				line += note
			}
		}
		if apply && found && !isMelee && missileShieldResists(tid) { // Resistance to Ranged weapon damage, after Uncanny Dodge or Deflect Attacks (other modifiers first; F222)
			before := 0
			for i := range amounts {
				before += amounts[i]
				amounts[i] /= 2
			}
			line += fmt.Sprintf(" [Shield of Missile Attraction: Resistance to Ranged weapon damage, %d halved]", before)
		}
		if apply {
			hpB, tempB, deadB, concB := characterVitals(tid) // for a Shield cast in reply to this hit (reactions_2024.go)
			// one hit is one source (hit_points_2024.go): one Concentration save, its DC from the whole damage taken, and at 0 Hit
			// Points one Death Saving Throw failure, two from a Critical Hit (F93)
			hit := hpHit{Critical: crit, KnockOut: isMelee && knockOutIn(r)} // the GM's knock-out: 1 Hit Point and Unconscious instead of 0
			for i, p := range parts {
				hit.Parts = append(hit.Parts, hpPart{amounts[i], strings.ToLower(p.Type)})
			}
			var dealtByType map[string]int // what each damage type dealt (a typed Hit Point maximum drain, hitAfterDamage)
			if len(hit.Parts) == 0 {
				// no damage at all: no Hit Point change, no Concentration save, no Death Saving Throw failure
			} else if d, err := damageHP(tid, hit); err == nil {
				dealtByType = d.ByType
				if c, ok := d.View()["concentration"].(string); ok {
					line += " [" + c + "]" // the Concentration save the damage called for (F55)
				}
				line += fmt.Sprintf(" (%s now has %d HP)", tname, d.After.HP)
			}
			hpA, tempA, _, concA := characterVitals(tid)
			noteMonsterHit(campaignID, tid, monsterHit{Attacker: attackerName, Attack: a.Name, Total: total, AC: ac, Auto: autoHitRe.MatchString(a.Desc),
				HPBefore: hpB, TempBefore: tempB, HPAfter: hpA, TempAfter: tempA, DeadBefore: deadB, ConcBefore: concB, ConcAfter: concA, Ranged: !isMelee, Nat20: nat20})
			note, raised := reactionAfterHit(tid, total, ac, autoHitRe.MatchString(a.Desc), nat20) // Shield by standing order (F220)
			if note != "" {
				line += note
			}
			if isMelee && withinFive { // Fire Shield; a Fiend or Undead hitting into a Holy Aura (buff_spells_2024.go)
				line += fireShieldBack(campaignID, attackerID, attackerName, tid) + holyAuraBlinds(campaignID, attackerID, attackerName, tid)
			}
			// a hit's own saving throw ("If the target is a creature, it must make the following saving throw. Constitution Saving Throw:
			// DC 21. Failure: ... Poisoned"): rolled and applied by the save-effect owner (monster_effects_2024.go; feedback log 62)
			line += hitOrMissNote(a.Desc, true)
			if raised { // reactionAfterHit cast Shield because it turns this hit into a miss: a miss gives no conditions
				line += " [The hit became a miss: its riders are not applied.]"
			} else {
				recsBefore, effBefore := riderIDsOf(campaignID, tid)
				if e, ok := parseHitRider(a.Desc); ok { // the conditions the hit gives (Prone, Grappled with its escape DC, Stunned until the start of its next turn ...)
					e.SourceID = attackerID
					// "... and the darkmantle had Advantage on the attack roll": the gated conditions apply
					// only when the roll had it; without it the clause triggers nothing
					if !(e.CondIfAdvantage && !rolled.HasAdvantage()) {
						if given := e.giveConditions(campaignID, tid, attackerName+"'s "+stripUsage(a.Name)); len(given) > 0 {
							line += " [" + strings.Join(given, "; ") + "]"
						}
					}
				}
				line += hitAfterDamage(campaignID, attackerID, tid, a.Name, a.Desc, attackerName+"'s "+stripUsage(a.Name), (hpB+tempB)-(hpA+tempA), dealtByType) // Life Drain, burning (hit_after_damage_2024.go)
				// the attach the hit starts ("and the stirge attaches to the target"): before the recurring
				// damage, whose gate reads the attach row (monster_attach_2024.go). Outside the parseHitRider
				// branch: an attach rider (Stirge Proboscis) carries no condition for it to match.
				coverOK := true // the cover clause the conditions and suffocating hang on fired (its gates held)
				if e, ok := parseHitRider(a.Desc); ok {
					_, gated := e.conditionsFor(campaignID, tid)
					coverOK = gated == "" && !(e.CondIfAdvantage && !rolled.HasAdvantage())
				}
				if attached := addAttach(campaignID, attackerID, tid, a.Desc, attackerName+"'s "+stripUsage(a.Name), coverOK); attached != "" {
					line += " [" + attached + "]"
				}
				// recurring damage the hit sets up ("Until the grapple ends / While attached, the target takes
				// ... at the start of each of its/the attacker's turns"): recorded only when its gate holds
				// after this hit; when the gate did not hold, the clause goes back to the GM (it was stripped
				// at parse time)
				if rec, gmNote := addRecurringDamage(campaignID, attackerID, tid, a.Desc, attackerName); rec != "" {
					line += " [" + rec + "]"
				} else if gmNote != "" {
					line += gmNotApplied(campaignID, attackerID, a.Name, gmNote, []int{tid})
				}
				if e, ok := parseSaveEffect(a.Desc); ok {
					e.SourceID = attackerID
					if rl, _ := applySaveEffect(campaignID, attackerName+"'s "+stripUsage(a.Name), e, []int{tid}, true); len(rl) > 0 {
						line += " [" + strings.Join(rl, " ") + "]"
					}
				}
				recsAfter, effAfter := riderIDsOf(campaignID, tid)
				addRidersToLastHit(tid, newIDs(recsBefore, recsAfter), newIDs(effBefore, effAfter))
			}
			if rider != "" {
				if suffocationActive(campaignID, attackerID, tid) { // the cover applied: its suffocating is enforced, not the GM's
					rider = dropSuffocatingSentences(rider)
				}
				if rider != "" {
					line += gmNotApplied(campaignID, attackerID, a.Name, rider, []int{tid})
				}
			}
		}
		lines = append(lines, line)
	}
	if len(chosen) > 0 && rangeRefused == len(chosen) { // every attack was out of range: its listed uses still run, else nothing ran (R5)
		return stopOrUses(r, campaignID, attackerID, attackerName, action, actions, target, apply, strings.Join(lines, "; "),
			map[string]interface{}{"attacks": 0, "refused": true, "reason": "out_of_range"})
	}
	text := attackerName + " attacks"
	if found {
		text += " " + tname
	}
	text += redirectNote
	text += ". " + strings.Join(lines, "; ") + "." + slowNote + chargeSaidNote
	if strings.EqualFold(stripUsage(action), "Multiattack") {
		for _, a := range actions {
			if strings.EqualFold(stripUsage(a.Name), "Multiattack") {
				if extra := multiattackExtraText(a.Desc); extra != "" {
					if declaredSubstituteUsed(r, a.Desc, actions) {
						// the validated declaration exercised the substitute: it resolved above, so its
						// sentence is no longer an unautomated option for the GM.
						extra = strings.Trim(strings.TrimSpace(replaceAttackSentenceRe.ReplaceAllString(extra, "")), " .")
					}
					if extra != "" {
						text += " [GM, not automated: " + extra + "]"
					}
				}
			}
		}
	}
	// the non-attack actions the Multiattack lists ("uses Antennae twice"), resolved as many times as the text says
	text += multiattackUses(r, campaignID, attackerID, attackerName, action, actions, target, apply)
	info := map[string]interface{}{"attacks": len(chosen), "hits": hits, "damage": totalDamage, "applied": apply && found}
	if found {
		info["target"] = tname
	}
	return text, info, true
}

// allRangedAttacks: every chosen attack is a Ranged attack (no melee).
func allRangedAttacks(chosen []monsterActionRow) bool {
	if len(chosen) == 0 {
		return false
	}
	for _, a := range chosen {
		if meleeRe.MatchString(a.Desc) && !rangedOnlyRe.MatchString(a.Desc) {
			return false
		}
	}
	return true
}

// hitOrMissNote tells the GM about a "Hit or Miss:" effect of an attack (Salamander Flame Spear, Solar Flying Sword: the weapon's effect
// whether the attack hits or not). The server rolls the attack and, on a hit, the target's own saving throw; the creatures around the target and the
// effect on a miss are the GM's, so the reply says so instead of dropping the text.
func hitOrMissNote(desc string, hit bool) string {
	i := strings.Index(desc, "Hit or Miss:")
	if i < 0 {
		return ""
	}
	text := strings.TrimSpace(desc[i+len("Hit or Miss:"):])
	if hit {
		return " [GM, not automated: Hit or Miss effect for the other creatures it reaches (the target's own save is rolled below): " + text + "]"
	}
	return " [GM, not automated: Hit or Miss effect applies on a miss too: " + text + "]"
}

// stopOrUses: every attack of the plan was out of range, so none was rolled; a Multiattack's listed uses ("and uses Shriek twice") are no
// attacks and still run, and only with none is it a stop (stopAttack: a refusal, nothing spent).
func stopOrUses(r *http.Request, campaignID, attackerID int, attackerName, action string, actions []monsterActionRow, target string, apply bool,
	text string, info map[string]interface{}) (string, map[string]interface{}, bool) {
	if uses := multiattackUses(r, campaignID, attackerID, attackerName, action, actions, target, apply); uses != "" {
		info["refused"] = false
		return text + uses, info, true
	}
	return stopAttack(r, text, info)
}
