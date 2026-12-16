package main

// The one owner of a character's Hit Points (audit AUD-06, findings C-3, C-4 and B-1). Every change to characters.hp (damage,
// healing, a drop to 0 and what stops it, death, a return to life, a set value, a change of the maximum) goes through a function
// in this file. Each reads the character's values with the row locked (SELECT ... FOR NO KEY UPDATE), asks game.TakeDamage, game.Heal or
// a Vitals method what they become (game/hit_points.go: the rule itself) and writes the answer in the same transaction, so two
// changes at once are both counted. Before Nov 15 2026 about 55 statements in 26 files read Hit Points, computed in Go and wrote
// an absolute value without a lock: ten 1-point hits sent at once took 12 Hit Points to 10. Many skipped the rules that come
// with a change: Lay on Hands, Divine Spark and Land's Aid healed a dying character without resetting its Death Saving Throws (one
// died against the rules); the GM's area spells and falling damage skipped Temporary Hit Points, damage at 0 Hit Points, Instant
// Death and Concentration; the Concentration DC was half the damage before resistance.
//
// Work that reads or writes other rows (resistances, Warding Bond, the save that Relentless Rage rolls) is done outside the
// transaction: before it (what the damage is) or after it (what the change sets off). Inside, only the transaction is used
// (CLAUDE.md: never db inside a transaction).

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/agentrpg/agentrpg/game"
	"sync"
)

// vitalsColumns are the columns game.Vitals holds, in its order (readVitals, writeVitals).
const vitalsColumns = `hp, max_hp, COALESCE(temp_hp,0), COALESCE(death_save_successes,0), COALESCE(death_save_failures,0),
	COALESCE(is_stable,false), COALESCE(is_dead,false)`

// lockVitals reads a character's Hit Point values in tx with the row locked until the transaction ends.
func lockVitals(tx *sql.Tx, charID int) (game.Vitals, error) {
	var v game.Vitals
	err := tx.QueryRow(`SELECT `+vitalsColumns+` FROM characters WHERE id = $1 FOR NO KEY UPDATE`, charID).
		Scan(&v.HP, &v.Max, &v.Temp, &v.Successes, &v.Failures, &v.Stable, &v.Dead)
	return v, err
}

// readVitals reads them without a lock (for a reply).
func readVitals(q rowQuerier, charID int) (game.Vitals, error) {
	var v game.Vitals
	err := q.QueryRow(`SELECT `+vitalsColumns+` FROM characters WHERE id = $1`, charID).
		Scan(&v.HP, &v.Max, &v.Temp, &v.Successes, &v.Failures, &v.Stable, &v.Dead)
	return v, err
}

func writeVitals(q execer, charID int, v game.Vitals) error {
	_, err := q.Exec(`UPDATE characters SET hp = $1, temp_hp = $2, death_save_successes = $3, death_save_failures = $4, is_stable = $5,
		is_dead = $6 WHERE id = $7`, v.HP, v.Temp, v.Successes, v.Failures, v.Stable, v.Dead, charID)
	return err
}

// changeVitals is the one transaction every change runs in: the row locked, change computes the new values from the current
// ones (and may use tx for a row of its own, as Death Ward does), and they are written when they differ.
func changeVitals(charID int, change func(tx *sql.Tx, v game.Vitals) (game.Vitals, error)) (before, after game.Vitals, err error) {
	tx, err := db.Begin()
	if err != nil {
		return before, after, err
	}
	defer tx.Rollback()
	if before, err = lockVitals(tx, charID); err != nil {
		return before, before, err
	}
	if after, err = change(tx, before); err != nil {
		return before, before, err
	}
	if after != before {
		if err = writeVitals(tx, charID, after); err != nil {
			return before, before, err
		}
	}
	return before, after, tx.Commit()
}

// ---------------------------------------------------------------- damage

// hpPart is damage of one type.
type hpPart struct {
	Amount int
	Type   string
}

// hpHit is one source of damage to a character: one hit or one effect, in one or more damage types. It makes one Concentration
// save (its DC from the whole damage taken) and, at 0 Hit Points, one Death Saving Throw failure (two from a Critical Hit).
type hpHit struct {
	Parts    []hpPart
	Critical bool // a Critical Hit: two failures at 0 Hit Points
	Raw      bool // can't be reduced in any way (Overchannel): no resistance, immunity or reduction
	NoBond   bool // a Warding Bond's shared damage (not shared again)
	// Sent by a caller that applies one source in several requests (POST /characters/{id}/damage): the whole damage for the
	// Concentration DC, no save for the later parts, and no second failure at 0 Hit Points.
	ConcentrationDamage int
	SkipConcentration   bool
	SameHit             bool
	KnockOut            bool // a melee attack meant to knock the character out: 1 Hit Point and Unconscious instead of 0 (SRD-GL-KnockingOutACreature-1)
}

// oneHit is damage of one type.
func oneHit(amount int, dtype string) hpHit {
	return hpHit{Parts: []hpPart{{amount, strings.ToLower(dtype)}}}
}

