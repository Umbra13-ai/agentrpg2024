package main

// A smite (SRD 5.2.1 Divine Smite, Searing Smite, Shining Smite; owner, Nov 30): a spell cast "immediately after hitting a target with a Melee
// weapon or an Unarmed Strike" whose dice are "extra ... damage from the attack". The player names it in the attack's words ("smite", "divine
// smite 2", "searing smite", "shining smite at 3rd level", "smite free" for Paladin's Smite), and the server casts it on the hit: this file is
// the one owner, for every smite. The attack only plans it (planSmite: its checks, nothing spent); the hit, once settled, casts it
// (castPlannedSmite: the slot or Paladin's Smite and the Bonus Action in one guarded step, the dice, its Concentration, what it hands
// the GM). A miss casts nothing, so nothing has to be given back (code review N14). Which spells are smites is read from their casting time (smiteCastRe), never a list of names; the dice are
// the spell data's at the slot (damage_at_slot_level), with the die its text adds against a creature type ("increases by 1d8 if the target is
// a Fiend or an Undead": smiteTypeBonusRe), doubled on a Critical Hit (they are the attack's damage). What the spell does after the hit
// (Searing Smite's burning, Shining Smite's light and Advantage) is a lasting effect the GM runs: an open item (handOverToGM).

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/agentrpg/agentrpg/game"
)

var (
	smiteCastRe      = regexp.MustCompile(`(?i)immediately after hitting (?:a target|a creature) with a Melee weapon or an Unarmed Strike`)
	smiteTypeBonusRe = regexp.MustCompile(`(?i)increases by (\d+d\d+) if the target is an? ([A-Za-z]+)(?: or an? ([A-Za-z]+))?`)
	smiteSlotRe      = regexp.MustCompile(`smite (?:at |with |using )?(?:a )?(?:level )?(\d)(?:st|nd|rd|th)?\b`)
	// a smite the words decline ("I attack without smite", "no smite", "don't smite"): a negation before the word in its clause (code review N1)
	smiteDeclinedRe = regexp.MustCompile(`\b(?:no|not|without|don't|dont|never|skip|skipping|hold|holding)\b[^.;,!?]{0,24}\bsmite`)
)

// isSmite: the spell is cast right after a melee hit and adds its dice to it.
func isSmite(sp SRDSpell) bool { return smiteCastRe.MatchString(sp.CastingTime) }

// smiteSpells: every smite in the spell data, the longest name first (so "searing smite" is read before "smite").
func smiteSpells() []SRDSpell {
	var out []SRDSpell
	for _, sp := range srdSpellsMemory {
		if isSmite(sp) {
			out = append(out, sp)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return len(out[i].Name) > len(out[j].Name) || len(out[i].Name) == len(out[j].Name) && out[i].Name < out[j].Name
	})
	return out
}

// smiteAsked: the smite the attack's words ask for (a smite named whole, else Divine Smite for a bare "smite") and its slot (the level
// asked, else the spell's own level). ok is false when the words ask for none.
func smiteAsked(description string) (sp SRDSpell, slot int, ok bool) {
	low := strings.ToLower(description)
	if !strings.Contains(low, "smite") || smiteDeclinedRe.MatchString(low) {
		return SRDSpell{}, 0, false
	}
	for _, s := range smiteSpells() {
		if strings.Contains(low, strings.ToLower(s.Name)) {
			sp, ok = s, true
			break
		}
	}
	if !ok {
		sp, ok = srdSpellsMemory["divine-smite"]
		if !ok {
			return SRDSpell{}, 0, false
		}
	}
	slot = sp.Level
	if m := smiteSlotRe.FindStringSubmatch(low); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil && n >= 1 && n <= 9 {
			slot = n
		}
	}
	return sp, slot, true
}

// smiteRoll: the smite's damage on its hit and the dice as rolled ("3d8 + 1d8 Fiend/Undead").
func smiteRoll(sp SRDSpell, slot, lobby, target int, crit bool) (int, string) {
	dice := sp.DamageDice
	if d, ok := sp.DamageAtSlotLevel[strconv.Itoa(slot)]; ok {
		dice = d
	}
	dmg, shown := game.RollDamage(dice, crit), critDice(dice, crit)
	if m := smiteTypeBonusRe.FindStringSubmatch(sp.Description); m != nil && target < 0 {
		for _, t := range creatureTypeWords(monsterTypeOf(lobby, target)) {
			if strings.EqualFold(t, m[2]) || (m[3] != "" && strings.EqualFold(t, m[3])) {
				dmg += game.RollDamage(m[1], crit)
				shown += " + " + critDice(m[1], crit) + " (" + t + ")"
				break
			}
		}
	}
	return dmg, shown
}

// smitePlan: the smite an attack asked for, checked and waiting for the hit (nothing spent).
type smitePlan struct {
	sp   SRDSpell
	slot int
	free bool
}

var plannedSmites sync.Map // character id -> smitePlan: the attack's smite, cast by castPlannedSmite on the settled hit

// planSmite reads the smite the attack's words ask for and checks it before anything is spent: a refusal is the reply's note (the attack
// goes on) and nothing is planned. "" when the words ask for none or the smite is planned.
func planSmite(charID int, description string, melee bool) string {
	plannedSmites.Delete(charID)
	sp, slot, ok := smiteAsked(description)
	if !ok {
		return ""
	}
	free := wantsFreeSmite(description)
	if free {
		slot = sp.Level // Paladin's Smite casts Divine Smite at its own level, never at a slot it doesn't spend (code review N2)
	}
	if why := smiteProblem(charID, sp, slot, melee, free); why != "" {
		return " [" + featureRefusal(sp.Name, why) + "; the attack goes on]"
	}
	plannedSmites.Store(charID, smitePlan{sp, slot, free})
	return ""
}

