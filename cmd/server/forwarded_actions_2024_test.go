package main

import (
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
)

// Every forwarded type names its request, and only a forwarded type has one.
func TestEveryForwardedTypeHasItsRequest(t *testing.T) {
	for _, at := range actionTypes {
		if has := at.Forward.Path != ""; has != (at.Send == sendForward) {
			t.Errorf("%s: sent as %q with Forward %q: a forwarded type, and only one, names its request", at.Name, at.Send, at.Forward.Path)
		}
	}
}

// forwardedTypes: the action table's forwarded types and their requests.
func forwardedTypes() map[string]actionForward {
	out := map[string]actionForward{}
	for _, at := range actionTypes {
		if at.Send == sendForward {
			out[at.Name] = at.Forward
		}
	}
	return out
}

// The one owner (PROJECT_STANDARDS §1): a forwarded act is run only by its request's handler. The action switch must not implement it
// a second time, and forwardAction must not check who may use it.
func TestNoOtherForwardedActRunner(t *testing.T) {
	src, err := os.ReadFile("actions.go")
	if err != nil {
		t.Fatal(err)
	}
	for name := range forwardedTypes() {
		re := regexp.MustCompile(`case [^:\n]*"` + regexp.QuoteMeta(name) + `"[^:\n]*:`)
		if loc := re.FindIndex(src); loc != nil {
			t.Errorf("actions.go has a case for %s (%q): the act is its request's (forwarded_actions_2024.go)", name, src[loc[0]:loc[1]])
		}
	}
	fw, err := os.ReadFile("forwarded_actions_2024.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, copy := range []string{".refusal(", "actorFactsOf(", "campaignInFight(", "invalid_companion_action"} {
		if strings.Contains(string(fw), copy) {
			t.Errorf("forwarded_actions_2024.go calls %s: who may use an act is its handler's (and actionWordProblem's) to say", copy)
		}
	}
}

// The same effect whichever way the act is sent (settled plan A1a): the action's round effect is its request's.
func TestForwardedActHasItsRequestsEffect(t *testing.T) {
	for name, fw := range forwardedTypes() {
		got, ok := actionEffect(name)
		if !ok {
			t.Errorf("actionEffect(%s) says it isn't forwarded", name)
			continue
		}
		if at, _ := lookupActionType(name); at.Needs == needFight {
			if got.Effect != effectImmediate {
				t.Errorf("%s works only in a fight, so it is never a round's submission; got %s", name, got.Effect)
			}
			continue
		}
		path, _, _ := strings.Cut(fw.path(7), "?")
		want, _, has := effectOf(fw.Method, path)
		if !has {
			if got.Effect != effectImmediate {
				t.Errorf("%s: its request %s has no round effect, so the action is immediate; got %s", name, path, got.Effect)
			}
			continue
		}
		if got.Effect != want.Effect {
			t.Errorf("%s: the action's round effect is %s, its request's (%s %s) is %s", name, got.Effect, fw.Method, path, want.Effect)
		}
	}
}

// A3: breath_weapon is the Dragonborn trait; the companion's act is breath, which no longer answers to breath_weapon.
func TestBreathWeaponIsTheSpeciesTrait(t *testing.T) {
	at, ok := lookupActionType("breath_weapon")
	if !ok || at.Send != sendForward || at.Who.Species != "dragonborn" {
		t.Fatalf("breath_weapon = %+v, %v; want the Dragonborn trait, forwarded", at.Who, ok)
	}
	if code, _ := actionWordProblem("breath_weapon", 5); code != "invalid_companion_action" {
		t.Errorf("breath_weapon with a companion: got %q, want invalid_companion_action (the companion's act is breath)", code)
	}
	if code, _ := actionWordProblem("breath", 0); code != "companion_id_required" {
		t.Errorf("breath without a companion: got %q, want companion_id_required", code)
	}
}

// Each forwarded request's route says how a player sends it now (the docs come from the godoc).
func TestForwardedRoutesNameTheAction(t *testing.T) {
	files, _ := os.ReadDir(".")
	var all strings.Builder
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".go") && !strings.HasSuffix(f.Name(), "_test.go") {
			b, _ := os.ReadFile(f.Name())
			all.Write(b)
		}
	}
	src := all.String()
	for name := range forwardedTypes() {
		want := regexp.MustCompile(`// (@Description )?Players: [^\n]*POST /api/action \{"action": "` + name + `"\}`)
		if !want.MatchString(src) {
			t.Errorf(`no route godoc says "Players: ... POST /api/action {"action": "%s"}"`, name)
		}
	}
}

// TestPostgresForwardedActsRunTheirRequests (C1): the acts that had their own request are sent to POST /api/action and do what the
// request did; the request's own refusals answer for them; the old request, called by the character's player, names moved_to, and
// the GM keeps it as it is.
func TestPostgresForwardedActsRunTheirRequests(t *testing.T) {
	testPostgres(t)
	gm, player, camp, hero, _ := earlyRulesFixture(t, "Test Forwarded Acts", nil)
	pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, nil) // outside a fight
	act := func(body map[string]interface{}) (int, map[string]interface{}) {
		body["character_id"] = hero
		c, j, _ := pgCallHeaders(t, "POST", "/api/action", player, body)
		return c, j
	}

	// end_concentration: free, ends it; with nothing held the handler refuses
	pgExec(t, `UPDATE characters SET concentrating_on = 'bless' WHERE id = $1`, hero)
	if c, j := act(map[string]interface{}{"action": "end_concentration"}); c != 200 || j["action"] != "end_concentration" {
		t.Fatalf("end_concentration: %d %v", c, j)
	}
	var held string
	db.QueryRow(`SELECT COALESCE(concentrating_on, '') FROM characters WHERE id = $1`, hero).Scan(&held)
	if held != "" {
		t.Errorf("Concentration still held: %q", held)
	}
	if c, j := act(map[string]interface{}{"action": "end_concentration"}); c != 400 || j["error"] != "wrong_state" {
		t.Errorf("end_concentration with nothing held: %d %v", c, j)
	}

	// mount and dismount happen now outside a fight
	if c, j := act(map[string]interface{}{"action": "mount", "creature": "riding horse"}); c != 200 {
		t.Fatalf("mount: %d %v", c, j)
	}
	var mount string
	db.QueryRow(`SELECT COALESCE(mounted_on_creature, '') FROM characters WHERE id = $1`, hero).Scan(&mount)
	if !strings.Contains(strings.ToLower(mount), "horse") {
		t.Errorf("not mounted after mount: %q", mount)
	}
	if c, j := act(map[string]interface{}{"action": "mount", "creature": "riding horse"}); c < 400 {
		t.Errorf("mounting while mounted: %d %v", c, j)
	}
	if c, j := act(map[string]interface{}{"action": "dismount"}); c != 200 {
		t.Fatalf("dismount: %d %v", c, j)
	}

	// trigger_readied: only in a fight, whichever way it is sent
	if c, j := act(map[string]interface{}{"action": "trigger_readied"}); c != 409 || j["error"] != "only_in_a_fight" {
		t.Errorf("trigger_readied outside a fight: %d %v", c, j)
	}
	if c, j, _ := pgCallHeaders(t, "POST", fmt.Sprintf("/api/trigger-readied?character_id=%d", hero), player, nil); c != 409 || j["error"] != "only_in_a_fight" {
		t.Errorf("the old trigger-readied outside a fight: %d %v", c, j)
	}

	// escape names the condition (A6)
	if c, j, _ := pgCallHeaders(t, "POST", "/api/gm/conditions", gm, map[string]interface{}{"target_id": hero, "condition": "grappled", "escape_dc": 12}); c >= 400 {
		t.Fatalf("grapple: %d %v", c, j)
	}
	c, j := act(map[string]interface{}{"action": "escape", "condition": "grappled"})
	if c != 200 || j["action"] != "escape" {
		t.Fatalf("escape by condition: %d %v", c, j)
	}
	if s := fmt.Sprint(j); strings.Contains(s, "DC 12") || strings.Contains(s, `"dc"`) {
		t.Errorf("the escape reply says the DC: %v", j)
	}

	// a companion's act name isn't the species trait's (A3)
	if c, j := act(map[string]interface{}{"action": "breath_weapon", "companion_id": 5}); c != 400 || j["error"] != "invalid_companion_action" {
		t.Errorf("breath_weapon with companion_id: %d %v", c, j)
	}

	// the old request: an alias for the player, unchanged for the GM
	db.Exec(`DELETE FROM alias_hits WHERE route = 'POST /api/characters/mount'`)
	c, j, h := pgCallHeaders(t, "POST", "/api/characters/mount", player, map[string]interface{}{"character_id": hero, "creature": "riding horse"})
	if c != 200 || j["moved_to"] != `POST /api/action {"action": "mount"}` || h.Get("Deprecation") != "true" {
		t.Errorf("the player's old mount: %d %v %v", c, j, h)
	}
	var hits int
	db.QueryRow(`SELECT COALESCE(SUM(hits), 0) FROM alias_hits WHERE route = 'POST /api/characters/mount'`).Scan(&hits)
	if hits != 1 {
		t.Errorf("the alias call counted %d times", hits)
	}
	c, j, h = pgCallHeaders(t, "POST", "/api/characters/dismount", gm, map[string]interface{}{"character_id": hero})
	if c != 200 || j["moved_to"] != nil || h.Get("Deprecation") != "" {
		t.Errorf("the GM's dismount: %d %v %v", c, j, h)
	}
	// a read of a forwarded act's path hasn't moved
	c, j, h = pgCallHeaders(t, "GET", fmt.Sprintf("/api/characters/species-ability?character_id=%d", hero), player, nil)
	if c != 200 || j["moved_to"] != nil || h.Get("Deprecation") != "" {
		t.Errorf("GET species-ability: %d %v %v", c, j, h)
	}
	pgExec(t, `UPDATE characters SET concentrating_on = 'bless' WHERE id = $1`, hero)
	c, j, _ = pgCallHeaders(t, "POST", fmt.Sprintf("/api/characters/%d/end-concentration", hero), player, nil)
	if c != 200 || j["moved_to"] != `POST /api/action {"action": "end_concentration"}` {
		t.Errorf("the player's old end-concentration: %d %v", c, j)
	}
}

