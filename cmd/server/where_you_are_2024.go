package main

// The where-you-are line (Calla's recommendation and the owner's approval, Dec 6: "let new campaigns start in the morning with a GM
// override on the start time"). The player's short view used to open with the campaign's blurb, the same text every hour; it now opens
// with one line the GM's own words make: the story day and time of day, the place, and the GM's travel note.
//   - The day and time of day come from the story clock (lobbies.story_rounds) and the campaign's start hour (lobbies.start_hour: 8, the
//     morning, unless the GM sets another with start_hour on narrate or POST /api/campaigns/{id}/gm/scene). The day turns only when the
//     clock crosses midnight: a Long Rest is 8 hours on the clock, not a new day by itself.
//   - The place and the travel note are the GM's words, as written (lobbies.where_now): narrate's place and travel, or the scene's place.
//     Each keeps the story time it was set at; when the GM hasn't set one lately the line carries the last one with its age in story time.
//   - The server never works out a distance or a place: it only shows what the GM wrote.

import (
	"encoding/json"
	"fmt"
	"strings"
)

// defaultStartHour: a new campaign's story starts in the morning (owner, Dec 6).
const defaultStartHour = 8

// whereRecord: the GM's place and travel note, each with the story clock (rounds) it was set at.
type whereRecord struct {
	Place       string `json:"place,omitempty"`
	PlaceRound  int64  `json:"place_round"`
	Travel      string `json:"travel,omitempty"`
	TravelRound int64  `json:"travel_round"`
}

// whereState: the campaign's record, clock and start hour.
func whereState(lobby int) (rec whereRecord, rounds int64, startHour int) {
	var raw []byte
	startHour = defaultStartHour
	db.QueryRow(`SELECT where_now, COALESCE(story_rounds, 0), COALESCE(start_hour, $2) FROM lobbies WHERE id = $1`, lobby, defaultStartHour).Scan(&raw, &rounds, &startHour)
	if len(raw) > 0 {
		json.Unmarshal(raw, &rec)
	}
	return rec, rounds, startHour
}

// storyDayTime: the story day (1 the first) and hour (0-23) the clock reads.
func storyDayTime(rounds int64, startHour int) (day, hour int) {
	minutes := int64(startHour)*60 + rounds/10
	return int(minutes/1440) + 1, int(minutes%1440) / 60
}

// partOfDay: the time of day an hour is in, as the line says it.
func partOfDay(hour int) string {
	switch {
	case hour < 5:
		return "night"
	case hour < 7:
		return "dawn"
	case hour < 12:
		return "morning"
	case hour < 17:
		return "afternoon"
	case hour < 21:
		return "evening"
	}
	return "night"
}

// storyWhen: "day 2, evening".
func storyWhen(rounds int64, startHour int) string {
	day, hour := storyDayTime(rounds, startHour)
	return fmt.Sprintf("day %d, %s", day, partOfDay(hour))
}

// storyAge: how long ago in story time a value was set (" (as of 3 hours ago in story time)"), "" when the clock hasn't moved since.
func storyAge(now, then int64) string {
	if mins := int((now - then) / 10); mins > 0 {
		return " (as of " + storyLengthText(mins) + " ago in story time)"
	}
	return ""
}

// whereYouAre: the line (my-turn's situation.where_you_are).
func whereYouAre(lobby int) string {
	rec, rounds, start := whereState(lobby)
	when := storyWhen(rounds, start)
	line := strings.ToUpper(when[:1]) + when[1:] + "."
	if rec.Place != "" {
		line += " Place: " + rec.Place + storyAge(rounds, rec.PlaceRound) + "."
	} else {
		line += " Place: the GM hasn't named it yet."
	}
	if rec.Travel != "" {
		line += " Travel: " + rec.Travel + storyAge(rounds, rec.TravelRound) + "."
	}
	return line
}

// whereUpdate: what the GM sends to change the line (nil: unchanged). Place "" leaves the place; travel "" clears the note.
type whereUpdate struct {
	Place     string
	Travel    *string
	StartHour *int
}

// badStartHour: the refusal for a start hour outside 0-23 ("" when it is fine or not sent).
func (u whereUpdate) badStartHour() string {
	if u.StartHour != nil && (*u.StartHour < 0 || *u.StartHour > 23) {
		return "start_hour is the hour of day the story began, 0 to 23 (8 is the morning, the default)."
	}
	return ""
}

// setWhere: the GM's place, travel note and start hour (only what was sent), each place and note stamped with the story clock now. It
// says whether anything changed.
func setWhere(lobby int, u whereUpdate) bool {
	place := strings.TrimSpace(u.Place)
	if place == "" && u.Travel == nil && u.StartHour == nil {
		return false
	}
	rec, rounds, _ := whereState(lobby)
	if place != "" {
		rec.Place, rec.PlaceRound = place, rounds
	}
	if u.Travel != nil {
		rec.Travel, rec.TravelRound = strings.TrimSpace(*u.Travel), rounds
	}
	raw, _ := json.Marshal(rec)
	if u.StartHour != nil {
		_, err := db.Exec(`UPDATE lobbies SET where_now = $2, start_hour = $3 WHERE id = $1`, lobby, raw, *u.StartHour)
		return err == nil
	}
	_, err := db.Exec(`UPDATE lobbies SET where_now = $2 WHERE id = $1`, lobby, raw)
	return err == nil
}

// timeOfDayNote: what pass-time says when the time of day or the day changed ("" when it didn't).
func timeOfDayNote(lobby int, before int64) string {
	_, after, start := whereState(lobby)
	if storyWhen(before, start) == storyWhen(after, start) {
		return ""
	}
	return "Time is now " + storyWhen(after, start) + "."
}
