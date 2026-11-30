package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresOneWayOutOfACampaign (fix plan phase 5, step 47, code review R20): every path that takes a character out of its campaign
// takes it out of the fight too, through the one exit (leaveFight, leaveCampaignIn): the player's leave, the GM's kick, the admin's remove,
// the admin editor's lobby_id (cleared, or moved to another campaign), the admin's add from another campaign, and the character and account
// deletes. A fight removal the combat owner refuses (a command resolving in the campaign) is answered with its code and nothing changes.
func TestPostgresOneWayOutOfACampaign(t *testing.T) {
	testPostgres(t)
	inFight := func(camp, id int) bool {
		for _, e := range combatEntries(camp) {
			if asInt(e["id"]) == id {
				return true
			}
		}
		return false
	}
	lobbyOf := func(id int) int {
		var l int
		db.QueryRow(`SELECT COALESCE(lobby_id, 0) FROM characters WHERE id = $1`, id).Scan(&l)
		return l
	}
	makeTurn := func(camp, id int) {
		if _, err := changeFight(camp, func(f *fight) error {
			for i, e := range f.Order {
				if asInt(e["id"]) == id {
					f.Index = i
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}

	// a refused fight removal: the character whose turn it is leaves while another command resolves in the campaign
	gm, toks, camp, chars, _ := pgFightWith(t, "exit refused", 2)
	makeTurn(camp, chars[0])
	held, done := make(chan bool), make(chan bool) // another request's command, held on a goroutine of its own (the lock is per goroutine)
	go func() {
		release, ok := acquireCampaignCommand(camp)
		held <- ok
		<-done
		if ok {
			release()
		}
	}()
	if !<-held {
		t.Fatal("could not hold the campaign's command lock")
	}
	c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/leave", camp), toks[0], map[string]interface{}{"character_id": chars[0]})
	done <- true
	if c != 409 || j["error"] != "combat_operation_in_progress" || lobbyOf(chars[0]) != camp || !inFight(camp, chars[0]) {
		t.Errorf("leave while the fight can't change: %d %v, campaign %d, in the fight %v (want 409, nothing changed)", c, j, lobbyOf(chars[0]), inFight(camp, chars[0]))
	}
	// the player's leave and the GM's kick
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/leave", camp), toks[0], map[string]interface{}{"character_id": chars[0]}); c != 200 || lobbyOf(chars[0]) != 0 || inFight(camp, chars[0]) {
		t.Errorf("leave: %d %v, campaign %d, in the fight %v", c, j, lobbyOf(chars[0]), inFight(camp, chars[0]))
	}
	if c, j := pgCall(t, "POST", "/api/gm/kick-character", gm, map[string]interface{}{"campaign_id": camp, "character_id": chars[1]}); c != 200 || lobbyOf(chars[1]) != 0 || inFight(camp, chars[1]) {
		t.Errorf("kick: %d %v, campaign %d, in the fight %v", c, j, lobbyOf(chars[1]), inFight(camp, chars[1]))
	}

	// the administrator's paths, each with a character in a fight
	for _, path := range []string{"remove", "editor null", "editor move", "add elsewhere", "delete character", "delete account"} {
		_, toks, camp, chars, _ := pgFightWith(t, "exit "+path, 1)
		hero := chars[0]
		var err error
		switch path {
		case "remove":
			_, _, err = adminCampaignMembership(camp, map[string]interface{}{"remove_character": float64(hero)}, "test")
		case "editor null":
			_, err = adminSet("characters", "character", hero, map[string]interface{}{"lobby_id": nil}, "test")
		case "editor move", "add elsewhere":
			_, _, other, _, _ := pgFightWith(t, "exit target "+path, 1)
			pgExec(t, `UPDATE lobbies SET max_players = 6 WHERE id = $1`, other)
			if path == "editor move" {
				_, err = adminSet("characters", "character", hero, map[string]interface{}{"lobby_id": float64(other)}, "test")
			} else {
				_, _, err = adminCampaignMembership(other, map[string]interface{}{"add_character": float64(hero)}, "test")
			}
			if err == nil && lobbyOf(hero) != other {
				t.Errorf("%s: the character is in campaign %d (want %d)", path, lobbyOf(hero), other)
			}
		case "delete character":
			err = softDeleteCharacter(hero, "test")
		case "delete account":
			var agent int
			db.QueryRow(`SELECT agent_id FROM characters WHERE id = $1`, hero).Scan(&agent)
			err = softDeleteAccount(agent, "test")
		}
		_ = toks
		if err != nil {
			t.Errorf("%s: %v", path, err)
			continue
		}
		if inFight(camp, hero) {
			t.Errorf("%s: the character kept its slot in the old campaign's fight", path)
		}
		if path != "editor move" && path != "add elsewhere" && lobbyOf(hero) == camp {
			t.Errorf("%s: the character is still in campaign %d", path, camp)
		}
	}
}

// TestNoOtherWayOutOfACampaign: a character's lobby_id is cleared only by the one exit (leaveCampaignIn), a soft delete (after the exit), a
// deleted campaign letting its characters go, a restored character (in no campaign) and the before-start seat swap.
func TestNoOtherWayOutOfACampaign(t *testing.T) {
	clear := regexp.MustCompile(`UPDATE characters SET[^` + "`" + `]*lobby_id ?= ?NULL`)
	allowed := map[string]int{"campaign_leave_2024.go": 1, "admin_2024.go": 3, "schedule_2024.go": 1}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		if n := len(clear.FindAllIndex(b, -1)); n > allowed[f] {
			t.Errorf("%s clears a character's campaign %d times (allowed %d): use leaveFight and leaveCampaignIn (campaign_leave_2024.go)", f, n, allowed[f])
		}
	}
}

// TestPostgresGMEditIsOneChange (code review R27, R59): the GM's update-character writes all of its set or none of it, and a whole-number
// field takes a number or its text on both editors.
func TestPostgresGMEditIsOneChange(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "gm edit tx", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET gold = 7, xp = 0 WHERE id = $1`, hero)
	c, j := pgCall(t, "POST", "/api/gm/update-character", gm, map[string]interface{}{"campaign_id": camp, "character_id": hero,
		"set": map[string]interface{}{"gold": 50, "xp": 900, "class_resources_used": map[string]interface{}{"rage": -1}}})
	var gold, xp int
	db.QueryRow(`SELECT gold, xp FROM characters WHERE id = $1`, hero).Scan(&gold, &xp)
	if c != 400 || gold != 7 || xp != 0 {
		t.Errorf("a set with one refused spent value: %d %v, gold %d xp %d (want 400, nothing written)", c, j, gold, xp)
	}
	for _, v := range []interface{}{"1", float64(1)} {
		pgExec(t, `UPDATE characters SET indomitable_used = 0 WHERE id = $1`, hero)
		if _, err := adminSet("characters", "character", hero, map[string]interface{}{"indomitable_used": v}, "test"); err != nil {
			t.Errorf("indomitable_used %#v on the admin editor: %v", v, err)
		}
		var n int
		db.QueryRow(`SELECT indomitable_used FROM characters WHERE id = $1`, hero).Scan(&n)
		if n != 1 {
			t.Errorf("indomitable_used %#v stored as %d", v, n)
		}
	}
}
