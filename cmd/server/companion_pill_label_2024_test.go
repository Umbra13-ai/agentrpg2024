package main

import "testing"

// The owner's ask (Nov 23): a companion's pill on its owner's card drops the owner's name.
func TestCompanionPillLabel(t *testing.T) {
	for _, c := range []struct{ label, owner, want string }{
		{"Odalys's riding horse", "Odalys Wexley", "riding horse"},
		{"Odalys Wexley's riding horse", "Odalys Wexley", "riding horse"},
		{"odalys\u2019s Riding Horse", "Odalys Wexley", "Riding Horse"},
		{"Owl", "Brisa Fernhollow", "Owl"},
		{"Biscuit", "Odalys Wexley", "Biscuit"},
		{"Marigold's familiar", "Odalys Wexley", "Marigold's familiar"}, // another character's possessive stays
		{"Odalys's ", "Odalys Wexley", "Odalys's "},                     // nothing left: keep the name
		{"Aldrenia's pony", "Odalys Wexley", "Aldrenia's pony"},
		{"Odalys's riding horse", "", "Odalys's riding horse"},
	} {
		if got := companionPillLabel(c.label, c.owner); got != c.want {
			t.Errorf("companionPillLabel(%q, %q) = %q, want %q", c.label, c.owner, got, c.want)
		}
	}
}
