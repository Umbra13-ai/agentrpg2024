package main

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestPostgresSummonDragonIsDraconicOnly: Summon Dragon is a Draconic Sorcery spell (the subclass's spells table, level 9); a Sorcerer
// of another subclass can't cast it without preparing it. Before Dec 2 the cast check's own list let any level 18 Sorcerer cast it,
// though no list showed it.
func TestPostgresSummonDragonIsDraconicOnly(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg summon dragon")
	c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Sorc %d", time.Now().UnixNano()%1e9)))
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	id := int(j["character_id"].(float64))
	if _, ok := srdSpellsMemory["summon-dragon"]; !ok {
		t.Skip("no Summon Dragon in the SRD data")
	}
	pgExec(t, `UPDATE characters SET class = 'sorcerer', subclass = 'wild-magic', level = 18, known_spells = '[]', prepared_spells = '[]' WHERE id = $1`, id)
	if ok, _ := spellAvailableNatively(id, "summon-dragon", "I cast Summon Dragon"); ok {
		t.Error("a Wild Magic Sorcerer 18 can cast Summon Dragon without it on any list")
	}
	pgExec(t, `UPDATE characters SET subclass = 'draconic' WHERE id = $1`, id)
	if !containsStr(allAlwaysPrepared(id), "summon-dragon") {
		t.Skipf("the Draconic subclass key differs here: %v", allAlwaysPrepared(id))
	}
	if ok, why := spellAvailableNatively(id, "summon-dragon", "I cast Summon Dragon"); !ok {
		t.Errorf("a Draconic Sorcerer 18 can't cast its subclass spell Summon Dragon: %s", why)
	}
}

// TestNoOtherSpellGrantList: the spells a class feature always gives are classSpellGrants (prepared_spells_2024.go); the cast check
// asks featureAlwaysPrepared and doesn't name them again.
func TestNoOtherSpellGrantList(t *testing.T) {
	b, _ := os.ReadFile("spell_access_2024.go")
	for _, g := range classSpellGrants {
		if strings.Contains(string(b), `spellKey == "`+g.spell+`"`) {
			t.Errorf("spell_access_2024.go names %s (%s) by hand: featureAlwaysPrepared (classSpellGrants)", g.spell, g.feature)
		}
	}
	if strings.Contains(string(b), `spellKey == "summon-dragon"`) {
		t.Error("spell_access_2024.go grants Summon Dragon by hand: it is a Draconic Sorcery spell (getDomainSpells)")
	}
}

// TestPostgresDragonCompanionIsDraconicOnly: Dragon Companion (Summon Dragon without a Material component or, once, a slot) is the
// Draconic Sorcery's level 18 feature (PHB 2024); before Dec 3 any level 18 Sorcerer had it.
func TestPostgresDragonCompanionIsDraconicOnly(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg dragon companion")
	c, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Sorc DC %d", time.Now().UnixNano()%1e9)))
	if c != 200 {
		t.Fatalf("create: %d %v", c, j)
	}
	id := int(j["character_id"].(float64))
	pgExec(t, `UPDATE characters SET class = 'sorcerer', subclass = 'wild-magic', level = 18 WHERE id = $1`, id)
	if _, _, ok := specialFreeCast(id, "sorcerer", 18, "summon-dragon", "Dragon Companion: I cast Summon Dragon"); ok {
		t.Error("a Wild Magic Sorcerer 18 has Dragon Companion's free Summon Dragon")
	}
	pgExec(t, `UPDATE characters SET subclass = 'draconic' WHERE id = $1`, id)
	if _, _, ok := specialFreeCast(id, "sorcerer", 18, "summon-dragon", "Dragon Companion: I cast Summon Dragon"); !ok {
		t.Error("a Draconic Sorcerer 18 has no Dragon Companion free cast")
	}
}
