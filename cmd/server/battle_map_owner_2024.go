package main

// The battle map's one writer (code review R19, database review D2, Nov 29). Five writers (a push or pull, the dead-token prune run on every
// map request, the GM's adjust-monster move, a token's size and its landing) read and rewrote the whole map without the row lock, so a
// committed move could be overwritten by a stale copy, and two skipped the revision the GM's stale_map check relies on. changeBattleMap locks
// the row, applies the change, bumps the revision and writes in one transaction; the routes that already hold the lock in their own
// transaction (the GM's PUT, a player's move, a companion's move) write through writeBattleMapIn. afterBattleMapChange runs what a change
// sets off once its transaction has committed: Spirit Guardians' enter trigger (R43: it ran only on the GM's PUT), for every move and push.
// TestNoOtherBattleMapWriter checks.

import (
	"database/sql"
	"encoding/json"
	"errors"
)

var errNoBattleMap = errors.New("no active battle map")

// changeBattleMap applies change to the active fight's battle map under the row lock; change says whether it changed anything. A map
// changed is written with a new revision, and what it sets off runs after the commit.
func changeBattleMap(lobbyID int, change func(m *encounterMap) bool) (bool, error) {
	if db == nil {
		return false, errNoBattleMap
	}
	tx, err := db.Begin()
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var raw []byte
	if err := tx.QueryRow(`SELECT battle_map FROM combat_state WHERE lobby_id = $1 AND active = true FOR NO KEY UPDATE`, lobbyID).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, errNoBattleMap
		}
		return false, err
	}
	var m, before encounterMap
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil || len(m.Grid) == 0 {
		return false, errNoBattleMap
	}
	json.Unmarshal(raw, &before)
	if !change(&m) {
		return false, nil
	}
	if err := writeBattleMapIn(tx, lobbyID, &m); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	afterBattleMapChange(lobbyID, before, m)
	return true, nil
}

// writeBattleMapIn writes the map with a new revision in the caller's transaction, which holds the row lock.
func writeBattleMapIn(tx *sql.Tx, lobbyID int, m *encounterMap) error {
	m.Revision = mapRevision()
	b, _ := json.Marshal(m)
	_, err := tx.Exec(`UPDATE combat_state SET battle_map = $1 WHERE lobby_id = $2 AND active = true`, string(b), lobbyID)
	return err
}

// cloneMap: a copy of the map that later changes to it don't reach (the map before a move, for afterBattleMapChange).
func cloneMap(m encounterMap) encounterMap {
	var c encounterMap
	b, _ := json.Marshal(m)
	json.Unmarshal(b, &c)
	return c
}

// afterBattleMapChange: what a change of the map sets off, after its transaction committed: a creature that entered Spirit Guardians makes
// its save (spirit_guardians_2024.go), and a grapple whose creatures are now beyond its range ends, whatever moved them.
func afterBattleMapChange(lobbyID int, before, after encounterMap) {
	for _, note := range spiritGuardiansEnter(lobbyID, before, after) {
		recordGMAction(db, lobbyID, "condition", note, note)
	}
	for _, note := range endGrapplesOutOfRange(lobbyID, after) { // a grapple beyond its range ends (creature_movement_2024.go)
		recordGMAction(db, lobbyID, "condition", note, note)
	}
}
