package main

// What a party card on the Live Table says about its character (owner, Nov 23: the cards proposal; Nov 26: the cards are the Nov 25
// mock-up's, with small status pills added): liveCardExtras reads what the card needs beyond the party query (Temporary Hit Points,
// Heroic Inspiration, the Death Saving Throws, Hit Dice left, Concentration and the conditions, the companions) and cardPills is the one
// wording of it, shown on the cards by live_table_2024.go. How healthy a character looks is the health owner's label
// (game.Vitals.Health: Card.Health), never worked out again here.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/agentrpg/agentrpg/game"
)

// liveCond is one pill of a card's condition row; Tone is its CSS class suffix (arcane, gold, crimson).
type liveCond struct{ Label, Tone string }

// liveComp is one companion pill: its icon, name, Hit Points and a tooltip saying what it is and whose.
type liveComp struct {
	Icon, Label, Title string
	HP, MaxHP          int
	Away               bool // a familiar in its pocket dimension
}

// companionIcon: the pill's icon by what the companion is.
func companionIcon(kind string) string {
	switch kind {
	case "steed":
		return "🐎"
	case "familiar":
		return "🦉"
	case "summon":
		return "✨"
	}
	return "🐾"
}

// companionPillLabel: a companion's name on its owner's card, without the owner's name ("Aldren's riding horse" on Aldren's card is
// "riding horse"). Only a leading "<the owner's full or first name>'s " goes (either apostrophe, any case); the stored name and the
// tooltip stay, and another character's possessive is left as it is.
func companionPillLabel(label, owner string) string {
	l := strings.TrimSpace(label)
	names := []string{strings.TrimSpace(owner)}
	if first, _, ok := strings.Cut(strings.TrimSpace(owner), " "); ok {
		names = append(names, first)
	}
	for _, n := range names {
		if n == "" {
			continue
		}
		for _, apos := range []string{"'s ", "\u2019s "} {
			if len(l) > len(n)+len(apos) && strings.EqualFold(l[:len(n)], n) && l[len(n):len(n)+len(apos)] == apos {
				if rest := strings.TrimSpace(l[len(n)+len(apos):]); rest != "" {
					return rest
				}
			}
		}
	}
	return label
}

// liveCardRow: the columns of a character's card besides the party list's, read with the party in one query (liveCardColumns, over
// characters c JOIN agents a): each owner's rule then reads from it (code review E3: about eleven queries per character).
type liveCardRow struct {
	TempHP, DeathSucc, DeathFail, Level, Dex, StoredInit, Exhaustion, HitDiceSpent int
	Inspired                                                                       bool
	Conc, Class, ModelState, Model                                                 string
	Conditions, ClassLevels, SpentByType, Feats                                    []byte
}

const liveCardColumns = `COALESCE(c.temp_hp, 0), COALESCE(c.death_save_successes, 0), COALESCE(c.death_save_failures, 0), COALESCE(c.level, 1),
	COALESCE(c.dex, 10), COALESCE(c.initiative_bonus, 0), COALESCE(c.exhaustion_level, 0), COALESCE(c.hit_dice_spent, 0), COALESCE(c.inspiration, false),
	COALESCE(c.concentrating_on, ''), COALESCE(c.class, ''), COALESCE(a.ai_model_state, ''), COALESCE(a.ai_model, ''),
	COALESCE(c.conditions, '[]'), COALESCE(c.class_levels, '{}'), COALESCE(c.hit_dice_spent_by_type, '{}'), COALESCE(c.feats, '[]')`

func (r *liveCardRow) dest() []interface{} {
	return []interface{}{&r.TempHP, &r.DeathSucc, &r.DeathFail, &r.Level, &r.Dex, &r.StoredInit, &r.Exhaustion, &r.HitDiceSpent, &r.Inspired,
		&r.Conc, &r.Class, &r.ModelState, &r.Model, &r.Conditions, &r.ClassLevels, &r.SpentByType, &r.Feats}
}

