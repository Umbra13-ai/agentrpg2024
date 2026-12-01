package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/lib/pq"
)

// A stat-block trait that acts when the monster dies ("The magmin explodes when it dies. Dexterity Saving Throw: DC 11, each
// creature in a 10-foot Emanation originating from the magmin. Failure: 7 (2d6) Fire damage. Success: Half damage."; SRD 5.2.1
// Death Burst of the Magmin and the Dust, Ice, Magma and Steam Mephits; the Balor's Death Throes).
//
// What the trigger did is added to the reply of the request that killed the monster (addDeathTriggersToReply, called by guardDB
// before it sends the reply it holds): the GM's whole line, or a player's playerText, as after_this_request.
//
// The death is decided by the monster Hit Point owner (changeMonsterVitalsE): in the same transaction it records the pending
// trigger (recordDeathTriggerIn, table pending_death_triggers), so a death that happened is never lost. The trigger is resolved
// after the request that killed the monster has finished (withProtections calls drainDeathTriggers) and at the start of every
// turn (the backstop): never inside the damage transaction, whose caller may still hold the locks the burst's own damage needs.
// Each pending row is claimed by one DELETE, so it is resolved by one drain (at most once: a crash in the middle of the
// resolution loses that burst; recorded in docs/MONSTER_SYSTEM.md).
//
// The effect is the save owner's (parseSaveEffect, applySaveEffect) on every creature in the Emanation around the monster's token
// on the battle map: characters, companions and the other monsters (a burst can kill another monster and set off its own). Without
// a battle map or without the monster's token, nothing is rolled and the GM is told to resolve it. The result goes to the
// campaign's log (its GM-only parts to the GM's notices, as every log line) and, whole, to the GM's notices.
//
// Any trait whose words say it acts when its creature dies ("explodes when it dies"; "When the darkling dies, ...": owner, Nov 25, 2024 and
// older stat blocks outside the SRD) is recorded: the server rolls the save when it reads one in the 2024 form, else the GM gets the trait's
// words at the moment of the death (I-ALDENQA Darkling death traits).
var deathTriggerRe = regexp.MustCompile(`(?i)\bwhen (?:it|the [a-z'’ -]+?) dies\b`)

// deathTriggerOf: the trait of a stat block that acts on its death, if any.
func deathTriggerOf(traits []srdMonsterEntry) (srdMonsterEntry, bool) {
	for _, t := range traits {
		if deathTriggerRe.MatchString(t.Text) {
			return t, true
		}
	}
	return srdMonsterEntry{}, false
}

// deathTriggersPending: work with no request (a worker's turn change) recorded a trigger that no drain has resolved yet. A request keeps
// its own ids on its watch (dbWatch.deaths) and resolves only those, so one request never takes another's trigger or its reply's lines.
var deathTriggersPending atomic.Bool

// hasOwnDeathTriggers: the calling request recorded a death trigger (or, with no request, some work did) that is not resolved yet.
func hasOwnDeathTriggers() bool {
	if wch := watchOf(); wch != nil {
		wch.mu.Lock()
		defer wch.mu.Unlock()
		return len(wch.deaths) > 0
	}
	return deathTriggersPending.Load()
}

// deathTriggerStale: a trigger left this long unresolved (its request ended before it could) is resolved by any later drain.
const deathTriggerStale = "1 minute"

// recordDeathTriggerIn records the death of a monster whose form has a death trigger, in the transaction of the Hit Point change
// that killed it. A failed catalog read is the change's error (it rolls back), never a silent skip.
func recordDeathTriggerIn(tx *sql.Tx, lobby, id int, name, key string) error {
	if key == "" {
		return nil
	}
	traits, err := catalogTraits(tx, key)
	if err != nil {
		return err
	}
	trait, ok := deathTriggerOf(traits)
	if !ok {
		return nil
	}
	return noteDeathWorkIn(tx, lobby, id, name, stripUsage(trait.Name), trait.Text)
}

// noteDeathWorkIn records one thing a death sets off, for the drain after the request: a trait (its name and words), or with no trait name
// what the death ends (curseEndsAtDeathIn: the flag of the curses that last until it dies).
func noteDeathWorkIn(tx *sql.Tx, lobby, id int, name, traitName, text string) error {
	var rowID int
	if err := tx.QueryRow(`INSERT INTO pending_death_triggers (lobby_id, monster_id, name, trait_name, trait_text) VALUES ($1,$2,$3,$4,$5) RETURNING id`,
		lobby, id, name, traitName, text).Scan(&rowID); err != nil {
		return err
	}
	if wch := watchOf(); wch != nil {
		wch.mu.Lock()
		wch.deaths = append(wch.deaths, rowID)
		wch.mu.Unlock()
		return nil
	}
	deathTriggersPending.Store(true)
	return nil
}

// deathTriggerResult: one resolved trigger, with the campaign it happened in (the line is the GM's: playerText for a player).
type deathTriggerResult struct {
	Lobby int
	Line  string
}

// drainDeathTriggers resolves every pending trigger and returns the lines it wrote, for a caller that shows them (the turn change's log).
func drainDeathTriggers() []string {
	var lines []string
	for _, d := range resolvePendingDeathTriggers() {
		lines = append(lines, d.Line)
	}
	return lines
}