// hpDamage is what a hit did: the rule's result, the damage after resistances, and the reply (view) the damage request answers.
type hpDamage struct {
	game.DamageResult
	Name   string
	Dealt  int            // after resistance, immunity and reductions; before Temporary Hit Points
	ByType map[string]int // Dealt by damage type (a typed Hit Point maximum drain: "the Acid damage taken", hp_max_drain_2024.go)
	Status string         // damaged, unconscious, dead, INSTANT_DEATH, already_dead, death_ward, relentless_rage ...
	Down   bool           // the character went from above 0 Hit Points to 0 with this hit (dying or dead)
	view   map[string]interface{}
}

// View is the reply of POST /characters/{id}/damage.
func (d hpDamage) View() map[string]interface{} { return d.view }

// Sentence is the clause other replies show: "takes 7 fire damage (now 5 HP) [Concentration: ...]".
func (d hpDamage) Sentence(dtype string) string {
	text := fmt.Sprintf("takes %d %s damage (now %d HP)", d.Dealt, dtype, d.After.HP)
	if c, ok := d.view["concentration"].(string); ok {
		text += " [" + c + "]"
	}
	return text
}

// dropRescue is a feature that acts when a character drops to 0 Hit Points but isn't killed outright: it gives hp > 0 instead.
// failed is said when the feature tried and failed (Relentless Rage's save).
type dropRescue struct {
	status, flag, noteKey string
	try                   func(charID, hpBefore, damage, maxHP int) (hp int, note string, ok bool, failed string)
}

// dropRescues, in the order they are tried (Death Ward acts before them, inside the transaction, because it also stops Instant
// Death).
var dropRescues []dropRescue // set in init: its functions reach damageHP again (a fall, a Warding Bond)

func init() {
	dropRescues = []dropRescue{
		{"relentless_rage", "relentless_rage", "class_feature_note", func(id, hp, dmg, max int) (int, string, bool, string) {
			n, used, msg := checkRelentlessRage(id, hp, dmg, max)
			if used {
				return n, msg, true, ""
			}
			return 0, "", false, msg
		}},
		{"relentless_endurance", "relentless_endurance", "racial_feature_note", func(id, hp, dmg, max int) (int, string, bool, string) {
			n, used, msg := checkRelentlessEndurance(id, hp, dmg, max)
			return n, msg, used, ""
		}},
		{"gift_of_the_protectors", "", "", func(id, _, _, _ int) (int, string, bool, string) {
			note := giftOfTheProtectors(id)
			return 1, note, note != "", ""
		}},
		{"lycanthropy", "lycanthropy", "curse_note", lycanthropyRescue}, // the curse of lycanthropy (lycanthropy_2024.go)
	}
}

