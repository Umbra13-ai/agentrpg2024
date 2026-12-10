package main

import (
	"strings"
	"testing"
)

// B11 (Dec 10): the note on a declaration that reads like a spell says which of its words made it read so, as the player wrote
// them (each once), and never a word whose mention is negated.
func TestDeclarationNoteQuotesItsTriggerWords(t *testing.T) {
	for slug, name := range map[string]string{
		"arcane-hand":  "Arcane Hand",
		"sacred-flame": "Sacred Flame",
		"slow":         "Slow",
		"symbol":       "Symbol",
	} { // without the database
		if _, ok := srdSpellsMemory[slug]; !ok {
			srdSpellsMemory[slug] = SRDSpell{Name: name}
			t.Cleanup(func() { delete(srdSpellsMemory, slug) })
		}
	}
	for _, c := range []struct {
		text   string
		says   []string // in the note
		absent []string // not in the note
	}{
		{"I cast Slow on the ogre", []string{`says "cast"`}, nil},                                                                         // a casting word
		{"I spend a spell slot to heal Aldren", []string{`says "spell slot"`}, []string{"names"}},                                         // a slot word, no spell named
		{"Calla casts the spell Symbol at the door", []string{`says "casts"`, "names Symbol"}, nil},                                       // a named spell
		{"She spends no spell slots, then casts Sacred Flame", []string{`says "casts"`, "names Sacred Flame"}, []string{`"spell slots"`}}, // a negated mention isn't quoted
		{"She spends a spell slot and casts Sacred Flame", []string{`says "spell slot", "casts"`}, nil},                                   // both, in the order written
		{"She doesn't cast Slow, then casts Slow.", []string{`says "casts"`, "names Slow"}, []string{`says "cast"`}},                      // cast after a negated mention in another clause still counts
		{"I cast Bigby's Hand at the ogre", []string{`says "cast"`, "names Arcane Hand", `"spell_slug": "arcane-hand"`}, nil},             // book name (bookSpellNames)
	} {
		why := declarationCheck(nil, c.text)
		if why == "" {
			t.Errorf("%q gets no note", c.text)
			continue
		}
		for _, s := range c.says {
			if !strings.Contains(why, s) {
				t.Errorf("%q: the note lacks %s: %s", c.text, s, why)
			}
		}
		for _, s := range c.absent {
			if strings.Contains(why, s) {
				t.Errorf("%q: the note has %s: %s", c.text, s, why)
			}
		}
	}
	if why := declarationNote(0, "Calla casts Sacred Flame, then casts Sacred Flame again"); strings.Count(why, `"casts"`) != 1 {
		t.Errorf("a trigger word written twice is quoted once: %s", why)
	}
	for _, d := range []string{
		"She spends no spell slots and hums a quiet tune.",
		"Without casting anything, she watches the road.",
		"she casts a glance but doesn't cast Slow",
		"She doesn't cast Slow, then casts a glance",
	} {
		if why := declarationCheck(nil, d); why != "" { // nil: no feature of the character's, so no database
			t.Errorf("a declaration whose only trigger words are negated gets no note: %q: %s", d, why)
		}
	}
}
