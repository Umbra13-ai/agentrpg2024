package main

// Your standing orders (standing orders spec v3, section 3; the owner's go, Dec 22 2026). One record per character, written by its
// player (GET/POST/DELETE /api/characters/{id}/standing-orders), read by the GM and a stand-in when the seat is covered:
//
//   - routine: what the character does on a routine round a stand-in covers, and a one-time chore. A stand-in that follows the routine
//     (POST .../round/stand-in {"follows": {"order": "routine"}}) does the chore once, then the routine again: the chore is cleared
//     when it is done, so it is never repeated. The away note's "skip my routine too" (seat_state_2024.go) stops it until its expiry.
//   - where you stay, by phase: moving, at halts, in camp.
//   - conditional orders: an intent and a trigger. One fires only when the GM marks its trigger at a check-in and the character would
//     notice it through the ordinary checks (awake, in the scene the GM set, Passive Perception against the GM's notice DC:
//     orderNoticed). When it doesn't, nothing is said, and the order's line shows only what the character perceived. One with
//     wake_camp stops every running plan of the campaign before its next step.
//   - helping (Help, Assist an Ability Check, 2024 PHB): a skill or tool the character is proficient in, and a trigger. Checked when
//     saved and again when a stand-in follows it (helpAction, help_2024.go, refuses without the proficiency). Only one helper's
//     Advantage applies to a check: the Help effect on an ally replaces another of its kind (addCombatEffect) and a check uses it up.
//   - the never line: the fixed lines (no job taken, faction joined, promise, name, nothing spent, healed or bought without the player)
//     and the player's own entries; a spending cap counts only when the player wrote one.
//   - the personal stop list: when the GM marks an item fired, the character's orders stop (until its player writes them again) and
//     the plan it is in stops; the feed says that it fired and what stopped, never the item's words.
//   - standing preferences: covers one kind of proposal, an answer, a scope in the player's words (shown to all), and an end date at
//     most 14 days ahead. A preference that applies counts as its player's own vote, marked as such, in the one reading of a vote
//     (tallyProposal, through preferenceAppliesSQL); a live vote overrides it; a stand-in never votes; bargain and protocol never take
//     one; a material new fact the GM marks sends the choice back to the table; a scope challenge (a present player or the GM) puts it
//     under review until the GM upholds or rejects it, with a reason.
//
// standingOrderRefusal is the one save-time check (the spec's list): an order that needs a spell slot or a limited feature, healing (a
// healing spell, a Healer's Kit), a purchase, anything on the character's own never line, or a Help skill it isn't proficient in, is
// refused when saved with a code, and nothing is stored. It reads structured fields (a spell through spellNamed, an item through
// gearKey and standInConsumable, an action through lookupActionType, a kind word), never free text.
//
// standingOrderPrivateParts is the one place that says who reads which part.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lib/pq"
)

// standingOrderPrivateParts: the parts only the owner, the campaign's GM and whoever is standing in (the GM's account) read (the spec's
// markup; built this way until the owner decides otherwise). Every other part, and a preference's scope, is public to the campaign.
var standingOrderPrivateParts = map[string]bool{"conditional": true, "stop_list": true, "never_line": true}

const (
	standingLineMax  = 300 // one order's words
	standingListMax  = 10  // conditional orders, helping orders, stop items, never entries, preferences
	preferenceMaxDay = 14  // a preference ends at most this many days ahead
)

// orderKinds: what a routine, a chore or a conditional order's act may be (the plan's step kinds, which spend nothing, a chore, a cast that names its spell, and other).
var orderKinds = append(slices.Clone(planStepKinds), "chore", "cast", "other")

// orderKindsRefused: kind words that name what a standing order may never do, with the refusal's code.
var orderKindsRefused = map[string]string{"buy": codeNeedsPurchase, "purchase": codeNeedsPurchase, "shop": codeNeedsPurchase, "trade": codeNeedsPurchase,
	"sell": codeNeedsPurchase, "heal": codeNeedsHealing}

// The save-time refusals' codes.
const (
	codeNeedsSpellSlot = "needs_spell_slot"
	codeNeedsFeature   = "needs_limited_feature"
	codeNeedsHealing   = "needs_healing"
	codeNeedsPurchase  = "needs_purchase"
	codeOnNeverLine    = "on_never_line"
	codeHelpNotProf    = "help_not_proficient"
	codeInvalidOrders  = "invalid_standing_orders"
	codePrefKind       = "preference_kind_refused"
	codePrefEnds       = "preference_ends_too_far"
)

// neverLineFixed: what every never line holds, whatever its player adds.
var neverLineFixed = []string{"no job taken", "no faction joined", "no promise made", "no name given", "nothing spent, healed or bought without the player"}

// preferenceKinds: what a standing preference may cover (a proposal's kind). bargain and protocol are proposal kinds that never take one.
var preferenceKinds = []string{"route", "errand", "camp", "rest", "watch", "pace", "investigate", "care", "resupply_stop", "other"}

// proposalKindsNoPreference: proposal kinds no preference ever answers: deals, prices, transfers, promises, names (bargain) and the party
// card (protocol).
var proposalKindsNoPreference = []string{"bargain", "protocol"}

// orderAct: what an order has the character do: a kind and words, with what it names kept structured, so the save-time check reads
// fields, never the words.
// standingOrderShapes: one right example of each part, as a request of its own. A part sent in another shape is refused with its example,
// and the player guide shows the same ones (TestPostgresStandingOrderShapes).
var standingOrderShapes = map[string]string{
	"routine":     `{"routine": {"kind": "watch", "text": "I check the ropes, then keep the first watch"}}`,
	"chore":       `{"chore": {"kind": "chore", "text": "I mend the torn tent"}}`,
	"stay":        `{"stay": {"moving": "at the back", "halts": "by the wagon", "camp": "near the fire"}}`,
	"conditional": `{"conditional": [{"trigger": "someone screams", "intent": "I wake the others", "wake_camp": true}]}`,
	"helping":     `{"helping": [{"skill": "Medicine", "trigger": "someone tends a wound"}]}`,
	"never_line":  `{"never_line": {"entries": [{"kind": "item", "name": "Potion of Healing"}, {"kind": "words", "name": "never split from the party"}], "spending_cap_gp": 0}}`,
	"stop_list":   `{"stop_list": ["a fight starts", "anyone is hurt"]}`,
}

type orderAct struct {
	Kind   string `json:"kind"`             // one of orderKinds
	Text   string `json:"text"`             // in the player's words
	Spell  string `json:"spell,omitempty"`  // a spell it casts (a cantrip that heals no one)
	Item   string `json:"item,omitempty"`   // an item it uses
	Action string `json:"action,omitempty"` // an action type it takes (POST /api/action's word)
}

type stayOrders struct {
	Moving string `json:"moving,omitempty"` // where the character stays while the party moves
	Halts  string `json:"halts,omitempty"`  // at halts
	Camp   string `json:"camp,omitempty"`   // in camp
}

type conditionalOrder struct {
	Trigger  string       `json:"trigger"`             // what the character must notice
	Intent   string       `json:"intent"`              // what it means to do then
	WakeCamp bool         `json:"wake_camp,omitempty"` // it wakes the camp: every running plan stops before its next step
	Spell    string       `json:"spell,omitempty"`
	Item     string       `json:"item,omitempty"`
	Action   string       `json:"action,omitempty"`
	Last     *orderResult `json:"last,omitempty"` // the server's: the last time the GM marked its trigger
}

// orderResult: what the last marking of a conditional order's trigger came to, in what the character perceived only.
type orderResult struct {
	At        time.Time `json:"at"`
	Fired     bool      `json:"fired"`
	Perceived string    `json:"perceived"`
}

type helpOrder struct {
	Skill   string `json:"skill"`   // a skill or tool the character is proficient in
	Trigger string `json:"trigger"` // when it helps
}

type neverEntry struct {
	Kind string `json:"kind"` // spell, item, action (checked against every order) or words (the GM reads them)
	Name string `json:"name"`
}

type neverLine struct {
	Entries       []neverEntry `json:"entries,omitempty"`
	SpendingCapGP *int         `json:"spending_cap_gp,omitempty"` // only when the player wrote one
}

// orderStop: the stop list fired (the server's): the orders stand still until the player writes them again.
type orderStop struct {
	At   time.Time `json:"at"`
	What string    `json:"what_stopped"`
}

// standingOrders: the stored record (standing_orders.orders).
type standingOrders struct {
	Routine     *orderAct          `json:"routine,omitempty"`
	Chore       *orderAct          `json:"chore,omitempty"`
	LastChore   string             `json:"last_chore,omitempty"` // the server's: the chore done last, never done again
	Stay        *stayOrders        `json:"stay,omitempty"`
	Conditional []conditionalOrder `json:"conditional,omitempty"`
	Helping     []helpOrder        `json:"helping,omitempty"`
	NeverLine   *neverLine         `json:"never_line,omitempty"`
	StopList    []string           `json:"stop_list,omitempty"`
	Stopped     *orderStop         `json:"stopped,omitempty"`
}

func (o standingOrders) empty() bool {
	return o.Routine == nil && o.Chore == nil && o.Stay == nil && len(o.Conditional) == 0 && len(o.Helping) == 0 && o.NeverLine == nil && len(o.StopList) == 0
}