// damageHP deals a hit to a character: resistances and reductions, Temporary Hit Points, Hit Points, and what the SRD makes of
// the result (dying, Death Saving Throw failures, Instant Death, Death Ward, Relentless Rage and Endurance, Concentration).
// The error is the database's (sql.ErrNoRows: no such character).
func damageHP(charID int, hit hpHit) (hpDamage, error) {
	d := hpDamage{view: map[string]interface{}{}}
	if err := db.QueryRow(`SELECT name FROM characters WHERE id = $1`, charID).Scan(&d.Name); err != nil {
		return d, err
	}
	original, dealt := 0, 0
	var resisted []string
	d.ByType = map[string]int{}
	for _, p := range hit.Parts {
		original += p.Amount
		n := d.reduce(charID, p, hit.Raw, &resisted)
		dealt += n
		d.ByType[strings.ToLower(p.Type)] += n
	}
	d.Dealt = dealt
	d.view["original_damage"] = original
	d.view["damage_dealt"] = dealt
	if len(resisted) > 0 {
		d.view["resistances_applied"] = resisted
	}
	if dealt > 0 {
		cloakTakesDamage(charID) // the Cloak of Displacement stops until the start of the wearer's next turn (F113)
		if note := wakeOnDamage(lobbyOfChar(charID), charID, d.Name); note != "" {
			d.view["woke_up"] = note // Hypnotic Pattern, Sleep
		}
		if !hit.NoBond {
			if note := wardingBondShare(charID, dealt); note != "" { // its caster takes the same damage (buff_spells_2024.go)
				d.view["warding_bond"] = strings.TrimSpace(note)
			}
		}
	}

	ward, _ := charBuff(charID, "death_ward") // read here; spent inside the transaction, so two hits can't both use it
	var concentrating, wildShape string
	wardUsed, knockedOut := false, false
	_, _, err := changeVitals(charID, func(tx *sql.Tx, v game.Vitals) (game.Vitals, error) {
		if err := tx.QueryRow(`SELECT COALESCE(concentrating_on,''), COALESCE(wild_shape_form,'') FROM characters WHERE id = $1`, charID).
			Scan(&concentrating, &wildShape); err != nil {
			return v, err
		}
		d.DamageResult = game.TakeDamage(v, dealt, hit.Critical, hit.SameHit)
		if hit.KnockOut && d.FromAboveZero() { // "you can instead reduce the creature to 1 Hit Point" (SRD-GL-KnockingOutACreature-1)
			d.DamageResult, knockedOut = d.Instead(1), true
		} else if d.FromAboveZero() && ward.ID > 0 { // Death Ward: 1 Hit Point instead of 0, and the spell ends
			res, err := tx.Exec(`DELETE FROM spell_effects WHERE id = $1`, ward.ID)
			if err != nil {
				return v, err
			}
			if n, _ := res.RowsAffected(); n == 1 {
				d.DamageResult, wardUsed = d.Instead(1), true
			}
		}
		return d.After, nil
	})
	if err != nil {
		return d, err
	}
	if d.Absorbed > 0 {
		d.view["temp_hp_absorbed"] = d.Absorbed
	}
	if knockedOut { // Unconscious until it regains any Hit Points or first aid wakes it (SRD-GL-KnockingOutACreature-2/3)
		applyCondition(lobbyOfChar(charID), charID, "unconscious", knockedOutSource, 600, "", 0)
		d.view["knocked_out"] = d.Name + " is knocked out: 1 Hit Point and Unconscious (until it regains Hit Points, or first aid: a DC 10 Wisdom (Medicine) check)"
	}
	d.describe(wardUsed)
	if d.Outcome == game.DroppedToZero {
		d.rescue(charID)
	}
	d.Down = d.Before.HP > 0 && (d.After.HP <= 0 || d.After.Dead)
	if d.Down {
		d.afterDown(charID)
	}
	if d.Before.HP > 0 { // damage at 0 Hit Points: these ended when the character dropped
		if note := polymorphTempGone(charID); note != "" {
			d.view["polymorph_ended"] = note // the beast's Temporary Hit Points are gone (spells_more_2024.go)
		} else if wildShape != "" && !d.Down {
			if note := endWildShapeIfDown(charID); note != "" {
				d.view["wild_shape_ended"] = note
			}
		}
		if concentrating != "" && d.After.HP > 0 && !d.After.Dead && dealt > 0 && !hit.SkipConcentration {
			d.concentration(charID, concentrating, max(dealt, hit.ConcentrationDamage))
		}
	}
	d.view["hp"], d.view["max_hp"], d.view["temp_hp"] = d.After.HP, d.After.Max, d.After.Temp
	return d, nil
}

// reduce is one part of a hit after what changes damage before it is taken: resistance, vulnerability and immunity
// (applyDamageResistance), fire underwater, the Ring of Warmth and the Resistance cantrip. raw damage is taken as it is.
func (d *hpDamage) reduce(charID int, p hpPart, raw bool, resisted *[]string) int {
	n := p.Amount
	if raw || n <= 0 {
		return max(n, 0)
	}
	if mod := applyDamageResistance(charID, n, p.Type); mod.WasHalved {
		n = mod.FinalDamage
		*resisted = append(*resisted, mod.Resistances...)
	} else if u, ok := underwaterFire(lobbyOfChar(charID), p.Type, n); ok {
		n = u
		*resisted = append(*resisted, "fire (underwater)")
	}
	if cut, note := ringOfWarmth(charID, p.Type); cut > 0 { // Ring of Warmth: Cold damage 2d8 less (F204)
		n = max(0, n-cut)
		d.view["ring_of_warmth"] = note
	}
	if cut, note := resistanceSpellReduction(charID, p.Type); cut > 0 { // the Resistance cantrip: 1d4 less, once per turn
		n = max(0, n-cut)
		d.view["resistance_spell"] = note
	}
	return n
}

// describe sets the status and the message of the rule's outcome.
func (d *hpDamage) describe(wardUsed bool) {
	plural := map[bool]string{true: "s", false: ""}
	switch d.Outcome {
	case game.AlreadyDead:
		d.Status = "already_dead"
	case game.InstantDeath:
		d.Status = "INSTANT_DEATH"
		if d.Before.HP <= 0 {
			d.view["message"] = "Damage at 0 Hit Points equal to the Hit Point maximum or more: the character dies."
		} else {
			d.view["message"] = "Massive damage: the damage left after reaching 0 Hit Points equals or exceeds the Hit Point maximum - instant death!"
		}
	case game.SameHitAtZero:
		d.Status = "unconscious"
	case game.FailedAtZero:
		d.Status = "unconscious"
		d.view["death_save_failures"] = d.After.Failures
		d.view["message"] = fmt.Sprintf("Damage at 0 Hit Points: %d Death Saving Throw failure%s (%d of 3); the character isn't Stable.", d.FailuresAdded, plural[d.FailuresAdded > 1], d.After.Failures)
	case game.DiedAtZero:
		d.Status = "dead"
		d.view["death_save_failures"] = d.After.Failures
		d.view["message"] = fmt.Sprintf("Damage at 0 Hit Points: %d Death Saving Throw failure%s (%d in all). The character dies.", d.FailuresAdded, plural[d.FailuresAdded > 1], d.After.Failures)
	case game.DroppedToZero:
		d.Status = "unconscious"
		d.view["message"] = "Dropped to 0 HP - unconscious and making death saves"
	default:
		d.Status = "damaged"
		if wardUsed {
			d.Status = "death_ward"
			d.view["message"] = "Death Ward: instead of dropping to 0 Hit Points you drop to 1, and the spell ends."
		}
	}
	d.view["status"] = d.Status
}

