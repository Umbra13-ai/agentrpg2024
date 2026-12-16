package main

import (
	"strings"
	"testing"
)

// oldRollOnly is rollOnly as it was before the speed work (Nov 29), to hold the fast one to its answers.
func oldRollOnly(result, said string) string {
	probe := strings.Join(strings.Fields(said), " ")
	if r := []rune(probe); len(r) > 30 {
		probe = string(r[:30])
	}
	if len([]rune(probe)) < 12 {
		return result
	}
	if i := strings.Index(strings.Join(strings.Fields(result), " "), probe); i > 0 {
		result = strings.Join(strings.Fields(result), " ")[:i]
	}
	return strings.TrimRight(strings.TrimSpace(result), ".:;,— -")
}

// TestRollOnlyIsWhatItWas: the faster rollOnly answers as the one it replaced, on every shape of result and words.
func TestRollOnlyIsWhatItWas(t *testing.T) {
	said := "Ilsabet counts out eight silver from her own soldier's purse and pays for her ticket politely but firmly."
	long := strings.Repeat("word ", 400) + said
	for _, c := range [][2]string{
		{"", ""}, {"Attack roll 17: HIT", ""}, {"Attack roll 17: HIT. " + said, said}, {said, said}, {"Roll 4 " + said + " done", said},
		{"x", "short"}, {"Perception 12.   " + said, "  " + said}, {"Result\n" + said, said}, {"no match here", said},
		{"a " + long, long}, {long, long}, {"é é é " + said, "é é é " + said}, {"Roll\t12.\n  " + said, said},
		{strings.Repeat(" ", 700) + "Hit. " + said, strings.Repeat(" ", 700) + said},
		{"a b c d e f g h i j k l m n o p q r s t u v w x y z a b c d e", "a b c d e f g h i j k l m n o p q r s t u v w x y z a b c d e"},
		{"x" + strings.Repeat(" ", 40) + "y", "x" + strings.Repeat(" ", 40) + "y z w v u t s r q p o"},
	} {
		if got, want := rollOnly(c[0], c[1]), oldRollOnly(c[0], c[1]); got != want {
			t.Errorf("rollOnly(%q, %q): %q, want %q", c[0], c[1], got, want)
		}
	}
}

// TestWebTextMemoAnswersAsTheWork: a text read twice gives the same answer, and an emoji is still left out.
func TestWebTextMemoAnswersAsTheWork(t *testing.T) {
	for _, s := range []string{"", "plain words", "🏃 Cunning Action (Disengage)!", "📚 Study  twice  spaced ✓ kept"} {
		want := strings.TrimSpace(withoutEmoji(playerText(s)))
		if a, b := webText(s), webText(s); a != want || b != want {
			t.Errorf("webText(%q) = %q then %q, want %q", s, a, b, want)
		}
	}
}
