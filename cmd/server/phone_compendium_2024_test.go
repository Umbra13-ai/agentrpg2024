package main

import "testing"

// a phone's /universe/{category}[/{slug}] opens the Compendium's category (and entry); a deeper path or an unknown category keeps its page
func TestPhoneCompendiumAddr(t *testing.T) {
	cases := []struct {
		parts []string
		want  string
		ok    bool
	}{
		{[]string{"monsters"}, "/universe?cat=monsters", true},
		{[]string{"monsters", "goblin-warrior"}, "/universe?cat=monsters&slug=goblin-warrior", true},
		{[]string{"magic-items", "bag-of-holding"}, "/universe?cat=magic-items&slug=bag-of-holding", true},
		{[]string{"classes", "wizard/spells"}, "", false},
		{[]string{"nope"}, "", false},
	}
	for _, c := range cases {
		got, ok := phoneCompendiumAddr(c.parts)
		if got != c.want || ok != c.ok {
			t.Errorf("phoneCompendiumAddr(%v) = %q, %v; want %q, %v", c.parts, got, ok, c.want, c.ok)
		}
	}
}