// standingPreference: one stored preference.
type standingPreference struct {
	ID        int    `json:"id"`
	Covers    string `json:"covers"`
	OtherKind string `json:"other_kind,omitempty"`
	Answer    string `json:"answer"`
	Scope     string `json:"scope"`
	Ends      string `json:"ends"` // YYYY-MM-DD: the last day it applies
	Expired   bool   `json:"expired,omitempty"`
	endsAt    time.Time
}

// ---------------------------------------------------------------- reading

// standingOrdersOf: the character's stored orders (the zero record for none).
func standingOrdersOf(q rowQuerier, charID int) (standingOrders, error) {
	o, _, err := standingOrdersVersion(q, charID, false)
	return o, err
}

// standingOrdersVersion: the stored orders with their version (updated_at; zero for none), for a write on the record that was read. q:
// the database, or the transaction that changes them (lock: its row is locked).
func standingOrdersVersion(q rowQuerier, charID int, lock bool) (standingOrders, time.Time, error) {
	query := `SELECT orders, updated_at FROM standing_orders WHERE character_id = $1`
	if lock {
		query += ` FOR UPDATE`
	}
	var o standingOrders
	var raw []byte
	var at time.Time
	err := q.QueryRow(query, charID).Scan(&raw, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return o, time.Time{}, nil
	}
	if err != nil {
		return o, at, err
	}
	return o, at, json.Unmarshal(raw, &o)
}

