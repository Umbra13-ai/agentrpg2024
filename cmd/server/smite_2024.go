package main

// A smite (SRD 5.2.1 Divine Smite, Searing Smite, Shining Smite; owner, Nov 30): a spell cast "immediately after hitting a target with a Melee
// weapon or an Unarmed Strike" whose dice are "extra ... damage from the attack". The player names it in the attack's words ("smite", "divine
// smite 2", "searing smite", "shining smite at 3rd level", "smite free" for Paladin's Smite), and the server casts it on the hit: this file is
// the one owner, for every smite. Which spells are smites is read from their casting time (smiteCastRe), never a list of names; the dice are
// the spell data's at the slot (damage_at_slot_level), with the die its text adds against a creature type ("increases by 1d8 if the target is
// a Fiend or an Undead": smiteTypeBonusRe), doubled on a Critical Hit (they are the attack's damage). What the spell does after the hit
// (Searing Smite's burning, Shining Smite's light and Advantage) is a lasting effect the GM runs: an open item (handOverToGM).

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

var (
	smiteCastRe      = regexp.MustCompile(`(?i)immediately after hitting (?:a target|a creature) with a Melee weapon or an Unarmed Strike`)
	smiteTypeBonusRe = regexp.MustCompile(`(?i)increases by (\d+d\d+) if the target is an? ([A-Za-z]+)(?: or an? ([A-Za-z]+))?`)
	smiteSlotRe      = regexp.MustCompile(`smite (?:at |with |using )?(?:a )?(?:level )?(\d)(?:st|nd|rd|th)?\b`)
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
	if !strings.Contains(low, "smite") {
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

// smiteRefusal: why the character can't cast this smite now, in the refusal form ("" when it can). Checked before anything is spent.
func smiteRefusal(charID int, sp SRDSpell, slot int, melee, free bool) string {
	if why := smiteProblem(charID, sp, slot, melee, free); why != "" {
		return featureRefusal(sp.Name, why)
	}
	return ""
}

// smiteProblem: what stands in the way of the smite ("" when nothing does).
func smiteProblem(charID int, sp SRDSpell, slot int, melee, free bool) string {
	if !melee {
		return sp.Name + " is cast after a hit with a Melee weapon or an Unarmed Strike"
	}
	if free {
		if game.Slug(sp.Name) != "divine-smite" {
			return "Paladin's Smite casts Divine Smite only"
		}
		_, why := freeSmiteAvailable(charID)
		return why
	}
	if !spellsHeld(charID)[game.Slug(sp.Name)] {
		return sp.Name + " isn't among your prepared spells"
	}
	if slot < sp.Level {
		return fmt.Sprintf("%s needs a spell slot of level %d or higher", sp.Name, sp.Level)
	}
	if why := slotAlreadyUsedThisTurn(charID, sp.Name); why != "" {
		return why // a spell: one spell slot per turn
	}
	return ""
}

// spendSmite spends the smite's slot (or Paladin's Smite) in one guarded step (resources_2024.go), noted so that a miss gives it back
// (hit_spends.go). It returns why when nothing was left to spend.
func spendSmite(charID int, sp SRDSpell, slot int, free bool) string {
	if free {
		if !useFreeSmite(charID) {
			return featureRefusal("Paladin's Smite", "you already cast Divine Smite without a spell slot; finish a Long Rest to do it again")
		}
		notePendingSpend(charID, func(p *pendingSpend) { p.FreeSmite = true })
		return ""
	}
	var class string
	var level int
	db.QueryRow("SELECT class, level FROM characters WHERE id = $1", charID).Scan(&class, &level)
	if !spendSlot(charID, class, level, slot) {
		return featureRefusal(sp.Name, fmt.Sprintf("no %s level spell slot remaining", ordinal(slot)))
	}
	notePendingSpend(charID, func(p *pendingSpend) { p.SmiteSlot = slot })
	markSlotUsedThisTurn(charID)
	return ""
}

// smiteOnHit casts the smite the attack's words ask for on its hit: the checks, the slot, the damage added to *dmg (and its type as the hit's
// rider), the lasting rest handed to the GM. It returns the note of the attack's reply ("" when the words ask for none).
func smiteOnHit(lobby, charID int, description string, melee, crit bool, dmg *int) string {
	sp, slot, ok := smiteAsked(description)
	if !ok {
		return ""
	}
	free := wantsFreeSmite(description)
	if why := smiteRefusal(charID, sp, slot, melee, free); why != "" {
		return " [" + why + "; the hit stands]"
	}
	if why := spendSmite(charID, sp, slot, free); why != "" {
		return " [" + why + "; the hit stands]"
	}
	monsterLobby, target, _ := attackedMonster(charID) // the creature attacked, never a character named in the words (R8)
	extra, shown := smiteRoll(sp, slot, monsterLobby, target, crit)
	*dmg += extra
	dtype := strings.ToLower(sp.DamageType)
	addRider(charID, dtype, extra)
	note := fmt.Sprintf(" (+%d %s, %s %s)", extra, sp.Name, shown, dtype)
	if strings.EqualFold(game.Slug(sp.Name), "divine-smite") {
		note += smiteOfProtection(lobby, charID)
	}
	return note + smiteLasting(lobby, charID, target, sp)
}

// smiteLasting: what a smite does after its hit, beyond the damage, is the GM's while it lasts (an open item with the spell's words).
func smiteLasting(lobby, charID, target int, sp SRDSpell) string {
	parts := strings.SplitN(sp.Description, ". ", 2)
	if len(parts) < 2 || strings.TrimSpace(parts[1]) == "" {
		return ""
	}
	rest := strings.TrimSpace(parts[1])
	h := gmHandover{Lobby: lobby, Targets: []int{target}, Kind: "spell", Entry: sp.Name, Title: sp.Name + " on the creature hit", Detail: rest, EndKind: endRounds, Rounds: 10}
	if strings.HasPrefix(strings.ToLower(sp.Duration), "concentration") {
		h.EndKind, h.EndKey = endConcentration, game.Slug(sp.Name)
	}
	if target == 0 {
		h.Targets = nil
	}
	handOverToGM(h)
	return " [" + sp.Name + " goes on: " + rest + " The GM runs it.]"
}
