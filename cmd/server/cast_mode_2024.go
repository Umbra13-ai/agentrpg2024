package main

// How a spell is cast, and what it costs: with a spell slot (at the spell's level, or higher when the cast says "at level N" or sends
// slot_level), as a Ritual (no slot, 10 minutes longer, at the spell's own level: SRD 5.2.1 Rituals), or with a free use (no slot,
// one of the character's uses of it spent: an origin spell such as a Forest Gnome's Speak with Animals or a Magic Initiate spell,
// Favored Enemy, Faithful Steed, Signature Spells and the others tryFreeCast spends).
//
// A cast that asks for two of them is refused before anything is spent, with what each choice costs, so the player picks: before
// Dec 13 one of them was taken without a word (Corwin, Thornvale round 411: a Forest Gnome's "free" Speak with Animals sent with
// ritual: true became a Ritual, and its free uses were left untouched). castModeConflict is the one check, asked by the cast
// (actions.go) and by a turn's step when it is sent (ptSlotProblem). A cast that spends a slot while the character has a free use of
// the spell says so in its reply (freeUseNote).

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// castLevelPatterns: the ways a cast's description names the slot level it is cast at ("at level 5", "at 5th level", "using a
// level 5 slot"); slot_level reaches the description as "(cast at level N)" (castLevelText).
var castLevelPatterns = []*regexp.Regexp{
	regexp.MustCompile(`at level (\d+)`),
	regexp.MustCompile(`at (\d+)(?:st|nd|rd|th) level`),
	regexp.MustCompile(`using (?:a )?level (\d+)`),
	regexp.MustCompile(`using (?:a )?(\d+)(?:st|nd|rd|th) level`),
	regexp.MustCompile(`with (?:a )?level (\d+)`),
	regexp.MustCompile(`with (?:a )?(\d+)(?:st|nd|rd|th) level`),
}

// castLevelSaid: the slot level a cast's description asks for (0: none named, the spell's own level).
func castLevelSaid(description string) int {
	low := strings.ToLower(description)
	for _, re := range castLevelPatterns {
		if m := re.FindStringSubmatch(low); len(m) > 1 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				return n
			}
		}
	}
	return 0
}

// castLevelText: how slot_level is written into a cast's description, which castLevelSaid reads back.
func castLevelText(n int) string { return fmt.Sprintf(" (cast at level %d)", n) }

// freeCastSources: the names of the free-cast uses kept as class resources (tryFreeCast), as a player reads them.
var freeCastSources = map[string]string{
	"favored_enemy": "Favored Enemy", "faithful_steed": "Faithful Steed", "contact_patron": "Contact Patron",
	"wild_shape": "Wild Companion (a use of Wild Shape)", "natural_recovery_cast": "Natural Recovery",
	"dragon_companion": "Dragon Companion", "spell_mastery_free": "Spell Mastery",
}

// freeCastRoute: the free use this character has of this spell, whether or not the cast asks for it: where it comes from, how many
// are left and the most there can be (max 0: not counted, as Spell Mastery's). ok false: the spell has no free use for it.
func freeCastRoute(charID int, class string, level int, spellKey, description string) (source string, left, max int, ok bool) {
	if o, found := originSpellsOf(charID)[spellKey]; found && o.FreeMax > 0 {
		left = o.FreeMax - loadSpeciesUses(charID).Used[o.FreeKey]
		return o.Source, clampLeft(left), o.FreeMax, true
	}
	key, max, ok := freeCastResource(class, level, spellKey)
	if !ok {
		key, max, ok = specialFreeCast(charID, class, level, spellKey, description)
	}
	if !ok {
		return "", 0, 0, false
	}
	source = freeCastSources[key]
	if strings.HasPrefix(key, "signature_") {
		source = "Signature Spells"
	}
	if source == "" {
		source = "a free cast"
	}
	if key == "spell_mastery_free" {
		return source, 0, 0, true
	}
	sp, err := scanSpent(db.QueryRow(`SELECT `+spentColumns+` FROM characters WHERE id = $1`, charID))
	if err != nil {
		return source, 0, max, true
	}
	return source, clampLeft(max - sp.Uses[key]), max, true
}

func clampLeft(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

// freeUseText: a free use's cost in words, for a refusal's choices and a reply's note.
func freeUseText(source string, left, max int) string {
	if max == 0 {
		return "a free use (" + source + "): no spell slot"
	}
	return fmt.Sprintf("a free use (%s): no spell slot, %d of %d left before it", source, left, max)
}

// castModeConflict: the refusal for a cast that asks for two ways of casting at once ("" when it asks for one, or none), read from
// the cast's whole description (the word "ritual", ritual: true and slot_level are in it by now). Nothing is spent before it.
func castModeConflict(charID int, class string, level int, spellKey string, sp SRDSpell, description string) string {
	ritual := sp.IsRitual && ritualCastSaid(description, nil) // a Ritual of a spell without the tag is refused on its own
	at := castLevelSaid(description)
	higher := sp.Level > 0 && at > sp.Level
	free := false
	source, left, max := "", 0, 0
	if wantsFreeCast(description) {
		source, left, max, free = freeCastRoute(charID, class, level, spellKey, description)
	}
	ritualText := fmt.Sprintf("a Ritual: no spell slot and no use spent, 10 minutes longer than its casting time, at level %d", sp.Level)
	slotText := fmt.Sprintf("a level %d spell slot", at)
	switch {
	case free && ritual:
		return fmt.Sprintf("Cannot cast %s: it asks for both %s and %s. Send one: say \"free\", or send ritual: true (or the word \"ritual\"), not both. Nothing was spent.",
			sp.Name, freeUseText(source, left, max), ritualText)
	case free && higher:
		return fmt.Sprintf("Cannot cast %s: it asks for both %s (cast at level %d, its own level) and %s. Send one: say \"free\" without a higher level, or send slot_level %d without \"free\". Nothing was spent.",
			sp.Name, freeUseText(source, left, max), sp.Level, slotText, at)
	case ritual && higher:
		return fmt.Sprintf("Cannot cast %s: it asks for both %s and %s (a Ritual is cast at the spell's own level). Send one: ritual: true without a higher level, or slot_level %d without the Ritual. Nothing was spent.",
			sp.Name, ritualText, slotText, at)
	}
	return ""
}

// freeUseNote: said in a cast's reply when it spent a spell slot on a spell the character could have cast with a free use, so the
// player knows the use is still there and how to spend it next time ("" when there is none left, or none).
func freeUseNote(charID int, class string, level int, spellKey, description string) string {
	source, left, max, ok := freeCastRoute(charID, class, level, spellKey, description)
	if !ok || (max > 0 && left == 0) {
		return ""
	}
	if max == 0 {
		return fmt.Sprintf(" [you could have cast it with %s: say \"free\" to use it instead of a slot]", source)
	}
	return fmt.Sprintf(" [your free uses of it (%s) are untouched: %d of %d left; say \"free\" to use one instead of a slot]", source, left, max)
}