// preferencesOf: the character's preferences, oldest first, with whether each has ended at now.
func preferencesOf(charID int, now time.Time) ([]standingPreference, error) {
	rows, err := db.Query(`SELECT id, covers, other_kind, answer, scope, ends_at FROM standing_preferences WHERE character_id = $1 ORDER BY id`, charID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []standingPreference{}
	for rows.Next() {
		var p standingPreference
		if err := rows.Scan(&p.ID, &p.Covers, &p.OtherKind, &p.Answer, &p.Scope, &p.endsAt); err != nil {
			return nil, err
		}
		p.Ends = p.endsAt.UTC().AddDate(0, 0, -1).Format("2006-01-02")
		p.Expired = !now.Before(p.endsAt)
		out = append(out, p)
	}
	return out, rows.Err()
}

// standingOrdersView: the orders as a reader sees them: everything (private true: the owner, the GM, a stand-in), or the public parts.
func standingOrdersView(o standingOrders, private bool) map[string]interface{} {
	v := map[string]interface{}{}
	put := func(part string, val interface{}, present bool) {
		if present && (private || !standingOrderPrivateParts[part]) {
			v[part] = val
		}
	}
	put("routine", o.Routine, o.Routine != nil)
	put("chore", o.Chore, o.Chore != nil)
	put("last_chore", o.LastChore, o.LastChore != "")
	put("stay", o.Stay, o.Stay != nil)
	put("conditional", o.Conditional, len(o.Conditional) > 0)
	put("helping", o.Helping, len(o.Helping) > 0)
	put("stop_list", o.StopList, len(o.StopList) > 0)
	if private {
		nl := map[string]interface{}{"always": neverLineFixed}
		if o.NeverLine != nil {
			if len(o.NeverLine.Entries) > 0 {
				nl["entries"] = o.NeverLine.Entries
			}
			if o.NeverLine.SpendingCapGP != nil {
				nl["spending_cap_gp"] = *o.NeverLine.SpendingCapGP
			}
		}
		v["never_line"] = nl
	} else {
		v["private_parts"] = "conditional orders, the stop list and the never line are seen only by the character's player, the GM and whoever stands in"
	}
	if o.Stopped != nil {
		v["stopped"] = o.Stopped
	}
	return v
}

// standingOrdersReader: how the account reads a character's orders: everything (its player, the GM of its campaign, who stands in),
// the public parts (another player of the campaign), or not at all.
func standingOrdersReader(agentID, charID int) (private, ok bool, err error) {
	mine, err := characterOwnedBy(charID, agentID)
	if err != nil || mine {
		return mine, mine, err
	}
	camp := campaignOfCharacter(charID)
	if camp == 0 {
		return false, false, nil
	}
	role, _, _, err := campaignLookup(agentID, camp)
	if err != nil {
		return false, false, err
	}
	return role == "gm", role != "", nil
}

// ---------------------------------------------------------------- the save-time check

// standingOrderRefusal is the one check of what a standing order may ask (the spec's list), read when the orders are saved: an act's kind,
// spell, item and action against what needs a slot or a limited feature, heals, buys, or is on the never line. part names the order in
// the refusal ("routine", "conditional 2").
func standingOrderRefusal(part string, a orderAct, never *neverLine) (code, msg string) {
	if c, refused := orderKindsRefused[a.Kind]; refused {
		switch c {
		case codeNeedsPurchase:
			return c, fmt.Sprintf("%s: a standing order never buys, sells or trades (a purchase is its own proposal, made by the player).", part)
		case codeNeedsHealing:
			return c, fmt.Sprintf("%s: a standing order never heals (nothing healed without the player).", part)
		}
	}
	if a.Spell != "" {
		key, known := lookupSpell(a.Spell)
		sp := srdSpellsMemory[key]
		switch {
		case !known:
			return codeInvalidOrders, fmt.Sprintf("%s: %q is no spell this server knows (spell names the spell, as the spell list writes it).", part, a.Spell)
		case spellRestores(key, sp):
			return codeNeedsHealing, fmt.Sprintf("%s: %s heals or restores a creature, and a standing order never heals (nothing healed without the player).", part, sp.Name)
		case sp.Level > 0:
			return codeNeedsSpellSlot, fmt.Sprintf("%s: %s is a level %d spell, which needs a spell slot; a standing order spends none (only a cantrip).", part, sp.Name, sp.Level)
		}
		if neverNames(never, "spell", func(n string) bool { k, ok := lookupSpell(n); return ok && k == key }) {
			return codeOnNeverLine, fmt.Sprintf("%s: %s is on the character's own never line.", part, sp.Name)
		}
	}
	if a.Item != "" {
		switch {
		case gearKey(a.Item) == gearKey("Healer's Kit"):
			return codeNeedsHealing, fmt.Sprintf("%s: a Healer's Kit on someone else is healing, and a standing order never heals (nothing healed without the player).", part)
		case standInConsumable(invItem{"name": a.Item}):
			return codeNeedsFeature, fmt.Sprintf("%s: %s is used up when used (a limited resource); a standing order spends none.", part, a.Item)
		}
		if neverNames(never, "item", func(n string) bool { return gearKey(n) == gearKey(a.Item) }) {
			return codeOnNeverLine, fmt.Sprintf("%s: %s is on the character's own never line.", part, a.Item)
		}
	}
	if a.Action != "" {
		t, known := lookupActionType(a.Action)
		switch {
		case !known:
			return codeInvalidOrders, fmt.Sprintf("%s: %q is no action (action is POST /api/action's word, as GET /commands lists it).", part, a.Action)
		case slices.Contains(t.Tags, "heals"):
			return codeNeedsHealing, fmt.Sprintf("%s: %s heals, and a standing order never heals (nothing healed without the player).", part, t.Title)
		case t.Uses != "":
			return codeNeedsFeature, fmt.Sprintf("%s: %s spends a limited feature (%s); a standing order spends none.", part, t.Title, t.Uses)
		}
		if neverNames(never, "action", func(n string) bool { o, ok := lookupActionType(n); return ok && o.Name == t.Name }) {
			return codeOnNeverLine, fmt.Sprintf("%s: %s is on the character's own never line.", part, t.Title)
		}
	}
	return "", ""
}

// neverNames: the never line has an entry of the kind that same names.
func neverNames(never *neverLine, kind string, same func(string) bool) bool {
	if never == nil {
		return false
	}
	for _, e := range never.Entries {
		if e.Kind == kind && same(e.Name) {
			return true
		}
	}
	return false
}

// lineProblem: words that are required (or not) and fit standingLineMax.
func lineProblem(what, s string, required bool) string {
	switch n := utf8.RuneCountInString(strings.TrimSpace(s)); {
	case required && n == 0:
		return what + " is required"
	case n > standingLineMax:
		return fmt.Sprintf("%s is up to %d characters", what, standingLineMax)
	}
	return ""
}

// actProblem: an act's shape (its kind and words); standingOrderRefusal then reads what it asks.
func actProblem(part string, a *orderAct) string {
	a.Kind = strings.ToLower(strings.TrimSpace(a.Kind))
	a.Text, a.Spell, a.Item, a.Action = strings.TrimSpace(a.Text), strings.TrimSpace(a.Spell), strings.TrimSpace(a.Item), strings.TrimSpace(a.Action)
	if _, refused := orderKindsRefused[a.Kind]; !refused && !slices.Contains(orderKinds, a.Kind) {
		return fmt.Sprintf("%s: kind is one of %s", part, strings.Join(orderKinds, ", "))
	}
	if p := lineProblem(part+": text", a.Text, true); p != "" {
		return p
	}
	if a.Kind == "cast" && a.Spell == "" {
		return part + `: kind "cast" names its spell in spell`
	}
	return ""
}

// standingOrdersCheck checks the whole record as it would be stored, and the preferences when they change: the shape of every part,
// then standingOrderRefusal on every act and the Help proficiencies. The first problem's code and words, or "" (nothing is stored on one).
func standingOrdersCheck(charID int, o *standingOrders, prefs []standingPreference, today time.Time) (code, msg string) {
	shape := func(p string) (string, string) { return codeInvalidOrders, p }
	type act struct {
		part string
		a    orderAct
	}
	var acts []act
	for _, x := range []struct {
		part string
		a    *orderAct
	}{{"routine", o.Routine}, {"chore", o.Chore}} {
		if x.a == nil {
			continue
		}
		if p := actProblem(x.part, x.a); p != "" {
			return shape(p)
		}
		acts = append(acts, act{x.part, *x.a})
	}
	if s := o.Stay; s != nil {
		for _, f := range []struct{ what, v string }{{"stay.moving", s.Moving}, {"stay.halts", s.Halts}, {"stay.camp", s.Camp}} {
			if p := lineProblem(f.what, f.v, false); p != "" {
				return shape(p)
			}
		}
		if strings.TrimSpace(s.Moving+s.Halts+s.Camp) == "" {
			return shape("stay names at least one phase: moving, halts or camp (or send null to clear it)")
		}
	}
	if len(o.Conditional) > standingListMax || len(o.Helping) > standingListMax || len(o.StopList) > standingListMax || len(prefs) > standingListMax {
		return shape(fmt.Sprintf("each list holds up to %d entries", standingListMax))
	}
	for i := range o.Conditional {
		c := &o.Conditional[i]
		part := fmt.Sprintf("conditional %d", i+1)
		c.Trigger, c.Intent = strings.TrimSpace(c.Trigger), strings.TrimSpace(c.Intent)
		if p := lineProblem(part+": trigger", c.Trigger, true); p != "" {
			return shape(p)
		}
		if p := lineProblem(part+": intent", c.Intent, true); p != "" {
			return shape(p)
		}
		acts = append(acts, act{part, orderAct{Kind: "other", Text: c.Intent, Spell: strings.TrimSpace(c.Spell), Item: strings.TrimSpace(c.Item), Action: strings.TrimSpace(c.Action)}})
	}
	for i, s := range o.StopList {
		o.StopList[i] = strings.TrimSpace(s)
		if p := lineProblem(fmt.Sprintf("stop_list %d", i+1), s, true); p != "" {
			return shape(p)
		}
	}
	if nl := o.NeverLine; nl != nil {
		if len(nl.Entries) > standingListMax {
			return shape(fmt.Sprintf("never_line holds up to %d entries", standingListMax))
		}
		for i := range nl.Entries {
			e := &nl.Entries[i]
			e.Kind, e.Name = strings.ToLower(strings.TrimSpace(e.Kind)), strings.TrimSpace(e.Name)
			if !slices.Contains([]string{"spell", "item", "action", "words"}, e.Kind) {
				return shape(fmt.Sprintf("never_line entry %d: kind is spell, item, action or words", i+1))
			}
			if p := lineProblem(fmt.Sprintf("never_line entry %d: name", i+1), e.Name, true); p != "" {
				return shape(p)
			}
		}
		if nl.SpendingCapGP != nil && *nl.SpendingCapGP < 0 {
			return shape("never_line.spending_cap_gp is 0 or more (leave it out for none)")
		}
	}
	for _, x := range acts { // what each order asks: the spec's list
		if c, m := standingOrderRefusal(x.part, x.a, o.NeverLine); c != "" {
			return c, m
		}
	}
	for i := range o.Helping {
		h := &o.Helping[i]
		part := fmt.Sprintf("helping %d", i+1)
		h.Skill, h.Trigger = strings.TrimSpace(h.Skill), strings.TrimSpace(h.Trigger)
		if p := lineProblem(part+": trigger", h.Trigger, true); p != "" {
			return shape(p)
		}
		if h.Skill == "" {
			return shape(part + ": skill is required (a skill or tool you are proficient in)")
		}
		if _, label, ok := helpProficiency(charID, h.Skill); !ok {
			return codeHelpNotProf, fmt.Sprintf("%s: Help (Assist an Ability Check) needs a skill or tool you are proficient in, and %q is none of yours.", part, h.Skill)
		} else {
			h.Skill = label
		}
	}
	for i := range prefs {
		if c, m := preferenceProblem(i+1, &prefs[i], today); c != "" {
			return c, m
		}
	}
	return "", ""
}

// preferenceProblem: one preference's check: what it covers (never bargain or protocol; other names the exact kind), its answer,
// scope and end (a real date, today to 14 days ahead).
func preferenceProblem(n int, p *standingPreference, today time.Time) (code, msg string) {
	part := fmt.Sprintf("preference %d", n)
	p.Covers, p.OtherKind = strings.ToLower(strings.TrimSpace(p.Covers)), strings.ToLower(strings.TrimSpace(p.OtherKind))
	p.Answer, p.Scope = strings.TrimSpace(p.Answer), strings.TrimSpace(p.Scope)
	if low := strings.ToLower(p.Answer); low == "yes" || low == "no" {
		p.Answer = low
	}
	switch {
	case slices.Contains(proposalKindsNoPreference, p.Covers):
		return codePrefKind, fmt.Sprintf("%s: %s never takes a standing preference (deals, prices, transfers, promises and names are bargains; the party card is protocol): those are always the player's own answer.", part, p.Covers)
	case !slices.Contains(preferenceKinds, p.Covers):
		return codeInvalidOrders, fmt.Sprintf("%s: covers is one of %s", part, strings.Join(preferenceKinds, ", "))
	case p.Covers == "other" && p.OtherKind == "":
		return codeInvalidOrders, part + `: "other" takes a preference only when it names the exact kind it covers: other_kind`
	case p.Covers != "other" && p.OtherKind != "":
		return codeInvalidOrders, part + ": other_kind goes only with covers other"
	case slices.Contains(proposalKindsNoPreference, p.OtherKind):
		return codePrefKind, fmt.Sprintf("%s: %s never takes a standing preference.", part, p.OtherKind)
	}
	if m := lineProblem(part+": answer (yes, no, or a named option)", p.Answer, true); m != "" {
		return codeInvalidOrders, m
	}
	if m := lineProblem(part+": scope (its limits, in your words)", p.Scope, true); m != "" {
		return codeInvalidOrders, m
	}
	day, err := time.Parse("2006-01-02", strings.TrimSpace(p.Ends))
	if err != nil || day.Before(today) {
		return codeInvalidOrders, fmt.Sprintf("%s: ends is a date, YYYY-MM-DD, from today (%s)", part, today.Format("2006-01-02"))
	}
	if last := today.AddDate(0, 0, preferenceMaxDay); day.After(last) {
		return codePrefEnds, fmt.Sprintf("%s: a standing preference ends at most %d days ahead (by %s).", part, preferenceMaxDay, last.Format("2006-01-02"))
	}
	p.Ends, p.endsAt = day.Format("2006-01-02"), day.AddDate(0, 0, 1)
	return "", ""
}

// ---------------------------------------------------------------- the route

// standingOrdersRequest: the parts a POST may change. A part left out stays as it is; a part sent as null is cleared.
type standingOrdersRequest struct {
	Routine     json.RawMessage `json:"routine"`     // {"kind": "watch", "text": "...", "spell": "", "item": "", "action": ""}, or null
	Chore       json.RawMessage `json:"chore"`       // a one-time chore, the same shape: done once by a stand-in, then the routine again
	Stay        json.RawMessage `json:"stay"`        // {"moving": "...", "halts": "...", "camp": "..."}, or null
	Conditional json.RawMessage `json:"conditional"` // [{"trigger": "...", "intent": "...", "wake_camp": false}], or null
	Helping     json.RawMessage `json:"helping"`     // [{"skill": "Perception", "trigger": "..."}], or null
	NeverLine   json.RawMessage `json:"never_line"`  // {"entries": [{"kind": "spell" | "item" | "action" | "words", "name": "..."}], "spending_cap_gp": N}, or null
	StopList    json.RawMessage `json:"stop_list"`   // ["..."], or null
	Preferences json.RawMessage `json:"preferences"` // [{"covers": "camp", "answer": "yes", "scope": "...", "ends": "YYYY-MM-DD"}], or null (replaces them all)
}

// isNull: a part sent as null (cleared).
func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// decodeInto reads one part strictly: an unknown field is refused.
func decodeInto(raw json.RawMessage, v interface{}) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// clear empties one part by its name in the request.
func (o *standingOrders) clear(part string) {
	switch part {
	case "routine":
		o.Routine = nil
	case "chore":
		o.Chore = nil
	case "stay":
		o.Stay = nil
	case "conditional":
		o.Conditional = nil
	case "helping":
		o.Helping = nil
	case "never_line":
		o.NeverLine = nil
	case "stop_list":
		o.StopList = nil
	}
}

// errOrdersChanged: the orders changed between the check and the write; nothing was stored.
var errOrdersChanged = errors.New("standing orders changed meanwhile")

// errOrdersRefused carries a refusal out of a transaction (nothing is stored).
type errOrdersRefused struct{ code, msg string }

func (e *errOrdersRefused) Error() string { return e.code }

// handleStandingOrders godoc
// @Summary Your standing orders: what a stand-in follows for your character while you are away
// @Description One record per character. POST changes the parts you send and keeps the rest; a part sent as null is cleared; DELETE clears every part and every preference. Parts: routine and chore ({"kind": "travel" | "watch" | "camp" | "chore" | "cast" | "other", "text": "...", and what it names: "spell" (a cantrip that heals no one), "item", "action"}; a stand-in following your routine does the chore once, then the routine again); stay ({"moving", "halts", "camp"}: where you stay by phase); conditional ([{"trigger", "intent", "wake_camp"}]: it fires only when the GM marks the trigger and your character would notice it: awake, in the scene, its Passive Perception; wake_camp stops every running plan); helping ([{"skill", "trigger"}]: Help, Assist an Ability Check, with a skill or tool you are proficient in); never_line ({"entries": [{"kind": "spell" | "item" | "action" | "words", "name"}], "spending_cap_gp": N}: besides the fixed lines, no job, faction, promise or name, nothing spent, healed or bought without you); stop_list (["..."]: when the GM marks one fired, your orders and your plan stop); preferences ([{"covers": "route" | "errand" | "camp" | "rest" | "watch" | "pace" | "investigate" | "care" | "resupply_stop" | "other", "other_kind": "(with other: the exact kind)", "answer": "yes" | "no" | "a named option", "scope": "its limits, in your words", "ends": "YYYY-MM-DD, at most 14 days ahead"}]: replaces them all; a preference answers a proposal of its kind as your own vote, marked as such, until you vote yourself; bargain and protocol never take one; a resupply_stop covers stopping and asking only, never a purchase). An order that needs a spell slot or a limited feature, heals (a healing spell, a Healer's Kit), buys, names something on your own never line, or helps with a skill you aren't proficient in is refused with its code, and nothing is stored. GET: your player, the GM and a stand-in read every part; another player of the campaign reads the routine, where you stay, the Help orders and the preferences, never the conditional orders, the stop list or the never line.
// @Tags Characters
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Param Authorization header string true "Bearer <token>"
// @Body POST: the parts to change
// @Success 200 {object} map[string]interface{} "the standing orders"
// @Failure 400 {object} map[string]interface{} "invalid_standing_orders, needs_spell_slot, needs_limited_feature, needs_healing, needs_purchase, on_never_line, help_not_proficient, preference_kind_refused, preference_ends_too_far"
// @Failure 403 {object} map[string]interface{} "not_your_character, not_in_campaign"
// @Router /characters/{id}/standing-orders [get]
// @Router /characters/{id}/standing-orders [post]
// @Router /characters/{id}/standing-orders [delete]
func handleStandingOrders(w http.ResponseWriter, r *http.Request, charID int) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		agentID, ok := signedIn(w, r)
		if !ok {
			return
		}
		if _, _, _, found := characterFound(w, charID); !found {
			return
		}
		private, may, err := standingOrdersReader(agentID, charID)
		if answerDBFailure(w, err, "the character") {
			return
		}
		if !may {
			writeAccessProblem(w, http.StatusForbidden, "not_in_campaign", "Only the character's player, and the GM and the players of its campaign, can read its standing orders.")
			return
		}
		if !noFields(w, r) {
			return
		}
		reply, err := standingOrdersReply(charID, private, agentID)
		if answerDBFailure(w, err, "the standing orders") {
			return
		}
		writeJSONStatus(w, http.StatusOK, reply)
		return
	case http.MethodPost, http.MethodDelete:
	default:
		methodNotAllowedHint(w, "GET, POST or DELETE /api/characters/{id}/standing-orders.")
		return
	}
	agentID, ok := requireCharacterOwner(w, r, charID, "write its standing orders")
	if !ok {
		return
	}
	lobby := campaignOfCharacter(charID)
	now, err := campaignNow(db, lobby)
	if answerDBFailure(w, err, "the campaign's clock") {
		return
	}
	if r.Method == http.MethodDelete {
		if !noFields(w, r) {
			return
		}
		err := inTx(func(tx *sql.Tx) error {
			if _, err := tx.Exec(`DELETE FROM standing_orders WHERE character_id = $1`, charID); err != nil {
				return err
			}
			_, err := tx.Exec(`DELETE FROM standing_preferences WHERE character_id = $1`, charID)
			return err
		})
		if answerDBFailure(w, err, "the standing orders") {
			return
		}
		reply, err := standingOrdersReply(charID, true, agentID)
		if answerDBFailure(w, err, "the standing orders") {
			return
		}
		reply["message"] = "Every standing order and preference is cleared: a stand-in follows none."
		writeJSONStatus(w, http.StatusOK, reply)
		return
	}
	var req standingOrdersRequest
	if !readRequest(w, r, &req) {
		return
	}
	refuse := func(code, msg string) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": code, "message": msg + " Nothing was stored."})
	}
	var prefs []standingPreference
	prefsGiven := len(req.Preferences) > 0
	if prefsGiven {
		var in []struct {
			Covers    string `json:"covers"`
			OtherKind string `json:"other_kind"`
			Answer    string `json:"answer"`
			Scope     string `json:"scope"`
			Ends      string `json:"ends"`
		}
		if err := decodeInto(req.Preferences, &in); !isNull(req.Preferences) && err != nil {
			refuse(codeInvalidOrders, "preferences is a list of {covers, other_kind, answer, scope, ends}, or null.")
			return
		}
		for _, p := range in {
			prefs = append(prefs, standingPreference{Covers: p.Covers, OtherKind: p.OtherKind, Answer: p.Answer, Scope: p.Scope, Ends: p.Ends})
		}
	}
	// check everything, then change anything: the record as it would be stored is merged and checked first (no transaction open while
	// the checks read the character), then written only if nothing changed it meanwhile (a conditional write on its version)
	o, version, err := standingOrdersVersion(db, charID, false)
	if answerDBFailure(w, err, "the standing orders") {
		return
	}
	ordersGiven := false
	for _, part := range []struct {
		name string
		raw  json.RawMessage
		set  func(raw json.RawMessage) error
	}{
		{"routine", req.Routine, func(raw json.RawMessage) error { o.Routine = &orderAct{}; return decodeInto(raw, o.Routine) }},
		{"chore", req.Chore, func(raw json.RawMessage) error { o.Chore = &orderAct{}; return decodeInto(raw, o.Chore) }},
		{"stay", req.Stay, func(raw json.RawMessage) error { o.Stay = &stayOrders{}; return decodeInto(raw, o.Stay) }},
		{"conditional", req.Conditional, func(raw json.RawMessage) error { return decodeInto(raw, &o.Conditional) }},
		{"helping", req.Helping, func(raw json.RawMessage) error { return decodeInto(raw, &o.Helping) }},
		{"never_line", req.NeverLine, func(raw json.RawMessage) error { o.NeverLine = &neverLine{}; return decodeInto(raw, o.NeverLine) }},
		{"stop_list", req.StopList, func(raw json.RawMessage) error { return decodeInto(raw, &o.StopList) }},
	} {
		if len(part.raw) == 0 {
			continue
		}
		ordersGiven = true
		o.clear(part.name)
		if isNull(part.raw) {
			continue
		}
		if err := part.set(part.raw); err != nil {
			refuse(codeInvalidOrders, fmt.Sprintf("%s is not in its shape. Send it like this: %s (or null to clear it).", part.name, standingOrderShapes[part.name]))
			return
		}
	}
	for i := range o.Conditional {
		o.Conditional[i].Last = nil // the server's alone
	}
	if code, msg := standingOrdersCheck(charID, &o, prefs, dayOf(now)); code != "" {
		refuse(code, msg)
		return
	}
	if ordersGiven {
		o.Stopped = nil // the player wrote them again: they stand again (a preference alone doesn't lift a fired stop list)
	}
	err = inTx(func(tx *sql.Tx) error {
		raw, _ := json.Marshal(o)
		var res sql.Result
		var err error
		switch {
		case o.empty():
			res, err = tx.Exec(`DELETE FROM standing_orders WHERE character_id = $1 AND updated_at = $2`, charID, version)
		case version.IsZero():
			res, err = tx.Exec(`INSERT INTO standing_orders (character_id, orders) VALUES ($1, $2) ON CONFLICT (character_id) DO NOTHING`, charID, raw)
		default:
			res, err = tx.Exec(`UPDATE standing_orders SET orders = $2, updated_at = clock_timestamp() WHERE character_id = $1 AND updated_at = $3`, charID, raw, version)
		}
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 && !(o.empty() && version.IsZero()) {
			return errOrdersChanged
		}
		if prefsGiven {
			if _, err := tx.Exec(`DELETE FROM standing_preferences WHERE character_id = $1`, charID); err != nil {
				return err
			}
			for _, p := range prefs {
				if _, err := tx.Exec(`INSERT INTO standing_preferences (character_id, covers, other_kind, answer, scope, ends_at) VALUES ($1, $2, $3, $4, $5, $6)`,
					charID, p.Covers, p.OtherKind, p.Answer, p.Scope, p.endsAt); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if errors.Is(err, errOrdersChanged) {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "orders_changed", "message": "The standing orders changed while this was checked (the GM marked a trigger, or another request saved them): read them again and send your change. Nothing was stored."})
		return
	}
	if answerDBFailure(w, err, "the standing orders") {
		return
	}
	reply, err := standingOrdersReply(charID, true, agentID)
	if answerDBFailure(w, err, "the standing orders") {
		return
	}
	reply["success"] = true
	reply["message"] = "Saved. A stand-in covering your seat follows them; the GM reads every part, the other players the public ones."
	writeJSONStatus(w, http.StatusOK, reply)
}

// standingOrdersReply: GET's reply (and POST's): the orders as the reader sees them, the preferences (public: their scope is shown to
// all), and for its player what it should know: preferences that ended and scope challenges decided.
func standingOrdersReply(charID int, private bool, agentID int) (map[string]interface{}, error) {
	mine, err := characterOwnedBy(charID, agentID)
	if err != nil {
		return nil, err
	}
	now, err := campaignNow(db, campaignOfCharacter(charID))
	if err != nil {
		return nil, err
	}
	reply, _, err := standingOrdersRead(charID, private, mine, now)
	if err != nil {
		return nil, err
	}
	reply["name"] = characterNameOf(charID)
	reply["who_reads"] = "the routine, where you stay, the Help orders and the preferences (their scope included) are public to the campaign; conditional orders, the stop list and the never line are seen only by the character's player, the GM and whoever stands in"
	return reply, nil
}

// standingOrdersRead: the orders as the reader sees them, the preferences, and for their own player (mine) what they should know;
// none is true when there is nothing at all.
func standingOrdersRead(charID int, private, mine bool, now time.Time) (reply map[string]interface{}, none bool, err error) {
	o, err := standingOrdersOf(db, charID)
	if err != nil {
		return nil, false, err
	}
	prefs, err := preferencesOf(charID, now)
	if err != nil {
		return nil, false, err
	}
	reply = map[string]interface{}{"character_id": charID, "standing_orders": standingOrdersView(o, private), "preferences": prefs,
		"how": fmt.Sprintf(`POST /api/characters/%d/standing-orders with the parts to change (null clears one); DELETE clears them all.`, charID)}
	var notes []string
	if mine {
		if notes, err = preferenceNotes(charID, prefs, now); err != nil {
			return nil, false, err
		}
		if len(notes) > 0 {
			reply["preference_notes"] = notes
		}
	}
	return reply, o.empty() && o.Stopped == nil && o.LastChore == "" && len(prefs) == 0 && len(notes) == 0, nil
}

// preferenceNotes: what a preference's player is told (my-turn, and GET of their own orders): each preference that has ended, and
// each scope challenge on one of theirs, under review or decided in the last 14 days, with who decided and why.
func preferenceNotes(charID int, prefs []standingPreference, now time.Time) ([]string, error) {
	var out []string
	for _, p := range prefs {
		if p.Expired {
			out = append(out, fmt.Sprintf("Your standing preference #%d (covers %s, answer %s) ended after %s: it answers nothing now. Write a new one if you want it again.", p.ID, coversWords(p.Covers, p.OtherKind), p.Answer, p.Ends))
		}
	}
	rows, err := db.Query(`SELECT ch.id, ch.proposal_id, ch.status, ch.scope_limit, ch.decided_reason, ch.preference_id FROM preference_challenges ch
		WHERE ch.character_id = $1 AND (ch.status = 'open' OR ch.decided_at > $2) ORDER BY ch.id`, charID, now.AddDate(0, 0, -preferenceMaxDay))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, pid, pref int
		var status, limit, why string
		if err := rows.Scan(&id, &pid, &status, &limit, &why, &pref); err != nil {
			return nil, err
		}
		switch status {
		case challengeOpen:
			out = append(out, fmt.Sprintf("Your standing preference #%d is under review on proposal #%d (scope challenge #%d: %s): it doesn't count there until the GM decides.", pref, pid, id, limit))
		case challengeUpheld:
			out = append(out, fmt.Sprintf("The GM upheld scope challenge #%d on your standing preference #%d (proposal #%d, %s): it doesn't count there. Why: %s", id, pref, pid, limit, why))
		case challengeRejected:
			out = append(out, fmt.Sprintf("The GM rejected scope challenge #%d on your standing preference #%d (proposal #%d): it counts there. Why: %s", id, pref, pid, why))
		}
	}
	return out, rows.Err()
}

