package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresFoodRemindersFollowTheFoodRule (ticket #50): the player's "one ration left" and the GM's "Rations low" say what the
// campaign's own food rule eats, for every choice of the rule, and neither shows where food is assumed.
func TestPostgresFoodRemindersFollowTheFoodRule(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "food reminder", 1)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, map[string]interface{}{})
	pgExec(t, `UPDATE characters SET inventory = '[{"id": "r1", "name": "Rations", "quantity": 1}]' WHERE id = $1`, chars[0])
	want := map[string]string{"daily": "each story day", "thirds": "every third story day", "tracked": "a long rest", "assumed": ""}
	for _, d := range tableRuleDefs {
		if d.Key != "food_and_water" {
			continue
		}
		for _, o := range d.Options {
			eats, known := want[o.Value]
			if !known {
				t.Errorf("food rule %q: this test doesn't know what its reminders say", o.Value)
				continue
			}
			if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/table-rules", camp), gm, map[string]interface{}{"food_and_water": o.Value}); c != 200 {
				t.Fatalf("table rule %s: %d %v", o.Value, c, j)
			}
			_, mt := pgCall(t, "GET", fmt.Sprintf("/api/my-turn?view=short&campaign_id=%d", camp), toks[0], nil)
			_, in := pgCall(t, "GET", fmt.Sprintf("/api/campaigns/%d/gm/inbox", camp), gm, nil)
			for who, r := range map[string]struct{ text, mark string }{
				"player": {strings.ToLower(fmt.Sprint(mt["your_open_items"])), "one ration left"},
				"gm":     {strings.ToLower(fmt.Sprint(in["advisories"])), "rations low"},
			} {
				if shown := strings.Contains(r.text, r.mark); shown != (eats != "") {
					t.Errorf("%s, the %s's reminder shown is %v: %s", o.Value, who, shown, r.text)
				}
				for rule, w := range want {
					if w != "" && strings.Contains(r.text, w+" ") != (rule == o.Value) {
						t.Errorf("%s, the %s's reminder and %q (the %s rule): %s", o.Value, who, w, rule, r.text)
					}
				}
			}
		}
	}
}