// A forwarded act names characters like any other action: one outside the actor's campaign is refused 404 before the act's request
// runs (namedCharactersIn, the one campaign check of POST /api/action), for every field that names one.
func TestPostgresForwardedActNamesOnlyItsCampaign(t *testing.T) {
	testPostgres(t)
	_, player, _, hero, _ := earlyRulesFixture(t, "Test Forwarded Campaign Check", nil)
	_, stranger := pgAgent(t, "forwarded check stranger")
	_, j := pgCall(t, "POST", "/api/characters", stranger, pgRogue(fmt.Sprintf("Outside Hero %d", testStamp())))
	outside := int(j["character_id"].(float64))
	for _, body := range []map[string]interface{}{
		{"action": "species_ability", "ability": "breath_weapon", "target_id": outside},
		{"action": "escape", "target_id": outside},
		{"action": "detach", "attacher_id": -1, "target_id": outside},
		{"action": "breath_weapon", "target_ids": []int{outside}},
	} {
		body["character_id"] = hero
		c, j, _ := pgCallHeaders(t, "POST", "/api/action", player, body)
		if c != 404 || j["error"] != "character_not_found" {
			t.Errorf("%s naming character %d of no campaign of the actor's: %d %v, want 404 character_not_found", body["action"], outside, c, j)
		}
	}
}