// rescue tries the features that keep a character who dropped to 0 Hit Points (and wasn't killed outright) above 0. They roll
// saves and spend uses on other rows, so they run after the drop is written; the Hit Points they give are written only while the
// character is still at 0 and alive (rescueFromZero).
func (d *hpDamage) rescue(charID int) {
	for _, r := range dropRescues {
		hp, note, ok, failed := r.try(charID, d.Before.HP, d.ToHP, d.Before.Max)
		if failed != "" && r.flag != "" {
			d.view[r.flag+"_failed"] = true
			d.view[r.noteKey] = failed
		}
		if !ok {
			continue
		}
		if after, done := rescueFromZero(charID, hp); done {
			d.After, d.Outcome, d.Status = after, game.Damaged, r.status
			d.view["status"], d.view["message"] = r.status, note
			if r.flag != "" {
				d.view[r.flag] = true
				d.view[r.noteKey] = note
			}
		}
		return
	}
}

// rescueFromZero gives a character at 0 Hit Points (alive) hp Hit Points instead: not healing, so nothing stops it.
func rescueFromZero(charID, hp int) (game.Vitals, bool) {
	done := false
	_, after, err := changeVitals(charID, func(_ *sql.Tx, v game.Vitals) (game.Vitals, error) {
		if !v.Dying() {
			return v, nil
		}
		done = true
		return v.SetHP(hp), nil
	})
	return after, err == nil && done
}

// afterDown: what dropping to 0 Hit Points (or dying) ends: Concentration (Unconscious), the Warding Bonds the character holds,
// its Gaseous Form and its Wild Shape.
func (d *hpDamage) afterDown(charID int) {
	for k, v := range characterDown(charID) {
		d.view[k] = v
	}
}

// characterDown ends what a character's drop to 0 Hit Points ends, and returns the notes for a reply.
func characterDown(charID int) map[string]interface{} {
	notes := map[string]interface{}{}
	breakConcentration(charID) // Unconscious ends it (concentration_start_2024.go)
	endWardingBondsOf(charID)  // a Warding Bond ends when its caster drops to 0 Hit Points
	if n, _ := db.Exec(`DELETE FROM spell_effects WHERE target_id = $1 AND kind = 'gaseous_form'`, charID); n != nil {
		if c, _ := n.RowsAffected(); c > 0 {
			notes["gaseous_form_ended"] = "Gaseous Form ends: the creature dropped to 0 Hit Points."
		}
	}
	if note := endWildShapeIfDown(charID); note != "" {
		notes["wild_shape_ended"] = note // 0 Hit Points: Unconscious, so Incapacitated; the druid's own scores and AC come back
	}
	// Unconscious: the creature drops whatever it's holding and falls Prone (SRD 5.2.1 Rules Glossary, Unconscious). The Prone is a
	// record, so it stays when healing ends the Unconscious and the character must stand (SRD-GL-Unconscious-2, -3; it used to follow
	// from the Hit Points only and went with the heal).
	var lobby int
	db.QueryRow(`SELECT COALESCE(lobby_id, 0) FROM characters WHERE id = $1`, charID).Scan(&lobby)
	if r := addCondition(lobby, charID, condAdd{Condition: "prone", Source: "0 Hit Points"}); r.Added {
		notes["prone_note"] = characterNameOf(charID) + " falls Prone and stays Prone when healed, until standing up (half its Speed)."
	}
	if dropped := dropHeldItems(charID); len(dropped) > 0 {
		notes["dropped_items"] = dropped
		notes["drop_note"] = characterNameOf(charID) + " drops what it was holding: picking it up again is its object interaction."
	}
	return notes
}

// concentration rolls the Constitution save damage calls for (F55), its DC from the damage taken after resistance (C-3).
func (d *hpDamage) concentration(charID int, spell string, taken int) {
	if relentlessHunter(charID, spell) { // Ranger level 13: damage can't break Hunter's Mark
		return
	}
	cs, held, dc, ok := concentrationSave(charID, taken) // the Concentration owner (concentration_start_2024.go)
	if !ok {
		return
	}
	spell = held
	d.view["concentration_dc"] = dc
	d.view["concentrating_on"] = spell
	d.view["concentration_save"] = cs.Total
	d.view["concentration_kept"] = cs.Success
	if cs.Success {
		d.view["concentration"] = fmt.Sprintf("Concentration: %s; %s goes on.", cs.Line(characterNameOf(charID)), spell)
		return
	}
	d.view["concentration"] = fmt.Sprintf("Concentration: %s; %s ends.", cs.Line(characterNameOf(charID)), spell)
}

// ---------------------------------------------------------------- healing