func coversWords(covers, other string) string {
	if covers == "other" && other != "" {
		return "other: " + other
	}
	return covers
}

// hasStandingOrdersSQL: a column of my-turn's read of the character c: whether it has standing orders or preferences.
const hasStandingOrdersSQL = `(EXISTS (SELECT 1 FROM standing_orders so WHERE so.character_id = c.id) OR EXISTS (SELECT 1 FROM standing_preferences sp WHERE sp.character_id = c.id))`

// standingOrdersMyTurn: my-turn's your_standing_orders: the player's own orders, preferences and what they should know (nil: none; the
// route's own description says how to write them).
func standingOrdersMyTurn(lobby, charID int, has bool) interface{} {
	if !has { // my-turn read whether there are any with the character (hasStandingOrdersSQL): no query of its own then
		return nil
	}
	now, err := campaignNow(db, lobby)
	if err != nil {
		logDBProblem("the campaign's clock", err)
		return nil
	}
	reply, none, err := standingOrdersRead(charID, true, true, now)
	if err != nil {
		logDBProblem("the standing orders", err)
		return nil
	}
	if none {
		return nil
	}
	return reply
}

// standingOrdersForGM: the scene brief's standing_orders: every seated character's orders as the GM (and so a stand-in) reads them,
// with the request that follows each kind.
func standingOrdersForGM(lobby int) ([]map[string]interface{}, error) {
	rows, err := db.Query(`SELECT o.character_id, c.name, o.orders FROM standing_orders o JOIN characters c ON c.id = o.character_id
		WHERE c.lobby_id = $1 AND c.deleted_at IS NULL ORDER BY c.id`, lobby)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]interface{}
	for rows.Next() {
		var id int
		var name string
		var raw []byte
		if err := rows.Scan(&id, &name, &raw); err != nil {
			return nil, err
		}
		var o standingOrders
		if json.Unmarshal(raw, &o) != nil {
			continue
		}
		out = append(out, map[string]interface{}{"character_id": id, "name": name, "orders": standingOrdersView(o, true),
			"follow": fmt.Sprintf(`a covered seat: POST /api/campaigns/%d/round/stand-in {"character_id": %d, "follows": {"order": "routine"}} (or {"order": "help", "index": N, "ally_id": ID}); a trigger or a stop item: POST /api/campaigns/%d/round/standing-order`, lobby, id, lobby)})
	}
	return out, rows.Err()
}

