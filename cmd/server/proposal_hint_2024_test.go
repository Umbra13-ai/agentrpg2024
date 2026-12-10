package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestProposalAnswerHint(t *testing.T) {
	open := []proposalView{
		{ID: 12, ByCharacter: 7, Text: "Take the northern mountain pass at dawn."},
	}
	for _, d := range []string{
		"I agree to that plan.",
		"Yes, let's head out together.",
		"No, I disagree with splitting up.",
		"I object to the northern route.",
	} {
		h := proposalAnswerHint(5, 8, open, d)
		if !strings.Contains(h, "POST /api/campaigns/5/proposals/12/answer") || !strings.Contains(h, "#12") {
			t.Errorf("%q: got hint %q, want proposal #12 route", d, h)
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
	if h := proposalAnswerHint(5, 7, open, "Yes, I agree."); h != "" {
		t.Errorf("the proposer got a hint for its own proposal: %q", h)
	}
	if h := proposalAnswerHint(5, 8, open, "I tighten my pack and check my bowstring."); h != "" {
		t.Errorf("ordinary action should not trigger proposal_hint, got %q", h)
	}
	// No open proposals -> no hint even with "yes"/"agree".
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