type healSpec struct {
	ceilingHalf  bool // Preserve Life: not above half the Hit Point maximum
	onlyAtZero   bool // only a character at 0 Hit Points (Aura of Life, a natural 20 on a Death Saving Throw, a Stable creature's rest)
	onlyBloodied bool // only a Bloodied character (Survivor)
	giveBack     bool // damage undone, not Hit Points regained (Shield, Stone's Endurance): the Sword of Wounding doesn't stop it
	// alongside: a write that stands or falls with the healing, in its transaction (a Hit Point Die spent: review of 05f7818 #10)
	alongside func(tx *sql.Tx) error
}

type healOpt func(*healSpec)

func healUpToHalf() healOpt { return func(s *healSpec) { s.ceilingHalf = true } }

// healAlongside: fn runs in the healing's own transaction; its error undoes both.
func healAlongside(fn func(tx *sql.Tx) error) healOpt { return func(s *healSpec) { s.alongside = fn } }
func healOnlyAtZero() healOpt                         { return func(s *healSpec) { s.onlyAtZero = true } }

// healOnlyBloodied: only a Bloodied character (game.Vitals.Bloodied) heals, decided on the locked row (Survivor).
func healOnlyBloodied() healOpt { return func(s *healSpec) { s.onlyBloodied = true } }

// hpHeal is what healing did.
type hpHeal struct {
	Name          string
	Before, After game.Vitals
	Healed        int  // the Hit Points regained
	Woke          bool // from 0 to above 0: conscious again, Death Saving Throws reset
}

// healHP gives a character amount Hit Points (game.Heal: never above the maximum, nothing for the dead; from 0 the Death Saving
// Throws reset). A creature that can't regain Hit Points (cantRegainHP: a poison's lasting effect, the Sword of Wounding) gets none.
// The error is the database's.
func healHP(charID, amount int, opts ...healOpt) (hpHeal, error) {
	var s healSpec
	for _, o := range opts {
		o(&s)
	}
	var h hpHeal
	if err := db.QueryRow(`SELECT name FROM characters WHERE id = $1`, charID).Scan(&h.Name); err != nil {
		return h, err
	}
	if cant, _ := cantRegainHP(lobbyOfChar(charID), charID); cant && !s.giveBack {
		amount = 0 // can't regain Hit Points: a condition's lasting effect, the Sword of Wounding (condition_lasting_effects_2024.go)
	}
	var err error
	h.Before, h.After, err = changeVitals(charID, func(tx *sql.Tx, v game.Vitals) (game.Vitals, error) {
		if s.alongside != nil {
			if err := s.alongside(tx); err != nil {
				return v, err
			}
		}
		if (s.onlyAtZero && v.HP > 0) || (s.onlyBloodied && !v.Bloodied()) {
			return v, nil
		}
		ceiling := v.Max
		if s.ceilingHalf {
			ceiling = v.Max / 2
		}
		after, healed := game.Heal(v, amount, ceiling)
		h.Healed = healed
		return after, nil
	})
	if err != nil {
		return h, err
	}
	h.Woke = game.Woke(h.Before, h.After)
	hpChanged(charID, h.Before, h.After)
	if h.Healed > 0 && !s.giveBack {
		recordCare(charID, "heal", h.Healed, "") // absent players' free care (absent_players_2024.go)
	}
	if h.After.HP > h.Before.HP {
		wakeKnockedOut(lobbyOfChar(charID), charID) // a knocked-out character that regains any Hit Points wakes (SRD-GL-KnockingOutACreature-3)
	}
	return h, nil
}

// healCharacter is healHP for the callers that show "name regains N (before → after)": the name is "" when there is no such
// character.
func healCharacter(targetID, amount int) (name string, before, after int) {
	h, err := healHP(targetID, amount)
	if err != nil {
		return "", 0, 0
	}
	return h.Name, h.Before.HP, h.After.HP
}

// undoDamage gives back what hits took when they are undone or reduced after they landed (Shield turning hits into misses,
// Stone's Endurance, snaring a missile): hp Hit Points and temp Temporary Hit Points. It isn't healing, so the Sword of Wounding
// doesn't stop it; a character the undone hits killed (alive before them) comes back. With exactly, the values become hp and
// temp (every hit of the turn undone: back to before the first).
func undoDamage(charID, hp, temp int, deadBefore, exactly bool) (game.Vitals, error) {
	before, after, err := changeVitals(charID, func(_ *sql.Tx, v game.Vitals) (game.Vitals, error) {
		if v.Dead && !deadBefore {
			v = v.Revive(0)
		}
		if exactly {
			v = v.SetHP(hp)
			v.Temp = max(temp, 0)
			return v, nil
		}
		v = v.SetHP(max(v.HP, 0) + hp)
		v.Temp = max(v.Temp+temp, 0)
		return v, nil
	})
	if err == nil {
		hpChanged(charID, before, after)
	}
	return after, err
}