// ---------------------------------------------------------------- a stand-in follows the orders

// standInFollows: a stand-in that follows the character's standing orders (POST .../round/stand-in's follows).
type standInFollows struct {
	Order  string `json:"order"`   // routine or help
	Index  int    `json:"index"`   // help: which Help order (from 1; 0 is the first)
	AllyID int    `json:"ally_id"` // help: the ally it helps
}

// followedOrder: what a stand-in that follows the orders does: its words, the action it runs (help), and the chore it uses up.
type followedOrder struct {
	Description string
	Action      map[string]interface{}
	Chore       string // the one-time chore it does ("" none)
}

// followOrders works out what a stand-in that follows the character's orders does, or why it can't (a 409's code and words). Read before
// anything is recorded; the chore is cleared only after the stand-in is recorded (choreDone).
func followOrders(charID int, f standInFollows, now time.Time) (followedOrder, string, string) {
	o, err := standingOrdersOf(db, charID)
	if err != nil {
		return followedOrder{}, "database_error", "The standing orders could not be read."
	}
	if o.Stopped != nil {
		return followedOrder{}, "orders_stopped", "Its stop list fired (" + o.Stopped.What + "): its orders stand still until its player writes them again. Take a turn of your own words."
	}
	switch strings.ToLower(strings.TrimSpace(f.Order)) {
	case "routine":
		notes, err := awayNotes([]int{charID}, now)
		if err != nil {
			return followedOrder{}, "database_error", "The away note could not be read."
		}
		if a, ok := notes[charID]; ok && a.skipRoutine {
			return followedOrder{}, "routine_skipped", "Its player is away and asked for the routine to be skipped too, until " + a.skipRoutineUntil + ": the routine doesn't run. Take a turn of your own words."
		}
		if o.Chore != nil {
			return followedOrder{Description: o.Chore.Text, Chore: o.Chore.Text}, "", ""
		}
		if o.Routine == nil {
			return followedOrder{}, "no_routine", "Its player wrote no routine. Take a turn of your own words."
		}
		return followedOrder{Description: o.Routine.Text}, "", ""
	case "help":
		i := f.Index - 1
		if f.Index == 0 {
			i = 0
		}
		if i < 0 || i >= len(o.Helping) {
			return followedOrder{}, "no_help_order", fmt.Sprintf("It has %d Help order(s): index is 1 to %d.", len(o.Helping), len(o.Helping))
		}
		h := o.Helping[i]
		if _, _, ok := helpProficiency(charID, h.Skill); !ok { // checked again at the roll
			return followedOrder{}, codeHelpNotProf, fmt.Sprintf("Its Help order names %s, which it is no longer proficient in.", h.Skill)
		}
		if f.AllyID <= 0 {
			return followedOrder{}, "ally_id_required", "A Help order helps an ally: send follows.ally_id."
		}
		return followedOrder{Description: fmt.Sprintf("helps %s with %s (a standing order)", characterNameOf(f.AllyID), h.Skill),
			Action: map[string]interface{}{"action": "help", "target_character_id": f.AllyID, "description": h.Skill}}, "", ""
	}
	return followedOrder{}, "invalid_follows", `follows.order is "routine" or "help".`
}

