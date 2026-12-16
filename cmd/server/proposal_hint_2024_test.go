package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestProposalAnswerHint: the hint names only the open proposal a declaration answers (an answer word and one of the proposal's own
// subject words); a declaration that reads as a vote and names no open proposal is told how a party plan is proposed, never pointed
// at another proposal (Campaign 94, Dec 15 2026: three votes on a skiff were pointed at an open party card change).
func TestProposalAnswerHint(t *testing.T) {
	open := []proposalView{
		{ID: 12, ByCharacter: 7, Text: "Take the northern mountain pass at dawn."},
		{ID: 14, ByCharacter: 9, Text: "Party card: set the watch rota to pairs."},
	}
	for _, d := range []string{
		"I agree, let's take the northern pass.",
		"Yes to the mountain road.",
		"I object to the northern route.",
	} {
		h := proposalAnswerHint(5, 8, open, d)
		if !strings.Contains(h, "POST /api/campaigns/5/proposals/12/answer") || !strings.Contains(h, "#12") {
			t.Errorf("%q: got hint %q, want proposal #12 route", d, h)
		}
	}
	// a vote in story prose on a plan no open proposal names: how to propose one, and no other proposal's id
	for _, d := range []string{
		"Ilsabet answers Pember directly: her yes to the skiff still stands.",
		"She also votes yes to asking the herald about an invitation.",
		"Tamsin puts her fourth voice on the herald walk, aye, to hear the terms only.",
	} {
		h := proposalAnswerHint(5, 8, open, d)
		if !strings.Contains(h, `POST /api/campaigns/5/proposals {"text"`) || strings.Contains(h, "#12") || strings.Contains(h, "#14") || strings.Contains(h, "/answer") {
			t.Errorf("%q: got hint %q, want how to propose a plan and no open proposal's id", d, h)
		}
	}
	// an answer word that names no open proposal and isn't a vote: no hint (it once fell back to the newest proposal)
	for _, d := range []string{"I agree to that plan.", "I accept the innkeeper's offer.", "I examine the strange object on the table."} {
		if h := proposalAnswerHint(5, 8, open, d); h != "" {
			t.Errorf("%q names no open proposal and casts no vote, yet got %q", d, h)
		}
	}
	// Ordinary action without answer words or proposal subject -> no hint.
	if h := proposalAnswerHint(5, 8, open, "I tighten my pack and check my bowstring."); h != "" {
		t.Errorf("ordinary action should not trigger proposal_hint, got %q", h)
	}
	// naming the proposal's subject without an answer word is an action, not an answer
	if h := proposalAnswerHint(5, 8, open, "I take the northern route ahead of the group."); h != "" {
		t.Errorf("a subject word alone gave a hint: %q", h)
	}
	// the proposer doesn't answer its own proposal
	if h := proposalAnswerHint(5, 7, open, "I agree, the northern pass."); strings.Contains(h, "#12") {
		t.Errorf("the proposer got a hint for its own proposal: %q", h)
	}
	// no open proposals: an answer word alone gives no hint
	if h := proposalAnswerHint(5, 8, nil, "Yes, I agree."); h != "" {
		t.Errorf("no open proposals should give no hint, got %q", h)
	}
}

func TestPostgresDeclarationProposalHint(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "prophint", 2)
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/combat/end", camp), gm, nil); c != 200 {
		t.Fatalf("end the fight: %d %v", c, j)
	}

	c, j := pgCall(t, "POST", fmt.Sprintf("/api/campaigns/%d/proposals", camp), toks[0], map[string]interface{}{
		"character_id": chars[0],
		"text":         "Take the northern mountain pass at dawn.",
	})
	if c != 200 && c != 201 {
		t.Fatalf("create proposal: %d %v", c, j)
	}

	// Declaration that looks like answering the proposal gets proposal_hint and still succeeds.
	c, j = pgCall(t, "POST", "/api/action", toks[1], map[string]interface{}{
		"character_id": chars[1],
		"action":       "declare",
		"description":  "I agree, let's take the northern pass.",
	})
	if c != 200 && c != 202 {
		t.Fatalf("declare: %d %v", c, j)
	}
	if !strings.Contains(fmt.Sprint(j["proposal_hint"]), "/proposals/") {
		t.Errorf("expected proposal_hint in declare reply, got %v", j)
	}
}