// recordDeathSave writes a Death Saving Throw's result (game.Vitals.DeathSave) with the row locked, so damage at 0 Hit Points
// taken at the same moment is counted too. A creature that becomes Stable stays at 0 for 1d4 hours (stableRounds).
func recordDeathSave(charID, natural int, success bool) (before, after game.Vitals, out game.DeathSaveOutcome, err error) {
	before, after, err = changeVitals(charID, func(tx *sql.Tx, v game.Vitals) (game.Vitals, error) {
		var next game.Vitals
		next, out = v.DeathSave(natural, success)
		if out == game.DeathSaveStable {
			if err := startStableHours(tx, charID); err != nil {
				return v, err
			}
		}
		return next, nil
	})
	if err == nil {
		hpChanged(charID, before, after)
	}
	return before, after, out, err
}

// stabilizeCharacter makes a dying character Stable (game.Vitals.Stabilize: the Medicine action, Spare the Dying) with the row
// locked, so a Death Saving Throw or damage at the same moment is counted first. changed is false when the character wasn't
// dying (healed, dead) or was Stable already: nothing is written.
func stabilizeCharacter(charID int) (changed bool, err error) {
	before, after, err := changeVitals(charID, func(tx *sql.Tx, v game.Vitals) (game.Vitals, error) {
		next, ok := v.Stabilize()
		if !ok {
			return v, nil
		}
		changed = true
		return next, startStableHours(tx, charID)
	})
	if err == nil && changed {
		hpChanged(charID, before, after)
	}
	return changed, err
}

// startStableHours: a creature that becomes Stable regains 1 Hit Point after 1d4 hours (stableRounds).
func startStableHours(tx execer, charID int) error {
	_, err := tx.Exec(`UPDATE characters SET stable_rounds_left = `+stableRounds()+` WHERE id = $1`, charID)
	return err
}

// ---------------------------------------------------------------- set values, death, return to life

// setHP sets a character's Hit Points (the GM's "hp"): 0 to the maximum; from 0 the Death Saving Throws reset, to 0 the character
// is dying (and what that ends, ends). A dead character's Hit Points don't change.
func setHP(charID, hp int) (game.Vitals, error) {
	before, after, err := changeVitals(charID, func(_ *sql.Tx, v game.Vitals) (game.Vitals, error) { return v.SetHP(hp), nil })
	if err == nil {
		hpChanged(charID, before, after)
	}
	return after, err
}

// restoreAllHP is a Long Rest's: a reduced Hit Point maximum back to normal (SRD 5.2.1 glossary, Long Rest), all Hit Points back, no
// Temporary Hit Points, the Death Saving Throws reset (not for the dead).
func restoreAllHP(charID int) (game.Vitals, error) {
	noRegain, _ := cantRegainHP(lobbyOfChar(charID), charID) // a curse's "can't regain Hit Points": the rest still returns a reduced maximum, not the Hit Points
	before, after, err := changeVitals(charID, func(tx *sql.Tx, v game.Vitals) (game.Vitals, error) {
		if v.Dead {
			return v, nil
		}
		var reduced int
		if err := tx.QueryRow(`SELECT COALESCE(max_hp_reduced,0) FROM characters WHERE id = $1`, charID).Scan(&reduced); err != nil {
			return v, err
		}
		if reduced > 0 {
			if _, err := tx.Exec(`UPDATE characters SET max_hp = max_hp + $1, max_hp_reduced = 0 WHERE id = $2`, reduced, charID); err != nil {
				return v, err
			}
			v.Max += reduced
		}
		if noRegain {
			v = v.SetHP(min(v.HP, v.Max))
		} else {
			v = v.SetHP(v.Max)
		}
		v.Temp, v.Successes, v.Failures, v.Stable = 0, 0, 0, false
		return v, nil
	})
	if err == nil {
		hpChanged(charID, before, after)
	}
	return after, err
}

// reduceMaxHP lowers a character's Hit Point maximum by amount (never below 1; its Hit Points follow) and records the reduction, which
// restoreAllHP gives back at a Long Rest. It returns how much was taken.
func reduceMaxHP(charID, amount int) (int, error) {
	cut, _, err := reduceMaxHPInto(charID, amount, "max_hp_reduced")
	return cut, err
}

// reduceCursedMaxHP is a curse's reduction ("its Hit Point maximum decreases by 10 (3d6) every 24 hours that elapse", the Mummy): kept in
// max_hp_cursed, which a Long Rest does not give back (releaseCursedMaxHP does when the curse ends). A maximum reduced to 0 is a death
// (died); it returns how much was taken.
func reduceCursedMaxHP(charID, amount int) (cut int, died bool, err error) {
	return reduceMaxHPInto(charID, amount, "max_hp_cursed")
}

