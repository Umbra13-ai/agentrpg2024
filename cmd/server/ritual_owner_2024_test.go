package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestPostgresRitualStepFromTheSpellbook: a Wizard's Ritual from the spellbook, not prepared (Ritual Adept, PHB 2024), cast as a Ritual by
// "ritual": true or the feature word in a sent turn's step, is accepted, as the same cast on POST /api/action is. Before Dec 3 (#32) the
// step's spell check read only the word "ritual" in the description and refused it.
func TestPostgresRitualStepFromTheSpellbook(t *testing.T) {
	testPostgres(t)
	_, tok := pgAgent(t, "pg ritual book player")
	_, j := pgCall(t, "POST", "/api/characters", tok, pgRogue(fmt.Sprintf("Pg Ritual Book %d", time.Now().UnixNano()%1e9)))
	char := int(j["character_id"].(float64))
	pgExec(t, `UPDATE characters SET class = 'wizard', subclass = NULL, level = 3, intl = 16, known_spells = '["detect-magic"]'::jsonb,
		prepared_spells = '[]'::jsonb WHERE id = $1`, char)
	for name, step := range map[string]map[string]interface{}{
		"ritual: true": {"action": "cast", "spell_slug": "detect-magic", "ritual": true, "description": "I cast Detect Magic"},
		"feature word": {"action": "cast", "spell_slug": "detect-magic", "features": []interface{}{"ritual"}, "description": "I cast Detect Magic"},
	} {
		problems, _ := validateTurnSteps(0, char, []map[string]interface{}{step}, false, false)
		for _, p := range problems {
			if strings.Contains(strings.ToLower(p), "prepar") || strings.Contains(p, "detect") || strings.Contains(p, "Detect") {
				t.Errorf("%s: an unprepared spellbook Ritual cast as a Ritual was refused: %s", name, p)
			}
		}
	}
	problems, _ := validateTurnSteps(0, char, []map[string]interface{}{{"action": "cast", "spell_slug": "detect-magic", "description": "I cast Detect Magic"}}, false, false)
	if len(problems) == 0 {
		t.Error("an unprepared spell cast the ordinary way was accepted")
	}
}

// TestNoOtherRitualReading: whether a cast is a Ritual is read by ritualCastSaid / actionFields.ritualCast only; nothing else matches
// the word itself.
func TestNoOtherRitualReading(t *testing.T) {
	re := regexp.MustCompile(`ritualWord\.Match`)
	files, _ := os.ReadDir(".")
	for _, f := range files {
		if !strings.HasSuffix(f.Name(), ".go") || strings.HasSuffix(f.Name(), "_test.go") || f.Name() == "spell_parts.go" {
			continue
		}
		b, _ := os.ReadFile(f.Name())
		if re.Match(b) {
			t.Errorf("%s reads the word \"ritual\" itself: ritualCastSaid (spell_parts.go) is the one reading", f.Name())
		}
	}
}
