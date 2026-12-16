package main

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
)

// TestPostgresPicksAreTakenOnce (fix plan phase 5, step 48, code review R30): setPickIn writes a pick only while it is what the request read;
// two at once take it once (the other refused pick_changed), and a key written beside it is never lost.
func TestPostgresPicksAreTakenOnce(t *testing.T) {
	testPostgres(t)
	_, _, _, chars, _ := pgFightWith(t, "picks once", 1)
	hero := chars[0]
	pgExec(t, `UPDATE characters SET subclass_choices = '{"kept": "yes"}'::jsonb, divine_order = NULL WHERE id = $1`, hero)
	for _, how := range []struct{ key, column string }{{"blessed_strikes", ""}, {"divine_order", "divine_order"}} {
		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, v := range []string{"divine_strike", "potent_spellcasting"} {
			wg.Add(1)
			go func(i int, v string) {
				defer wg.Done()
				errs[i] = inTx(func(tx *sql.Tx) error { return setPickIn(tx, hero, how.key, how.column, "", v) })
			}(i, v)
		}
		wg.Wait()
		won := 0
		for _, err := range errs {
			var refused *pickRefusal
			switch {
			case err == nil:
				won++
			case errors.As(err, &refused) && refused.code == "pick_changed":
			default:
				t.Errorf("%s: %v", how.key, err)
			}
		}
		if won != 1 {
			t.Errorf("%s: %d of two requests at once took the pick (want 1): %v", how.key, won, errs)
		}
	}
	var kept string
	db.QueryRow(`SELECT COALESCE(subclass_choices ->> 'kept', '') FROM characters WHERE id = $1`, hero).Scan(&kept)
	if kept != "yes" {
		t.Errorf("a key written beside the pick was lost: %q", kept)
	}
}

// TestNoOtherPickWriter: subclass_choices is written a key at a time (setPickIn, or a jsonb merge of one key), never as a whole map.
func TestNoOtherPickWriter(t *testing.T) {
	whole := regexp.MustCompile(`subclass_choices\s*=\s*\$\d`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		if loc := whole.FindIndex(b); loc != nil {
			t.Errorf("%s:%d writes subclass_choices as a whole map: use setPickIn (feature_picks_2024.go)", f, strings.Count(string(b[:loc[0]]), "\n")+1)
		}
	}
}

// TestPostgresProgressionRoutesUseTheOwner (code review R21, R29): a deleted character is no character on the progression routes, and the
// GM's top-level class is refused as under set.
func TestPostgresProgressionRoutesUseTheOwner(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "progression owner", 2)
	if c, j := pgCall(t, "POST", "/api/gm/update-character", gm, map[string]interface{}{"campaign_id": camp, "character_id": chars[1], "class": "wizard"}); c != 400 || j["error"] != "invalid_field" {
		t.Errorf("the GM's top-level class: %d %v (want 400 invalid_field)", c, j)
	}
	pgExec(t, `UPDATE characters SET deleted_at = NOW() WHERE id = $1`, chars[0])
	t.Cleanup(func() { db.Exec(`UPDATE characters SET deleted_at = NULL WHERE id = $1`, chars[0]) })
	for _, call := range []struct {
		path string
		body map[string]interface{}
	}{
		{"/api/characters/subclass-choice", map[string]interface{}{"character_id": chars[0], "feature": "divine_order", "choice": "protector"}},
		{fmt.Sprintf("/api/characters/%d/expertise", chars[0]), map[string]interface{}{"skills": []string{"stealth"}}},
	} {
		if c, j := pgCall(t, "POST", call.path, toks[0], call.body); c != 404 {
			t.Errorf("%s on a deleted character: %d %v (want 404)", call.path, c, j)
		}
	}
}

// TestPostgresBoonOffenseUsesTheScoreItRaised (fix plan phase 5, R64): Overwhelming Strike's extra damage is "the ability score increased
// by this feat", kept with the claim (featRecordsAbility), never the higher of Strength and Dexterity.
func TestPostgresBoonOffenseUsesTheScoreItRaised(t *testing.T) {
	testPostgres(t)
	_, toks, _, chars, _ := pgFightWith(t, "boon offense", 1)
	hero := chars[0]
	for _, pick := range []struct{ choose, other string }{{"str", "dex"}, {"dex", "str"}} {
		pgExec(t, `UPDATE characters SET level = 20, class_levels = '{"fighter":20}', str = 12, dex = 12, pending_asi = 2, feats = '[]'::jsonb,
			boon_offense_ability = NULL WHERE id = $1`, hero)
		pgExec(t, fmt.Sprintf(`UPDATE characters SET %s = 28 WHERE id = $1`, pick.other), hero)
		code, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/feat", hero), toks[0], map[string]interface{}{"feat": "boon_of_irresistible_offense", "ability_choice": pick.choose})
		if code != 200 {
			t.Fatalf("%s: %d %v", pick.choose, code, j)
		}
		if got := boonOffenseScore(hero); got != 13 {
			t.Errorf("raised %s (now 13) beside %s 28: extra damage %d, want 13", pick.choose, pick.other, got)
		}
	}
	// a feat taken before the choice was kept: the higher of the two, as it was
	pgExec(t, `UPDATE characters SET boon_offense_ability = NULL, str = 20, dex = 25 WHERE id = $1`, hero)
	if got := boonOffenseScore(hero); got != 25 {
		t.Errorf("no recorded choice: %d, want the higher score 25", got)
	}
}