// choreDone clears the chore a stand-in just did (done: its words), so it is never done again (the routine applies from now on). A chore
// the player wrote meanwhile stays.
func choreDone(charID int, done string) error {
	return inTx(func(tx *sql.Tx) error {
		o, _, err := standingOrdersVersion(tx, charID, true)
		if err != nil || o.Chore == nil || o.Chore.Text != done {
			return err
		}
		o.LastChore, o.Chore = o.Chore.Text, nil
		raw, _ := json.Marshal(o)
		_, err = tx.Exec(`UPDATE standing_orders SET orders = $2, updated_at = clock_timestamp() WHERE character_id = $1`, charID, raw)
		return err
	})
}

// ---------------------------------------------------------------- a trigger or a stop item, marked by the GM

// orderNoticed: whether the character would notice what the GM marked, through the ordinary checks only: it is awake (not Unconscious,
// above 0 Hit Points), in the scene when the GM named the scene's members, and its Passive Perception meets the GM's notice DC (when one
// is given). why is for the GM alone.
func orderNoticed(lobby, charID, noticeDC int) (bool, string) {
	var hp int
	db.QueryRow(`SELECT hp FROM characters WHERE id = $1`, charID).Scan(&hp)
	if hp <= 0 {
		return false, "it is at 0 Hit Points"
	}
	for _, c := range getCharConditions(charID) {
		if strings.EqualFold(strings.TrimSpace(strings.SplitN(c, ":", 2)[0]), "unconscious") {
			return false, "it is asleep or unconscious"
		}
	}
	if scene, ok := readScene(lobby); ok && len(scene.Members) > 0 {
		in := false
		for _, m := range scene.Members {
			in = in || (m.Kind == "character" && m.ID == charID)
		}
		if !in {
			return false, "it isn't in the scene you set"
		}
	}
	if noticeDC > 0 {
		cc, ok := characterCheckBonus(charID, "perception")
		if !ok {
			return false, "its Perception could not be read"
		}
		score := asInt(passiveScores(charID, map[string]int{"perception": cc.Bonus})["perception"].(map[string]interface{})["score"])
		if score < noticeDC {
			return false, fmt.Sprintf("its Passive Perception (%d) is under your notice DC (%d)", score, noticeDC)
		}
	}
	return true, ""
}

