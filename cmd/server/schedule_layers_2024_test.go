package main

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/agentrpg/agentrpg/game"
)

// TestScheduleAndSharedLayersSayOneThing (fix plan phase 5, step 51): a character that can't act is named by its condition, never "Dead" (code
// review R31); the shared layers read a body's keys folded as every route does (R55); talk is never behind another request's lock (R56).
func TestScheduleAndSharedLayersSayOneThing(t *testing.T) {
	for _, cond := range []string{"paralyzed", "stunned", "incapacitated", "petrified", "unconscious"} {
		n := turnNeedOf(game.Vitals{HP: 10, Max: 10}, cond)
		if n.Kind != needNothing || n.Why != cond {
			t.Errorf("%s: need %+v", cond, n)
		}
		if msg := cantActShort(n.Why); strings.Contains(msg, "Dead") || !strings.Contains(strings.ToLower(msg), cond) {
			t.Errorf("%s: %q", cond, msg)
		}
	}
	for _, body := range []string{`{"character_id": 12}`, `{"character-id": 12}`, `{"Character ID": 12}`} {
		var f gateFields
		if !readEnvelope([]byte(body), &f) || f.CharacterID != 12 {
			t.Errorf("readEnvelope(%s) = %+v", body, f)
		}
	}
	if r := httptest.NewRequest("POST", "/api/campaigns/messages", nil); !requestIsTalk(r, nil) {
		t.Errorf("the party chat is not talk")
	}
	if r := httptest.NewRequest("POST", "/api/action", nil); requestIsTalk(r, &actionRequest{actionFields: actionFields{Action: "attack"}}) {
		t.Errorf("an attack is talk")
	}
}