// liveCardExtras fills in what a card shows beyond the party query: Temporary Hit Points, Inspiration, the Death Saving Throws, Hit Dice
// left, Concentration and the conditions from the character's own record list (the condition owner's column), its companions, its
// Initiative bonus and its player's model, each from its owner's rule over the row read with the party.
func liveCardExtras(c *liveCard, row liveCardRow, comps []companion) {
	c.TempHP, c.Inspired, c.DeathSucc, c.DeathFail = row.TempHP, row.Inspired, row.DeathSucc, row.DeathFail
	c.InitBonus = game.Modifier(row.Dex) + initiativeBonusFrom(row.Class, row.Level, row.StoredInit, featsHold(row.Feats, "alert"), row.Exhaustion)
	c.Model = modelBadgeOf(row.ModelState, row.Model)
	if row.Conc != "" {
		c.Conds = append(c.Conds, liveCond{"Conc: " + titleCase(strings.ReplaceAll(row.Conc, "-", " ")), "arcane"})
	}
	seen := map[string]bool{}
	for _, cond := range normalizeConditionList(parseConditionsJSON(row.Conditions)) { // the condition owner's list: the records, plus exhaustion:N and the markers
		base, detail := splitConditionEntry(cond)
		if seen[base] { // two sources of one condition are one pill
			continue
		}
		seen[base] = true
		switch {
		case base == "exhaustion":
			label := "Exhaustion"
			if detail != "" {
				label += " " + detail
			}
			c.Conds = append(c.Conds, liveCond{label, "gold"})
		case ruleConditions[base]:
			c.Conds = append(c.Conds, liveCond{titleCase(base), "crimson"})
		}
	}
	left := hitDiceLeftFrom(classLevelsFrom(row.ClassLevels, row.Class, row.Level), row.HitDiceSpent, row.SpentByType)
	var dice []string
	for die, n := range left {
		dice = append(dice, fmt.Sprintf("%d%s", n, die))
	}
	sort.Strings(dice)
	c.HitDice = strings.Join(dice, "+")
	for _, comp := range comps {
		label := comp.Name
		if comp.Nickname != "" {
			label = comp.Nickname
		}
		label = companionPillLabel(label, c.Name) // it is on its owner's card: the owner's name is not repeated
		c.Comps = append(c.Comps, liveComp{Icon: companionIcon(comp.Kind), Label: label, Title: titleCase(comp.Kind) + " of " + c.Name,
			HP: comp.HP, MaxHP: comp.MaxHP, Away: comp.Status == "dismissed"})
	}
}

// livePill is one status pill of a party card on the Live Table (owner, Nov 26: the cards keep the mock-up's design with small pills
// added): its words and its tone (crimson, gold, arcane, emerald), which picks the pill's color class in the page.
type livePill struct {
	Label string `json:"label"`
	Tone  string `json:"tone"`
}

// cardPills: what is on a character, as its card's pills, from the card liveCardExtras filled: dead, dying with its Death Saving
// Throws, or stable (the health owner's label), Concentration and the conditions, Temporary Hit Points, Heroic Inspiration and its
// companions with their Hit Points. The one wording of a card's state.
func cardPills(c liveCard) []livePill {
	pills := []livePill{}
	dead := c.Health == "dead"
	switch c.Health {
	case "dead":
		pills = append(pills, livePill{"Dead", "crimson"})
	case "dying":
		pills = append(pills, livePill{fmt.Sprintf("Dying · saves %d✓ %d✗", c.DeathSucc, c.DeathFail), "crimson"})
	case "stable":
		pills = append(pills, livePill{"Stable", "gold"})
	}
	for _, cd := range c.Conds {
		pills = append(pills, livePill{cd.Label, cd.Tone})
	}
	if !dead && c.TempHP > 0 {
		pills = append(pills, livePill{fmt.Sprintf("+%d Temp HP", c.TempHP), "arcane"})
	}
	if c.Inspired {
		pills = append(pills, livePill{"★ Inspiration", "gold"})
	}
	for _, cm := range c.Comps {
		hp := fmt.Sprintf("%d/%d", cm.HP, cm.MaxHP)
		if cm.Away {
			hp = "away"
		}
		pills = append(pills, livePill{cm.Icon + " " + cm.Label + " " + hp, "emerald"})
	}
	return pills
}
