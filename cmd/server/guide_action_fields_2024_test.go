package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestGuideActionBodiesUseTheActionsFields (I-SERVER-4, the brainstorming review of the player guide, Nov 30): an action body a guide shows
// ({"action": ...}, alone or as a step of a queued turn) names only fields that action type takes (the action table's Fields, plus who acts:
// character_id, campaign_id, companion_id). It found skill.md's Goliath example sending "weapon", which POST /api/action refuses.
// TestDocsNameRealRequests checks a body against its request, not against the action it is for, so a field of one action
// (target_character_id of help) shown on another passed.
func TestGuideActionBodiesUseTheActionsFields(t *testing.T) {
	docs, _ := filepath.Glob("../../docs/*.md")
	start := regexp.MustCompile(`\{\s*"action"\s*:`)
	envelope := map[string]bool{"action": true, "character_id": true, "campaign_id": true, "companion_id": true, // who acts, for every type
		ifTargetGoneKey: true, // a queued step's own policy (target_gone_2024.go)
		"observation":   true} // a party note rides on any action (party_observations_2024.go)
	read := 0
	for _, doc := range docs {
		b, err := os.ReadFile(doc)
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		for _, loc := range start.FindAllStringIndex(text, -1) {
			var body map[string]interface{}
			if err := json.NewDecoder(strings.NewReader(text[loc[0]:])).Decode(&body); err != nil {
				continue // a sketch with "..." in it, not a body
			}
			word, _ := body["action"].(string)
			at, ok := lookupActionType(word)
			if !ok {
				continue // an unknown word is TestDocsNameRealRequests' and the action table tests'
			}
			read++
			for key := range body {
				if !envelope[key] && !at.takes(key) {
					line := strings.Count(text[:loc[0]], "\n") + 1
					t.Errorf("%s:%d shows %q with %q, which %s does not take (it takes %s)", filepath.Base(doc), line, word, key, at.Name, strings.Join(at.Fields, ", "))
				}
			}
		}
	}
	if read < 20 {
		t.Errorf("read only %d action bodies in the guides: the pattern no longer reads them", read)
	}
}