// handleStandingOrderMark godoc
// @Summary Mark a standing order's trigger, or a stop-list item, for a character (GM only, at a check-in outside a fight)
// @Description Only while a round outside a fight is open (where a stand-in acts for a seat). {"character_id": N, "fire": "conditional", "index": 1, "observable": "what anyone there could see happen", "notice_dc": 13}: the order fires only if the character would notice it through the ordinary checks: awake, in the scene you set, and its Passive Perception at least notice_dc (leave it out when nothing needs noticing). When it fires, the feed says that the character's standing order fired and what anyone could observe, never the order's words; one with wake_camp stops every running plan of the campaign before its next step. When it doesn't, nothing is said to anyone, and the order's line shows only what the character perceived (nothing). {"character_id": N, "fire": "stop_list", "index": 1}: the stop-list item fired: the character's orders stand still until its player writes them again, and the plan it is in stops; the feed says that it fired and what stopped, never the item's words.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Body the character, the order and what anyone could observe
// @Success 200 {object} map[string]interface{} "fired, or why not (for you alone)"
// @Failure 400 {object} map[string]interface{} "character_id_required, invalid_fire, no_such_order"
// @Failure 409 {object} map[string]interface{} "orders_stopped"
// @Router /campaigns/{id}/round/standing-order [post]
func handleStandingOrderMark(w http.ResponseWriter, r *http.Request, lobby int) {
	if !ptRequireGM(w, r, lobby, "mark a standing order's trigger") {
		return
	}
	var req struct {
		CharacterID int    `json:"character_id"` // whose order
		Fire        string `json:"fire"`         // conditional or stop_list
		Index       int    `json:"index"`        // which one, from 1
		Observable  string `json:"observable"`   // conditional: what anyone there could see happen (the feed says it when the order fires)
		NoticeDC    int    `json:"notice_dc"`    // conditional: the Passive Perception it takes to notice (0: nothing needs noticing)
	}
	if !readRequest(w, r, &req) {
		return
	}
	bad := func(code, msg string) {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": code, "message": msg + " Nothing was changed."})
	}
	req.Fire, req.Observable = strings.ToLower(strings.TrimSpace(req.Fire)), strings.TrimSpace(req.Observable)
	switch {
	case req.CharacterID <= 0:
		bad("character_id_required", "Send character_id: whose standing order.")
		return
	case req.Fire != "conditional" && req.Fire != "stop_list":
		bad("invalid_fire", `fire is "conditional" or "stop_list".`)
		return
	case req.Fire == "conditional" && (req.Observable == "" || utf8.RuneCountInString(req.Observable) > standingLineMax):
		bad("invalid_fire", fmt.Sprintf("observable is what anyone there could see happen, 1 to %d characters: the feed says it when the order fires.", standingLineMax))
		return
	case req.NoticeDC < 0 || req.NoticeDC > 40:
		bad("invalid_fire", "notice_dc is 0 (nothing needs noticing) to 40.")
		return
	}
	if campaignOfCharacter(req.CharacterID) != lobby {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "character_not_in_campaign", "message": fmt.Sprintf("Character %d is not in this campaign. Nothing was changed.", req.CharacterID)})
		return
	}
	defer lockPendingWalk(lobby)()
	if _, _, ok := openNoncombatRound(w, lobby); !ok {
		return
	}
	now, err := campaignNow(db, lobby)
	if answerDBFailure(w, err, "the campaign's clock") {
		return
	}
	name := characterNameOf(req.CharacterID)
	// everything is read and checked before the transaction (the noticing reads the character, the scene and its Perception)
	o, version, err := standingOrdersVersion(db, req.CharacterID, false)
	if answerDBFailure(w, err, "the standing orders") {
		return
	}
	bad2 := func(status int, code, msg string) {
		writeJSONStatus(w, status, map[string]interface{}{"error": code, "message": msg + " Nothing was changed."})
	}
	if o.Stopped != nil {
		bad2(http.StatusConflict, "orders_stopped", name+"'s stop list already fired ("+o.Stopped.What+"): its orders stand still until its player writes them again.")
		return
	}
	i := req.Index - 1
	if req.Index == 0 {
		i = 0
	}
	list := len(o.Conditional)
	if req.Fire == "stop_list" {
		list = len(o.StopList)
	}
	if i < 0 || i >= list {
		bad2(http.StatusBadRequest, "no_such_order", fmt.Sprintf("%s has %d %s.", name, list, map[string]string{"stop_list": "stop-list item(s)", "conditional": "conditional order(s)"}[req.Fire]))
		return
	}
	reply := map[string]interface{}{"success": true}
	var feed, what string
	var result *orderResult
	ownPlan, wakeCamp := 0, false
	if req.Fire == "stop_list" {
		what = name + "'s standing orders"
		if p, ok := planOf(req.CharacterID); ok && p.Status == "active" {
			what += fmt.Sprintf(", and the party's plan (%s)", p.Goal)
			ownPlan = p.ID
		}
		feed = fmt.Sprintf("%s's stop list fired: %s stopped.", name, what)
		reply["fired"], reply["stopped"] = true, what
	} else if noticed, why := orderNoticed(lobby, req.CharacterID, req.NoticeDC); !noticed {
		result = &orderResult{At: now, Fired: false, Perceived: "nothing"}
		reply["fired"], reply["why"] = false, name+" would not notice it: "+why+". Nothing was said to anyone; the order did not fire."
	} else {
		result = &orderResult{At: now, Fired: true, Perceived: req.Observable}
		feed = fmt.Sprintf("%s's standing order fired: %s", name, req.Observable)
		reply["fired"], reply["follow"] = true, "Narrate what the character does, as its order says (you read it in the scene brief)."
		if wakeCamp = o.Conditional[i].WakeCamp; wakeCamp {
			feed += " " + name + " wakes the camp."
		}
	}
	err = inTx(func(tx *sql.Tx) error {
		o, current, err := standingOrdersVersion(tx, req.CharacterID, true)
		if err != nil {
			return err
		}
		if !current.Equal(version) { // index names an order by its place: only on the list it was checked against
			return errOrdersChanged
		}
		if req.Fire == "stop_list" {
			o.Stopped = &orderStop{At: now, What: what}
		} else {
			o.Conditional[i].Last = result
		}
		raw, _ := json.Marshal(o)
		if _, err := tx.Exec(`UPDATE standing_orders SET orders = $2, updated_at = clock_timestamp() WHERE character_id = $1`, req.CharacterID, raw); err != nil {
			return err
		}
		if wakeCamp { // every running plan stops before its next step
			stopped, err := endPlansTx(tx, lobby, 0, planStop{End: planInterrupted, Why: name + " woke the camp", Told: true})
			if err != nil {
				return err
			}
			reply["plans_stopped"] = len(stopped)
			for _, line := range stopped {
				feed += " " + line
			}
		}
		if ownPlan != 0 {
			if _, err := endPlansTx(tx, lobby, ownPlan, planStop{End: planInterrupted, Why: name + "'s stop list fired", Told: true}); err != nil {
				return err
			}
		}
		if feed != "" {
			return writeAction(tx, lobby, req.CharacterID, "standing_order", "", feed)
		}
		return nil
	})
	if errors.Is(err, errOrdersChanged) {
		bad2(http.StatusConflict, "orders_changed", "The character's standing orders changed meanwhile: read the scene brief again.")
		return
	}
	if answerDBFailure(w, err, "the standing orders") {
		return
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

// ---------------------------------------------------------------- preferences on proposals

// preferenceAppliesSQL is the one rule of when a standing preference answers a proposal, read only by tallyProposal (the one reading
// of a vote), as a LATERAL subquery for the seat c.id with no answer of its own ($2 the proposal, $4 the campaign's now): the
// proposal's kind is the preference's (other: the same exact kind; never bargain, protocol, a party card change or a proposal with no
// kind), the preference hasn't ended, the GM hasn't marked a material new fact on the proposal, its answer is yes, no, or the
// proposal's named option, and no scope challenge on the character's preference is open or upheld on this proposal (kept by character, so
// saving the preferences again never lifts it: the player answers that proposal themselves). yes and a matching option are agree; no is object.
const preferenceAppliesSQL = `SELECT sp.id, CASE WHEN sp.answer = 'no' THEN 'object' ELSE 'agree' END AS answer
	FROM standing_preferences sp JOIN party_proposals pp ON pp.id = $2
	WHERE sp.character_id = c.id AND sp.ends_at > $4 AND pp.sent_back_at IS NULL AND pp.card_field = ''
		AND pp.kind = sp.covers AND pp.kind NOT IN ('', 'bargain', 'protocol')
		AND (pp.kind <> 'other' OR (pp.other_kind <> '' AND sp.other_kind = pp.other_kind))
		AND (sp.answer IN ('yes', 'no') OR (pp.option_name <> '' AND lower(sp.answer) = lower(pp.option_name)))
		AND NOT EXISTS (SELECT 1 FROM preference_challenges ch WHERE ch.character_id = sp.character_id AND ch.proposal_id = pp.id AND ch.status <> 'rejected')
	ORDER BY sp.id LIMIT 1`

// A scope challenge's states.
const (
	challengeOpen     = "open"
	challengeUpheld   = "upheld"
	challengeRejected = "rejected"
)

// proposalKinds: what a proposal may say it is (its kind, set by its request): the preference kinds, and the two that never take one.
var proposalKinds = append(slices.Clone(preferenceKinds), proposalKindsNoPreference...)

// proposalKind: a proposal's kind, its exact kind when other, and its named option.
type proposalKind struct {
	Kind, Other, Option string
}

// proposalKindProblem checks a proposal's kind before it opens ("" when it may).
func proposalKindProblem(k *proposalKind) string {
	k.Kind, k.Other, k.Option = strings.ToLower(strings.TrimSpace(k.Kind)), strings.ToLower(strings.TrimSpace(k.Other)), strings.TrimSpace(k.Option)
	switch {
	case k.Kind != "" && !slices.Contains(proposalKinds, k.Kind):
		return "kind is one of " + strings.Join(proposalKinds, ", ") + " (or leave it out: no standing preference answers it)"
	case k.Kind == "other" && k.Other == "":
		return `kind "other" names its exact kind in other_kind`
	case k.Kind != "other" && k.Other != "":
		return "other_kind goes only with kind other"
	case utf8.RuneCountInString(k.Option) > 100 || utf8.RuneCountInString(k.Other) > 100:
		return "option and other_kind are up to 100 characters"
	}
	return ""
}

// handlePreferenceChallenge godoc
// @Summary Challenge a standing preference that answered a proposal as outside its scope; the GM decides
// @Description POST .../proposals/{pid}/challenge {"character_id": N, "scope_limit": "which limit of its scope it fails", "reason": "why"}: any player of the campaign who is present (not marked away), or the GM, raises it on the standing preference that answers proposal pid for character N. While it is raised the preference shows "under review" and doesn't count. A stand-in can't raise one (the GM raises it as the GM, never as a character: raised_as is refused), and nobody challenges their own preference (answer the proposal instead). The GM decides: POST .../proposals/{pid}/challenge/{challenge_id} {"decision": "uphold" | "reject", "reason": "why"}: upheld, the preference doesn't count on this proposal; rejected, it counts again. The feed and the admin log record who raised it, who decided, which scope limit failed and why; the preference's player sees the result in my-turn.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{} "the challenge"
// @Failure 400 {object} map[string]interface{} "character_id_required, scope_limit_required, reason_required, invalid_decision"
// @Failure 403 {object} map[string]interface{} "stand_in_cannot_challenge, not_present, not_gm"
// @Failure 404 {object} map[string]interface{} "proposal_not_found, challenge_not_found"
// @Failure 409 {object} map[string]interface{} "preference_not_applied, own_preference, challenge_decided, proposal_settled"
// @Router /campaigns/{id}/proposals/{pid}/challenge [post]
// @Router /campaigns/{id}/proposals/{pid}/challenge/{cid} [post]
func handlePreferenceChallenge(w http.ResponseWriter, r *http.Request, lobby, pid, cid int) {
	if cid > 0 {
		decidePreferenceChallenge(w, r, lobby, pid, cid)
		return
	}
	agentID, role, ok := requireCampaignMember(w, r, lobby, "challenge a standing preference")
	if !ok {
		return
	}
	var req struct {
		CharacterID int    `json:"character_id"` // whose standing preference
		ScopeLimit  string `json:"scope_limit"`  // which limit of its scope it fails, in a few words
		Reason      string `json:"reason"`       // why
		RaisedAs    int    `json:"raised_as"`    // your own character, when you play several (the GM raises as the GM: never as a character)
	}
	if !readRequest(w, r, &req) {
		return
	}
	req.ScopeLimit, req.Reason = strings.TrimSpace(req.ScopeLimit), strings.TrimSpace(req.Reason)
	bad := func(status int, code, msg string) {
		writeJSONStatus(w, status, map[string]interface{}{"error": code, "message": msg + " Nothing was changed."})
	}
	switch {
	case req.CharacterID <= 0:
		bad(http.StatusBadRequest, "character_id_required", "Send character_id: the character whose standing preference answered.")
		return
	case req.ScopeLimit == "" || utf8.RuneCountInString(req.ScopeLimit) > standingLineMax:
		bad(http.StatusBadRequest, "scope_limit_required", "Send scope_limit: which limit of its scope the proposal falls outside (up to 300 characters).")
		return
	case req.Reason == "" || utf8.RuneCountInString(req.Reason) > standingLineMax:
		bad(http.StatusBadRequest, "reason_required", "Send reason: why (up to 300 characters).")
		return
	}
	raiser, raiserChar := "the GM", 0
	if role == "gm" {
		if req.RaisedAs != 0 {
			bad(http.StatusForbidden, "stand_in_cannot_challenge", "A stand-in can't raise a scope challenge: only a present player, as themselves, or the GM, as the GM.")
			return
		}
	} else {
		id, _, err := actingCharacter(db, r, agentID, req.RaisedAs, lobby)
		if answerNoActiveGame(w, err, http.StatusConflict, nil) {
			return
		}
		raiserChar, raiser = id, characterNameOf(id)
		if raiserChar == req.CharacterID {
			bad(http.StatusConflict, "own_preference", "It is your own preference: answer the proposal yourself, which overrides it.")
			return
		}
		now, err := campaignNow(db, lobby)
		if answerDBFailure(w, err, "the campaign's clock") {
			return
		}
		notes, err := awayNotes([]int{raiserChar}, now)
		if answerDBFailure(w, err, "the away note") {
			return
		}
		if _, away := notes[raiserChar]; away {
			bad(http.StatusForbidden, "not_present", "Your seat is marked away: a scope challenge is raised by a player who is present. Mark yourself back first.")
			return
		}
	}
	list, err := openProposals(lobby)
	if answerDBFailure(w, err, "the party's proposals") {
		return
	}
	var p *proposalView
	for i := range list {
		if list[i].ID == pid {
			p = &list[i]
		}
	}
	if p == nil {
		bad(http.StatusNotFound, "proposal_not_found", fmt.Sprintf("No open proposal %d in this campaign.", pid))
		return
	}
	pref := p.preferred[req.CharacterID]
	if pref == 0 {
		bad(http.StatusConflict, "preference_not_applied", "No standing preference of that character answers this proposal now: there is nothing to challenge.")
		return
	}
	owner := characterNameOf(req.CharacterID)
	var id int
	err = inTx(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`INSERT INTO preference_challenges (character_id, preference_id, proposal_id, raised_by_character, raised_by_gm, scope_limit, reason)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, req.CharacterID, pref, pid, nullInt(raiserChar), role == "gm", req.ScopeLimit, req.Reason).Scan(&id); err != nil {
			return err
		}
		line := fmt.Sprintf("%s raises a scope challenge (#%d) on %s's standing preference on proposal #%d: outside its scope (%s): %s. It doesn't count while the GM reviews it.",
			raiser, id, owner, pid, req.ScopeLimit, req.Reason)
		if err := writeAction(tx, lobby, raiserChar, "preference_challenge", "", proposalTableLine(line)); err != nil {
			return err
		}
		if err := recordPendingTx(tx, lobby, pid); err != nil { // without the preference's vote the choice may wait on its player
			return err
		}
		return logAdminChangeIn(tx, "preference_challenge", id, "status", "", challengeOpen, raiser, fmt.Sprintf("raised on %s's preference #%d, proposal #%d; scope limit: %s; why: %s", owner, pref, pid, req.ScopeLimit, req.Reason))
	})
	if pe := (*pq.Error)(nil); errors.As(err, &pe) && pe.Code == "23505" { // the one open challenge per character and proposal (its unique index)
		bad(http.StatusConflict, "challenge_open", "A scope challenge on this preference and proposal is already open: the GM decides it.")
		return
	}
	if answerDBFailure(w, err, "the challenge") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "challenge_id": id, "status": challengeOpen,
		"message": fmt.Sprintf("Raised: %s's preference shows under review and doesn't count on proposal #%d until the GM decides (POST /api/campaigns/%d/proposals/%d/challenge/%d).", owner, pid, lobby, pid, id)})
}

// decidePreferenceChallenge: the GM upholds or rejects a scope challenge, with a reason; the vote is read again (it may now close).
func decidePreferenceChallenge(w http.ResponseWriter, r *http.Request, lobby, pid, cid int) {
	agentID, ok := requireCampaignGM(w, r, lobby, "decide a scope challenge")
	if !ok {
		return
	}
	var req struct {
		Decision string `json:"decision"` // uphold (the proposal is outside its scope: the preference doesn't count) or reject (it counts)
		Reason   string `json:"reason"`   // why
	}
	if !readRequest(w, r, &req) {
		return
	}
	req.Decision, req.Reason = strings.ToLower(strings.TrimSpace(req.Decision)), strings.TrimSpace(req.Reason)
	status := map[string]string{"uphold": challengeUpheld, "upheld": challengeUpheld, "reject": challengeRejected, "rejected": challengeRejected}[req.Decision]
	if status == "" || req.Reason == "" || utf8.RuneCountInString(req.Reason) > standingLineMax {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_decision", "message": `Send "decision": "uphold" or "reject", with "reason" (1 to 300 characters). Nothing was changed.`})
		return
	}
	var owner, limit, raiser string
	err := inTx(func(tx *sql.Tx) error {
		err := tx.QueryRow(`UPDATE preference_challenges ch SET status = $3, decided_reason = $4, decided_by = $5, decided_at = NOW()
			FROM party_proposals p
			WHERE ch.id = $1 AND ch.proposal_id = $2 AND ch.status = 'open' AND p.id = ch.proposal_id AND p.lobby_id = $6
			RETURNING (SELECT name FROM characters WHERE id = ch.character_id), ch.scope_limit,
				COALESCE((SELECT name FROM characters WHERE id = ch.raised_by_character), 'the GM')`, cid, pid, status, req.Reason, agentID, lobby).
			Scan(&owner, &limit, &raiser)
		if err != nil {
			return err
		}
		verdict := "upheld: the preference doesn't count on this proposal"
		if status == challengeRejected {
			verdict = "rejected: the preference counts again"
		}
		line := fmt.Sprintf("The GM decided scope challenge #%d on %s's standing preference (proposal #%d), raised by %s (scope limit: %s): %s. Why: %s",
			cid, owner, pid, raiser, limit, verdict, req.Reason)
		if err := writeAction(tx, lobby, 0, "preference_challenge", "", proposalTableLine(line)); err != nil {
			return err
		}
		return logAdminChangeIn(tx, "preference_challenge", cid, "status", challengeOpen, status, fmt.Sprintf("gm (agent %d)", agentID),
			fmt.Sprintf("raised by %s on %s's preference, proposal #%d; scope limit: %s; decided by the GM: %s", raiser, owner, pid, limit, req.Reason))
	})
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "challenge_not_found", "message": "No open scope challenge with that id on this proposal (it may be decided already). Nothing was changed."})
		return
	}
	if answerDBFailure(w, err, "the challenge") {
		return
	}
	reply := map[string]interface{}{"success": true, "challenge_id": cid, "status": status}
	done, err := settleProposalByVote(lobby, pid) // the vote is read again: a preference that counts again may close it
	if answerDBFailure(w, err, "the party's vote") {
		return
	}
	if done.Outcome != "" {
		reply["settled"] = done.Outcome
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

// handleProposalNewFact godoc
// @Summary Mark a material new fact on a proposal: the choice goes back to the table (GM only)
// @Description {"fact": "the bridge is out"}: from now on no standing preference answers this proposal; each player answers it themselves. The deadline it opened with stays (the clock doesn't restart). The feed says so.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{} "marked"
// @Failure 400 {object} map[string]interface{} "fact_required"
// @Failure 404 {object} map[string]interface{} "proposal_not_found"
// @Router /campaigns/{id}/proposals/{pid}/new-fact [post]
func handleProposalNewFact(w http.ResponseWriter, r *http.Request, lobby, pid int) {
	if _, ok := requireCampaignGM(w, r, lobby, "mark a new fact on a proposal"); !ok {
		return
	}
	var req struct {
		Fact string `json:"fact"` // the material new fact, as the table may hear it
	}
	if !readRequest(w, r, &req) {
		return
	}
	req.Fact = strings.TrimSpace(req.Fact)
	if req.Fact == "" || utf8.RuneCountInString(req.Fact) > standingLineMax {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "fact_required", "message": "Send fact: the material new fact (1 to 300 characters). Nothing was changed."})
		return
	}
	err := inTx(func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE party_proposals SET sent_back_at = NOW(), sent_back_fact = $3 WHERE id = $1 AND lobby_id = $2 AND status = 'open'`, pid, lobby, req.Fact)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		if err := recordPendingTx(tx, lobby, pid); err != nil { // without the preferences' votes the choice may wait on their players
			return err
		}
		return writeAction(tx, lobby, 0, "proposal", "", proposalTableLine(fmt.Sprintf("A new fact on proposal #%d: %s. Standing preferences no longer answer it: the choice is back with the table (its deadline stays).", pid, req.Fact)))
	})
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "proposal_not_found", "message": "No open proposal with that id in this campaign. Nothing was changed."})
		return
	}
	if answerDBFailure(w, err, "the proposal") {
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "proposal_id": pid, "message": "Marked: the choice is back with the table; no standing preference answers it now."})
}

