package main

import "testing"

// TestPostgresMetamagicFromSorcererTwo: a Sorcerer has Metamagic from level 2 (PHB 2024); my-turn showed it from level 3 before Dec 3.
// The gate asks the class features table (classHasFeature), not a level written by hand.
func TestPostgresMetamagicFromSorcererTwo(t *testing.T) {
	testPostgres(t)
	_, toks, _, chars, _ := pgFightWith(t, "metamagic two", 1)
	pgExec(t, `UPDATE characters SET class = 'sorcerer', subclass = '', level = 2 WHERE id = $1`, chars[0])
	c, j := pgCall(t, "GET", "/api/my-turn", toks[0], nil)
	if c != 200 {
		t.Fatalf("my-turn: %d %v", c, j)
	}
	ch, _ := j["character"].(map[string]interface{})
	if ch["metamagic"] == nil && ch["metamagic_prompt"] == nil { // the options, or the prompt to choose them
		t.Error("a level 2 Sorcerer's my-turn shows no Metamagic")
	}
}