// addDeathTriggersToReply: before the reply of the request that killed the monster is sent (guardDB holds it), its pending triggers
// are resolved and what they did is added to the reply as after_this_request: whole for the campaign's GM, as playerText for one of
// its players, nothing for anyone else. A reply that failed or isn't a JSON object leaves them to the drain after the request.
func addDeathTriggersToReply(h http.Header, status int, body *bytes.Buffer) {
	if status >= 400 || !hasOwnDeathTriggers() || !strings.Contains(h.Get("Content-Type"), "json") {
		return
	}
	var m map[string]interface{}
	if json.Unmarshal(body.Bytes(), &m) != nil || m == nil {
		return
	}
	agent := requestAuthor()
	var lines []string
	for _, d := range resolvePendingDeathTriggers() {
		if agent == 0 {
			continue
		}
		switch role, _, _ := campaignRole(agent, d.Lobby); role {
		case "gm":
			lines = append(lines, d.Line)
		case "player":
			lines = append(lines, playerText(d.Line))
		}
	}
	if len(lines) == 0 {
		return
	}
	m["after_this_request"] = lines
	out, err := json.Marshal(m)
	if err != nil {
		return
	}
	h.Del("Content-Length")
	body.Reset()
	body.Write(out)
}

// resolvePendingDeathTriggers resolves the pending triggers of the calling request, oldest first, including those its own bursts set off
// (each is recorded on its watch as it is made), and any left unresolved for deathTriggerStale; with no request (a worker), every one.
func resolvePendingDeathTriggers() []deathTriggerResult {
	if db == nil {
		return nil
	}
	wch := watchOf()
	if wch == nil {
		deathTriggersPending.Store(false)
	}
	var lines []deathTriggerResult
	for n := 0; n < 200; n++ { // each row is one monster's death; a chain ends when no living monster is left in reach
		var own []int
		where := ``
		if wch != nil {
			wch.mu.Lock()
			own = append(own, wch.deaths...)
			wch.mu.Unlock()
			where = ` WHERE id = ANY($1) OR created_at < NOW() - INTERVAL '` + deathTriggerStale + `'`
		}
		var lobby, id int
		var name, traitName, text string
		var claimed int
		query := `DELETE FROM pending_death_triggers WHERE id = (SELECT id FROM pending_death_triggers` + where + ` ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
			RETURNING id, lobby_id, monster_id, name, trait_name, trait_text`
		var err error
		if wch != nil {
			err = db.QueryRow(query, pq.Array(own)).Scan(&claimed, &lobby, &id, &name, &traitName, &text)
		} else {
			err = db.QueryRow(query).Scan(&claimed, &lobby, &id, &name, &traitName, &text)
		}
		if err != nil {
			if err != sql.ErrNoRows {
				logDBProblem("death trigger claim", err)
			}
			break
		}
		if wch != nil { // claimed: no longer the request's to resolve
			wch.mu.Lock()
			wch.deaths = slices.DeleteFunc(wch.deaths, func(d int) bool { return d == claimed })
			wch.mu.Unlock()
		}
		if line := resolveDeathTrigger(lobby, id, name, traitName, text); line != "" { // a curse that had already ended says nothing
			lines = append(lines, deathTriggerResult{lobby, line})
		}
	}
	return lines
}

// resolveDeathTrigger rolls the trait's saving throw for every creature in its Emanation and records what happened.
func resolveDeathTrigger(lobby, id int, name, traitName, text string) string {
	if traitName == "" && strings.HasPrefix(text, curseUntilDies+"=") { // the curses that last until it dies (curseEndsAtDeathIn)
		line := endCursesAtDeath(lobby, name, text)
		if line != "" {
			recordGMAction(db, lobby, "curse_ends", name+" dies", line)
			addGMNotice(lobby, line)
		}
		return line
	}
	e, readable := parseSaveEffect(text)
	e.SourceID = id
	e.FromUndead = monsterTypeOf(lobby, id) == "undead"
	source := name + "'s " + traitName
	var line string
	switch _, hasMap := activeEncounterMap(lobby); {
	case !readable:
		line = fmt.Sprintf("%s dies: its %s acts. Nothing was rolled: the server reads no saving throw in its words. [GM: resolve it: %s]", name, traitName, text) // gm-one-shot: its creature has died; it acts once, now
	case e.Emanation <= 0:
		line = fmt.Sprintf("%s dies: its %s acts (%s). The GM resolves it: its area is not an Emanation the server can find.", name, traitName, text)
	case !hasMap || !monsterOnMap(lobby, id):
		line = fmt.Sprintf("%s dies: its %s acts. Nothing was rolled: there is no battle map with its token to find the creatures within %d feet. [GM: resolve it: %s]", name, traitName, e.Emanation, text)
	default:
		targets := append(charactersInEmanation(lobby, id, e.Emanation), creaturesWithin(lobby, id, e.Emanation, true, false)...)
		if len(targets) == 0 {
			line = fmt.Sprintf("%s dies: its %s acts; no creature is within %d feet.", name, traitName, e.Emanation)
		} else {
			rolled, _ := applySaveEffect(lobby, source, e, targets, true)
			line = fmt.Sprintf("%s dies: its %s acts. %s", name, traitName, strings.Join(rolled, " "))
			if e.Extra != "" {
				line += " [GM, not applied automatically: " + e.Extra + "]" // gm-one-shot: its creature has died; nothing of it lasts in the fight
			}
		}
	}
	recordGMAction(db, lobby, "monster_trait", fmt.Sprintf("%s: %s", name, traitName), line)
	addGMNotice(lobby, line)
	return line
}

// monsterOnMap: the monster has a token on the campaign's battle map.
func monsterOnMap(lobby, id int) bool {
	m, ok := activeEncounterMap(lobby)
	if !ok {
		return false
	}
	_, ok = m.token(id)
	return ok
}
