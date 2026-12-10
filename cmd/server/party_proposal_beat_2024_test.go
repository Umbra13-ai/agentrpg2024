package main

import (
	"fmt"
	"testing"
)

// TestPostgresProposalAnswerKeepsTheBeat (B6, I-WREN-2, Dec 4; fixed by tableTalkTypes, b4f1dca): proposing and answering a party
// proposal is table talk, so it doesn't use the player's exploration beat; a story action after it, in the same beat, still goes in.
func TestPostgresProposalAnswerKeepsTheBeat(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "proposal beat", 2)
	ann, ben := toks[0], toks[1]
	base := fmt.Sprintf("/api/campaigns/%d", camp)
	pgCall(t, "POST", base+"/combat/end", gm, map[string]interface{}{})
	pgCall(t, "POST", "/api/gm/narrate", gm, map[string]interface{}{"campaign_id": camp, "narration": "The road forks. Party, what do you do?"})
	c, j := pgCall(t, "POST", base+"/proposals", ann, map[string]interface{}{"text": "We take the left fork"})
	if c != 200 {
		t.Fatalf("propose: %d %v", c, j)
	}
	pid := int(j["proposal_id"].(float64))
	if c, j := pgCall(t, "POST", base+fmt.Sprintf("/proposals/%d/answer", pid), ben, map[string]interface{}{"answer": "agree"}); c != 200 {
		t.Fatalf("answer: %d %v", c, j)
	}
	for i, ch := range chars[:2] {
		if acted, typ, _, _ := hasCharacterActedSinceLastNarration(ch, camp); acted {
			t.Errorf("seat %d: the proposal or its answer used the beat (%s)", i, typ)
		}
	}
	if c, j := pgCall(t, "POST", "/api/action", ben, map[string]interface{}{"character_id": chars[1], "action": "declare",
		"description": "Ben shoulders his pack and starts down the left fork."}); c != 200 {
		t.Errorf("a story action after answering, same beat: %d %v", c, j)
	}
	if acted, _, _, _ := hasCharacterActedSinceLastNarration(chars[1], camp); !acted {
		t.Errorf("the story action after the answer didn't count as Ben's beat")
	}
}