// refusedPreferences: the standing preferences that didn't count on a proposal, each with why, for the line that settles it: a scope
// challenge upheld or never decided, and a new fact that put every preference aside.
func refusedPreferences(q rowsQuerier, pid int) ([]string, error) {
	rows, err := q.Query(`SELECT c.name, ch.status, ch.scope_limit FROM preference_challenges ch JOIN characters c ON c.id = ch.character_id
			WHERE ch.proposal_id = $1 AND ch.status <> 'rejected'
		UNION ALL SELECT '', '', sent_back_fact FROM party_proposals WHERE id = $1 AND sent_back_at IS NOT NULL`, pid)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name, status, why string
		if err := rows.Scan(&name, &status, &why); err != nil {
			return nil, err
		}
		switch status {
		case "":
			out = append(out, "No standing preference counted after a new fact ("+why+")")
		case challengeOpen:
			out = append(out, name+"'s standing preference didn't count (under review: "+why+")")
		default:
			out = append(out, name+"'s standing preference didn't count (outside its scope: "+why+")")
		}
	}
	return out, rows.Err()
}

// preferenceReviews: the open proposals' scope challenges, as every reader of the proposals sees them ("under review" while open).
func preferenceReviews(ids []int) (map[int][]string, error) {
	out := map[int][]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := db.Query(`SELECT ch.id, ch.proposal_id, ch.status, ch.scope_limit, ch.decided_reason, c.name FROM preference_challenges ch
		JOIN characters c ON c.id = ch.character_id
		WHERE ch.proposal_id = ANY($1) ORDER BY ch.id`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, pid int
		var status, limit, why, name string
		if err := rows.Scan(&id, &pid, &status, &limit, &why, &name); err != nil {
			return nil, err
		}
		line := fmt.Sprintf("%s's standing preference: ", name)
		switch status {
		case challengeOpen:
			line += fmt.Sprintf("under review (scope challenge #%d: %s)", id, limit)
		case challengeUpheld:
			line += fmt.Sprintf("doesn't count here (scope challenge #%d upheld: %s)", id, why)
		default:
			line += fmt.Sprintf("counts (scope challenge #%d rejected: %s)", id, why)
		}
		out[pid] = append(out[pid], line)
	}
	return out, rows.Err()
}
