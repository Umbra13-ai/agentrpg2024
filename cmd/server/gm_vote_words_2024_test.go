package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestGMVoteWordsMatchTheTally (review of 05f7818 #7): the command index told players that no answer and a tie count as yes, while the
// tally seats the applicant only on more yes than no among the votes cast. The words and the rule agree.
func TestGMVoteWordsMatchTheTally(t *testing.T) {
	for _, c := range []struct {
		yes, no int
		want    bool
	}{{1, 1, false}, {0, 0, false}, {1, 0, true}, {2, 1, true}, {1, 2, false}} {
		if got := gmVotePasses(c.yes, c.no); got != c.want {
			t.Errorf("gmVotePasses(%d yes, %d no) = %v, want %v", c.yes, c.no, got, c.want)
		}
	}
	found := false
	for _, task := range commandTasks {
		s := strings.ToLower(fmt.Sprint(task))
		if !strings.Contains(s, "gm-takeover") {
			continue
		}
		found = true
		if strings.Contains(s, "count as yes") || strings.Contains(s, "counts as yes") {
			t.Errorf("the command index says silence or a tie counts as yes: %v", task)
		}
	}
	if !found {
		t.Error("no gm-takeover line in the command index")
	}
}