// dropPlannedSmite: the attack missed or ended without a hit: its smite is not cast, and nothing was spent.
func dropPlannedSmite(charID int) { plannedSmites.Delete(charID) }

// smiteProblem: what stands in the way of the smite ("" when nothing does): the rules, then a trial of its spend (the same guarded step
// the cast takes, rolled back), so a refusal is known before the attack and the cast doesn't find it out after the hit.
func smiteProblem(charID int, sp SRDSpell, slot int, melee, free bool) string {
	if !melee {
		return sp.Name + " is cast after a hit with a Melee weapon or an Unarmed Strike"
	}
	if free {
		if game.Slug(sp.Name) != "divine-smite" {
			return "Paladin's Smite casts Divine Smite only"
		}
		if _, why := freeSmiteAvailable(charID); why != "" {
			return why
		}
	} else {
		if !spellsHeld(charID)[game.Slug(sp.Name)] {
			return sp.Name + " isn't among your prepared spells"
		}
		if slot < sp.Level {
			return fmt.Sprintf("%s needs a spell slot of level %d or higher", sp.Name, sp.Level)
		}
		if why := slotAlreadyUsedThisTurn(charID, sp.Name); why != "" {
			return why // a spell: one spell slot per turn
		}
	}
	cost, ref := featureTurnCost(charID, "bonus_cast") // every smite is a spell cast as a Bonus Action (code review N3)
	if ref != nil {
		return ref.Msg
	}
	if err := trySmiteSpend(charID, slot, free, cost); err != nil {
		if r, ok := refusedSpend(err); ok {
			return strings.TrimSuffix(r.Msg, ".")
		}
		return "the server could not read your spell slots"
	}
	return ""
}

// smiteSpendChange: what a smite spends on the locked counts: Paladin's Smite's use, or one slot of its level (slotSpendChange).
func smiteSpendChange(charID, slot int, free bool) func(*spent) error {
	if free {
		return func(s *spent) error { return s.spend("paladins_smite", 1, 1) }
	}
	var class string
	var level int
	db.QueryRow("SELECT class, level FROM characters WHERE id = $1", charID).Scan(&class, &level)
	return slotSpendChange(charID, class, level, slot, fmt.Sprintf("no %s level spell slot remaining", ordinal(slot)))
}

// trySmiteSpend runs the smite's spend and its Bonus Action in a transaction that is rolled back: the check of castPlannedSmite's spend.
func trySmiteSpend(charID, slot int, free bool, cost turnCost) error {
	change := smiteSpendChange(charID, slot, free) // reads the class before the transaction opens (code review Dec 10, finding 5)
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, _, err := changeSpentTx(tx, charID, change); err != nil {
		return err
	}
	return cost.spendIn(tx, charID)
}

// castPlannedSmite casts the attack's planned smite on its settled hit at target (a monster's negative combat id, a character's id, or 0
// when the GM judges the hit): the slot or Paladin's Smite with the Bonus Action in one guarded step, the dice (doubled on a Critical
// Hit), Concentration for a spell that needs it, and what it does after the hit handed to the GM. It returns the damage as a hit rider
// (nil when nothing was cast) and the reply's note.
func castPlannedSmite(lobby, charID, target int, crit bool) (*hitRider, string) {
	v, ok := plannedSmites.LoadAndDelete(charID)
	if !ok {
		return nil, ""
	}
	p := v.(smitePlan)
	cost, ref := featureTurnCost(charID, "bonus_cast")
	if ref != nil {
		return nil, " [" + featureRefusal(p.sp.Name, ref.Msg) + "; the hit stands]"
	}
	if _, _, err := spendWithTurn(charID, cost, smiteSpendChange(charID, p.slot, p.free)); err != nil {
		return nil, " [" + spendText(err, p.sp.Name) + "; the hit stands]"
	}
	if !p.free {
		markSlotUsedThisTurn(charID)
	}
	typeLobby := 0 // a creature type is read only for a monster hit (Divine Smite's Fiend or Undead die)
	if target < 0 {
		typeLobby = lobby
	}
	extra, shown := smiteRoll(p.sp, p.slot, typeLobby, target, crit)
	r := &hitRider{Name: p.sp.Name, Dice: shown, Damage: extra, Type: strings.ToLower(p.sp.DamageType)}
	if p.sp.Concentration {
		startConcentration(charID, p.sp.Name) // the one way a character starts Concentration (code review N7)
	}
	note := ""
	if strings.EqualFold(game.Slug(p.sp.Name), "divine-smite") {
		note += smiteOfProtection(lobby, charID)
	}
	return r, note + smiteLasting(lobby, charID, target, p.sp)
}

// smiteLasting: what a smite does after its hit, beyond the damage, is the GM's while it lasts: an open item from the caster with the
// spell's words, for the spell's duration or its Concentration. An instantaneous smite (Divine Smite) leaves nothing (code review N11).
func smiteLasting(lobby, charID, target int, sp SRDSpell) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(sp.Duration)), "instantaneous") {
		return ""
	}
	parts := strings.SplitN(sp.Description, ". ", 2)
	if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
		return ""
	}
	rest := strings.TrimSpace(parts[1])
	h := gmHandover{Lobby: lobby, Source: charID, Targets: []int{target}, Kind: "spell", Entry: sp.Name, Title: sp.Name + " on the creature hit",
		Detail: rest, EndKind: endRounds, Rounds: spellDurationRounds(sp.Duration)}
	if sp.Concentration {
		h.EndKind, h.EndKey = endConcentration, game.Slug(sp.Name)
	}
	if target == 0 {
		h.Targets = nil
	}
	handOverToGM(h)
	return " [" + sp.Name + " goes on: " + rest + " The GM runs it.]"
}
