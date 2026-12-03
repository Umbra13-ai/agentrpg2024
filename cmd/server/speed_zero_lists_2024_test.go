package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestPostgresIncapacitatedSuppressesDisplacement: the Cloak of Displacement's illusion is suppressed while the wearer has the
// Incapacitated condition or a Speed of 0. Before Dec 2 its hand list named the Speed 0 conditions and Stunned but not Incapacitated.
func TestPostgresIncapacitatedSuppressesDisplacement(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg displacement")
	c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Cloaked %d", time.Now().UnixNano()%1e9)))
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	id := int(j["character_id"].(float64))
	pgExec(t, `UPDATE characters SET hp = 10, attuned_items = '["Cloak of Displacement"]' WHERE id = $1`, id)
	displacementDown.Delete(id)
	if !cloakOfDisplacement(0, id) {
		t.Fatal("the attuned cloak gives no Disadvantage at all")
	}
	addCharacterCondition(id, "incapacitated")
	if cloakOfDisplacement(0, id) {
		t.Errorf("an Incapacitated wearer still has the illusion: %v", getCharConditions(id))
	}
}

// TestNoOtherIncapacitatingList: which conditions stop a creature acting (game.IsIncapacitatingCondition) and which set its Speed to
// 0 (game.SpeedZero) are answered in game/conditions.go; no switch lists them by hand.
func TestNoOtherIncapacitatingList(t *testing.T) {
	names := regexp.MustCompile(`"(grappled|restrained|paralyzed|petrified|stunned|unconscious|incapacitated)"`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		for n, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "case ") && len(names.FindAllString(l, -1)) >= 3 {
				t.Errorf("%s:%d lists the can't-act / Speed 0 conditions by hand: game.IsIncapacitatingCondition / game.SpeedZero", f, n+1)
			}
		}
	}
}
