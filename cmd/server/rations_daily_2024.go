package main

// Step 6 of the Dec 2026 server survey plan (rations, version A; the admin agent and the coder agreed, the owner approved Dec 10):
//   - The SRD ties food to the day (a character needs food each day: SRD p.185, Rations p.99), not to the rest. New campaigns default to
//     food_and_water "daily": one ration per character for each story day that passes, drawn as the story clock moves into a new day.
//   - "thirds" (Corwin's table rule in Thornvale): a third of a ration a day, so one ration every third story day.
//   - "tracked" stays what it was, one ration per Long Rest, and every campaign that existed before this change keeps it until its GM
//     switches (a one-time schema step pins it, since the default moved). "assumed" (no rations) stays opt-in.
//   - Each character carries fed_through_day, the story day its food covers. Every clock move (pass-time, a party rest, gm/time advance:
//     ageCampaignEffects) draws what the days since then owe, so the same day is never charged twice whichever route moved the clock. A
//     switch of the rule starts every character at the current day: nothing is charged for the past. A character with none left goes
//     without, said in the party chat; what that does (Malnutrition) is the GM's ruling.

import (
	"database/sql"
	"fmt"
	"strings"
)

// rationsPinTracked: the campaigns that existed when the default became "daily" keep one ration per Long Rest (the step runs once per
// database: its text is its name in the ledger).
const rationsPinTracked = `UPDATE lobbies SET table_rules = COALESCE(table_rules, '{}'::jsonb) || '{"food_and_water": "tracked"}'::jsonb
	WHERE NOT (COALESCE(table_rules, '{}'::jsonb) ? 'food_and_water')`

// rationDays: how many story days one ration covers under a food rule (0: rations aren't drawn by the day).
func rationDays(rule string) int {
	switch rule {
	case "daily":
		return 1
	case "thirds":
		return 3
	}
	return 0
}

// storyDayOf: the campaign's story day now.
func storyDayOf(lobby int) int {
	_, rounds, startMin := whereState(lobby)
	day, _ := storyDayTime(rounds, startMin)
	return day
}

// resetFedThrough: every character of the campaign is fed through today (a switch of the food rule charges nothing for the past).
func resetFedThrough(lobby int) {
	db.Exec(`UPDATE characters SET fed_through_day = $2 WHERE lobby_id = $1`, lobby, storyDayOf(lobby))
}

// foodRuleSwitched: after a save of the table rules, a changed food rule starts the day count afresh.
func foodRuleSwitched(lobby int, before, after string) {
	if before != after {
		resetFedThrough(lobby)
	}
}

// drawDayRations: the rations the story days since each character's fed_through_day owe, under a daily or thirds rule, eaten from its
// pack, with one line in the party chat. A character not yet counted (joined since, or before this rule) starts at today.
func drawDayRations(lobby int) []string {
	per := rationDays(tableRule(lobby, "food_and_water"))
	if per == 0 {
		return nil
	}
	today := storyDayOf(lobby)
	rows, err := db.Query(`SELECT id, name, fed_through_day FROM characters WHERE lobby_id = $1 AND NOT COALESCE(is_dead, false) ORDER BY id`, lobby)
	if err != nil {
		return nil
	}
	type seat struct {
		id   int
		name string
		fed  sql.NullInt64
	}
	var seats []seat
	for rows.Next() {
		var s seat
		if rows.Scan(&s.id, &s.name, &s.fed) == nil {
			seats = append(seats, s)
		}
	}
	rows.Close()
	var ate, without []string
	for _, s := range seats {
		if !s.fed.Valid {
			db.Exec(`UPDATE characters SET fed_through_day = $2 WHERE id = $1`, s.id, today)
			continue
		}
		owed := (today - int(s.fed.Int64)) / per
		if owed <= 0 {
			continue
		}
		eaten := 0
		for i := 0; i < owed; i++ {
			if consumeInventoryItem(s.id, "Rations", "Ration") {
				eaten++
			}
		}
		db.Exec(`UPDATE characters SET fed_through_day = $2 WHERE id = $1`, s.id, int(s.fed.Int64)+owed*per)
		if eaten > 0 {
			ate = append(ate, fmt.Sprintf("%s ate %s (%d left)", s.name, rationWord(eaten), rationsLeft(s.id)))
		}
		if eaten < owed {
			without = append(without, fmt.Sprintf("%s (short %s)", s.name, rationWord(owed-eaten)))
		}
	}
	if len(ate) == 0 && len(without) == 0 {
		return nil
	}
	rule := "one ration a day"
	if per == 3 {
		rule = "a third of a ration a day, one every third day"
	}
	line := fmt.Sprintf("Food (%s): it is now day %d.", rule, today)
	if len(ate) > 0 {
		line += " " + strings.Join(ate, "; ") + "."
	}
	if len(without) > 0 {
		line += " Went without: " + strings.Join(without, "; ") + ". The GM rules what going without food does (Malnutrition); a ration given later doesn't eat for days already past."
	}
	postServerMessage(db, lobby, line)
	return []string{line}
}

// rationWord: "a ration", "2 rations".
func rationWord(n int) string {
	if n == 1 {
		return "a ration"
	}
	return fmt.Sprintf("%d rations", n)
}