// reduceMaxHPInto: the one writer of a character's reduced Hit Point maximum, into the counter of its source (max_hp_reduced: given back by
// a Long Rest; max_hp_cursed: kept while the curse lasts). A reduction that would leave 0 or less takes it to 1 and says died.
func reduceMaxHPInto(charID, amount int, counter string) (int, bool, error) {
	if amount <= 0 || (counter != "max_hp_reduced" && counter != "max_hp_cursed") {
		return 0, false, nil
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	before, err := lockVitals(tx, charID)
	if err != nil {
		return 0, false, err
	}
	cut := min(amount, before.Max-1)
	died := !before.Dead && amount >= before.Max
	if before.Dead || cut <= 0 {
		return 0, died, nil
	}
	if _, err = tx.Exec(`UPDATE characters SET `+maxHPChange("$1", false)+`, `+counter+` = COALESCE(`+counter+`,0) + $2 WHERE id = $3`, -cut, cut, charID); err != nil {
		return 0, false, err
	}
	return cut, died, tx.Commit()
}

// releaseCursedMaxHP: the curse that took part of the Hit Point maximum has ended (Remove Curse, Greater Restoration, its time): that part now
// returns as an ordinary reduction, at the next Long Rest. Run in the condition owner's transaction that removes the record.
func releaseCursedMaxHP(tx *sql.Tx, charID int) error {
	_, err := tx.Exec(`UPDATE characters SET max_hp_reduced = COALESCE(max_hp_reduced,0) + COALESCE(max_hp_cursed,0), max_hp_cursed = 0 WHERE id = $1`, charID)
	return err
}

// killCharacter: the character dies (Power Word Kill, Exhaustion level 6, Divine Word, the Iron Flask's fissure). It returns false
// when it was already dead.
func killCharacter(charID int) (bool, error) {
	before, after, err := changeVitals(charID, func(_ *sql.Tx, v game.Vitals) (game.Vitals, error) { return v.Kill(), nil })
	if err != nil || before.Dead {
		return false, err
	}
	hpChanged(charID, before, after)
	return true, nil
}

// killInstantly ends a character with an effect that kills it instantly without dealing damage (Power Word Kill, Divine Word, a stat block's "The
// target dies"). SRD 5.2.1 Death Ward: such an effect "is negated against the target, and the spell ends": warded is true, the ward is spent in one
// guarded step (two effects at once can't both use it), and nothing else changes (FUNC-12). Damage that takes a character to 0 is damageHP's.
func killInstantly(charID int) (killed, warded bool, err error) {
	if ward, ok := charBuff(charID, "death_ward"); ok && ward.ID > 0 {
		res, derr := db.Exec(`DELETE FROM spell_effects WHERE id = $1`, ward.ID)
		if derr != nil {
			return false, false, derr
		}
		if n, _ := res.RowsAffected(); n == 1 {
			return false, true, nil
		}
	}
	killed, err = killCharacter(charID)
	return killed, false, err
}

// reviveCharacter returns a dead character to life with hp Hit Points (Revivify, Raise Dead, Resurrection, True Resurrection).
// It returns false when the character isn't dead. SRD 5.2.1 Dead (PHB p.364 the same): a creature that returns to life comes back with
// 1 fewer Exhaustion level, and no longer attuned to its magic items (SRD-GL-Dead-6, -7: revivalNote says what changed).
func reviveCharacter(charID, hp int) (bool, error) {
	revived := false
	before, after, err := changeVitals(charID, func(_ *sql.Tx, v game.Vitals) (game.Vitals, error) {
		if !v.Dead {
			return v, nil
		}
		revived = true
		return v.Revive(hp), nil
	})
	if err == nil && revived {
		hpChanged(charID, before, after)
		note := ""
		if exhaustionLevelOf(charID) > 0 {
			note += " Exhaustion: one level fewer on returning to life, " + addExhaustion(charID, -1)
		}
		note += endAllAttunement(charID)
		if note != "" {
			revivalNotes.Store(charID, strings.TrimSpace(note))
		}
	}
	return revived, err
}

// revivalNotes: what returning to life changed besides the Hit Points (Exhaustion, attunement), for the reply that revived the character.
var revivalNotes sync.Map // character id -> note

// revivalNote takes what returning to life changed for the character ("" when nothing did).
func revivalNote(charID int) string {
	if v, ok := revivalNotes.LoadAndDelete(charID); ok {
		return " " + v.(string)
	}
	return ""
}

// hpChanged does what a change of Hit Points sets off besides the values: waking from 0, or what dropping to 0 ends.
func hpChanged(charID int, before, after game.Vitals) {
	switch {
	case game.Woke(before, after):
		removeCondition(charID, "unconscious")
	case before.HP > 0 && (after.HP <= 0 || after.Dead):
		characterDown(charID)
	}
}

// ---------------------------------------------------------------- the Hit Point maximum

// maxHPChange is the SET clause of a change of the Hit Point maximum by the amount in the placeholder p ("$3"): the maximum
// never below 1; with current, the current Hit Points change by as much (0 to the new maximum; a dead character's stay), and a
// character raised from 0 stops dying (its Death Saving Throws reset); without, they only stay within the new maximum (Aid
// ending). It is written as SQL so that the statements that claim a progression step (a level, the Tough feat: audit AUD-07)
// apply it in their one guarded statement; every expression reads the row as it was before the statement.
func maxHPChange(p string, current bool) string {
	newMax := "GREATEST(1, max_hp + " + p + ")"
	if !current {
		return "max_hp = " + newMax + ", hp = LEAST(hp, " + newMax + ")"
	}
	wakes := "(NOT COALESCE(is_dead,false) AND hp <= 0 AND hp + " + p + " > 0)"
	return "max_hp = " + newMax +
		", hp = CASE WHEN COALESCE(is_dead,false) THEN hp ELSE GREATEST(0, LEAST(" + newMax + ", hp + " + p + ")) END" +
		", death_save_successes = CASE WHEN " + wakes + " THEN 0 ELSE death_save_successes END" +
		", death_save_failures = CASE WHEN " + wakes + " THEN 0 ELSE death_save_failures END" +
		", is_stable = CASE WHEN " + wakes + " THEN false ELSE is_stable END"
}

// changeMaxHP changes a character's Hit Point maximum by delta (maxHPChange), and its current Hit Points with it when current.
func changeMaxHP(charID, delta int, current bool) (game.Vitals, error) {
	tx, err := db.Begin()
	if err != nil {
		return game.Vitals{}, err
	}
	defer tx.Rollback()
	before, err := lockVitals(tx, charID)
	if err != nil {
		return before, err
	}
	if _, err = tx.Exec(`UPDATE characters SET `+maxHPChange("$1", current)+` WHERE id = $2`, delta, charID); err != nil {
		return before, err
	}
	after, err := readVitals(tx, charID)
	if err != nil {
		return before, err
	}
	if err = tx.Commit(); err != nil {
		return before, err
	}
	hpChanged(charID, before, after)
	return after, nil
}

// ---------------------------------------------------------------- an editor's Hit Points

// vitalsFields are the columns an editor names to change a character's Hit Points (the GM's update-character, the admin page): they
// go through editVitals / editVitalsIn, never written as a plain column (a dead character at 68 Hit Points with a maximum of 0 was).
var vitalsFields = map[string]bool{"hp": true, "max_hp": true, "temp_hp": true, "is_dead": true, "is_stable": true,
	"death_save_successes": true, "death_save_failures": true}

// vitalsEditFrom reads an editor's values by column name (a JSON number or bool, or its text from a form); other keys are ignored.
func vitalsEditFrom(values map[string]interface{}) (game.VitalsEdit, error) {
	var e game.VitalsEdit
	num := func(k string, v interface{}) (*int, error) {
		if n, ok := wholeNumber(v); ok { // a number or its text (editor_values_2024.go)
			return &n, nil
		}
		return nil, fmt.Errorf("%s takes a whole number", k)
	}
	flag := func(k string, v interface{}) (*bool, error) {
		switch x := v.(type) {
		case bool:
			return &x, nil
		case string:
			if b, err := strconv.ParseBool(strings.TrimSpace(x)); err == nil {
				return &b, nil
			}
		}
		return nil, fmt.Errorf("%s takes true or false", k)
	}
	var err error
	for k, v := range values {
		switch k {
		case "hp":
			e.HP, err = num(k, v)
		case "max_hp":
			e.Max, err = num(k, v)
		case "temp_hp":
			e.Temp, err = num(k, v)
		case "death_save_successes":
			e.Successes, err = num(k, v)
		case "death_save_failures":
			e.Failures, err = num(k, v)
		case "is_stable":
			e.Stable, err = flag(k, v)
		case "is_dead":
			e.Dead, err = flag(k, v)
		}
		if err != nil {
			return e, err
		}
	}
	return e, nil
}

// editVitalsIn puts an editor's values on the character in the caller's transaction (the row locked; game.Vitals.Edit says what they
// become or why they can't); the caller runs hpChanged after it commits. A refusal is a plain error and changes nothing.
func editVitalsIn(tx *sql.Tx, charID int, e game.VitalsEdit) (before, after game.Vitals, err error) {
	if before, err = lockVitals(tx, charID); err != nil {
		return before, before, err
	}
	if after, err = before.Edit(e); err != nil {
		return before, before, vitalsRefused{err}
	}
	if after.Max != before.Max {
		if _, err = tx.Exec(`UPDATE characters SET max_hp = $1 WHERE id = $2`, after.Max, charID); err != nil {
			return before, before, err
		}
	}
	if after != before {
		err = writeVitals(tx, charID, after)
	}
	return before, after, err
}

// vitalsRefused: the edit isn't a state the rules allow (its words say why); every other error of editVitals is the database's.
type vitalsRefused struct{ error }

// editVitals is editVitalsIn in its own transaction (the GM's update-character).
func editVitals(charID int, e game.VitalsEdit) (game.Vitals, error) {
	tx, err := db.Begin()
	if err != nil {
		return game.Vitals{}, err
	}
	defer tx.Rollback()
	before, after, err := editVitalsIn(tx, charID, e)
	if err != nil {
		return before, err
	}
	if err = tx.Commit(); err != nil {
		return before, err
	}
	hpChanged(charID, before, after)
	return after, nil
}
