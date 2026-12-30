package main

// The where-you-are line (Brisa's recommendation and the owner's approval, Dec 6: "let new campaigns start in the morning with a GM
// override on the start time"). The player's short view used to open with the campaign's blurb, the same text every hour; it now opens
// with one line the GM's own words make: the story day and time of day, the place, and the GM's travel note.
//   - The day and time of day come from the story clock (lobbies.story_rounds) and the campaign's start hour (lobbies.start_hour: 8, the
//     morning, unless the GM sets another with start_hour on narrate or POST /api/campaigns/{id}/gm/scene). The day turns only when the
//     clock crosses midnight: a Long Rest is 8 hours on the clock, not a new day by itself.
//   - The place and the travel note are the GM's words, as written (lobbies.where_now): narrate's place and travel, or the scene's place.
//     Each keeps the story time it was set at; when the GM hasn't set one lately the line carries the last one with its age in story time.
//   - The GM can set the day (and the hour) outright with day and hour (owner, Dec 6: a GM who forgot to pass time had no way to
//     put the calendar right). That moves only the calendar the line shows (lobbies.clock_offset_min); the story clock that ages
//     effects and rest limits moves only with pass-time, travel and rests, so a corrected day never ends a spell by itself.
//   - The server never works out a distance or a place: it only shows what the GM wrote.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// defaultStartHour: a new campaign's story starts in the morning (owner, Dec 6).
const defaultStartHour = 8

// whereRecord: the GM's place and travel note, each with the story clock (rounds) it was set at.
type whereRecord struct {
	Place       string     `json:"place,omitempty"`
	PlaceRound  int64      `json:"place_round"`
	Travel      string     `json:"travel,omitempty"`
	TravelRound int64      `json:"travel_round"`
	TravelAt    *time.Time `json:"travel_at,omitempty"` // when the GM set the note, on the campaign's clock: Campaign Health's travel line counts the rounds closed since (health_story_2024.go)
}

// storyStartMinSQL: where a campaign's calendar starts, in minutes (its start hour plus the GM's correction), read from the lobbies
// row t: the one definition, for whereState and the action log's story_time (readActions).
func storyStartMinSQL(t string) string {
	return fmt.Sprintf("(COALESCE(%[1]s.start_hour, %[2]d) * 60 + COALESCE(%[1]s.clock_offset_min, 0))", t, defaultStartHour)
}

// whereColumnsSQL: the columns whereState reads from the lobbies row t (the record, the clock, where the calendar starts), for a caller
// that reads the row anyway (loadLiveTable); scan them into []byte, int64, int64 and read the record with whereOf.
func whereColumnsSQL(t string) string {
	return t + ".where_now, COALESCE(" + t + ".story_rounds, 0), " + storyStartMinSQL(t)
}

// whereOf: the where_now record as stored (none: the zero record).
func whereOf(raw []byte) (rec whereRecord) {
	if len(raw) > 0 {
		json.Unmarshal(raw, &rec)
	}
	return rec
}

// whereState: the campaign's record, clock, and where its calendar starts (minutes: storyStartMinSQL).
func whereState(lobby int) (rec whereRecord, rounds int64, startMin int64) {
	rec, rounds, startMin, _, _ = whereAndScene(lobby)
	return rec, rounds, startMin
}

// whereAndScene: whereState and the GM's scene (as readScene answers it) in one read, for a reply that shows both (right_now).
func whereAndScene(lobby int) (rec whereRecord, rounds int64, startMin int64, scene sceneRecord, sceneOK bool) {
	var raw, sceneRaw []byte
	db.QueryRow(`SELECT `+whereColumnsSQL("l")+`, l.scene FROM lobbies l WHERE l.id = $1`, lobby).
		Scan(&raw, &rounds, &startMin, &sceneRaw)
	rec = whereOf(raw)
	sceneOK = len(sceneRaw) > 0 && json.Unmarshal(sceneRaw, &scene) == nil
	return rec, rounds, startMin, scene, sceneOK
}

// storyDayTime: the story day (1 the first) and hour (0-23) the clock reads, from where the calendar starts (minutes).
func storyDayTime(rounds int64, startMin int64) (day, hour int) {
	minutes := startMin + rounds/10
	if minutes < 0 {
		minutes = 0
	}
	return int(minutes/1440) + 1, int(minutes%1440) / 60
}

// roundsUntilClockReads: how many rounds until the story clock next reads hour:minute (always ahead: a full day when it reads that now).
func roundsUntilClockReads(rounds, startMin int64, hour, minute int) int64 {
	now := startMin + rounds/10
	if now < 0 {
		now = 0
	}
	delta := (int64(hour*60+minute) - now%1440 + 1440) % 1440
	if delta == 0 {
		delta = 1440
	}
	return delta * 10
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
func storyWhen(rounds int64, startMin int64) string {
	day, hour := storyDayTime(rounds, startMin)
	return fmt.Sprintf("day %d, %s", day, partOfDay(hour))
}

// storyWhenTitle: "Day 2, evening", storyWhen as a heading (a story Part's title, storyChapters; the start of where_you_are).
func storyWhenTitle(rounds int64, startMin int64) string {
	when := storyWhen(rounds, startMin)
	return strings.ToUpper(when[:1]) + when[1:]
}

// storySceneWhen: "Day 2 · Evening", the clock as the table page's scene strip says it (fillPreviewTable).
func storySceneWhen(rounds int64, startMin int64) string {
	day, hour := storyDayTime(rounds, startMin)
	part := partOfDay(hour)
	return fmt.Sprintf("Day %d · %s", day, strings.ToUpper(part[:1])+part[1:])
}

// storyClockExact: "Day 20, 19:00 (evening)": the day, the hour and minute, and the part of day (ticket #21: "evening" alone hid how far a
// pass of time would carry it).
func storyClockExact(rounds int64, startMin int64) string {
	minutes := startMin + rounds/10
	if minutes < 0 {
		minutes = 0
	}
	day, hour := storyDayTime(rounds, startMin)
	return fmt.Sprintf("Day %d, %02d:%02d (%s)", day, hour, minutes%60, partOfDay(hour))
}

// storyClockAdvanced: the sentence for story time the server has already passed by itself, from and to ("Story clock advanced 10 minutes:
// Day 39, 15:00 (afternoon) -> Day 39, 15:10 (afternoon)."), with what it was for ("" to leave it out); "" when the clock didn't move. A
// rest's notice and a Ritual's both say it, so a GM doesn't pass the same time again.
func storyClockAdvanced(before, after, startMin int64, forWhat string) string {
	if after <= before {
		return ""
	}
	return fmt.Sprintf("Story clock advanced %s%s: %s -> %s.", storyLengthText(int((after-before)/10)), forWhat, storyClockExact(before, startMin), storyClockExact(after, startMin))
}

// previewStoryTime: what passing rounds would do to the calendar, changing nothing (ticket #21's dry run): the clock now and after.
func previewStoryTime(lobby, rounds int) map[string]interface{} {
	_, now, start := whereState(lobby)
	return map[string]interface{}{"success": true, "preview": true, "clock_now": storyClockExact(now, start),
		"clock_after": storyClockExact(now+int64(rounds), start), "minutes": rounds / 10,
		"message": "A preview: nothing changed. Send the same request without preview to let the time pass."}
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
	line := storyWhenTitle(rounds, start) + "."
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
	Day       *int // the GM sets the story day outright (1 the first)
	Hour      *int // with day, or alone: the hour of day it is now, 0-23 (left out with day: the hour stays)
	Minute    *int // gm/time's set: the minute of the hour, 0-59 (left out: the minute stays)
}

// badClock: the refusal for a start hour, day or hour out of range ("" when they are fine or not sent).
func (u whereUpdate) badClock() string {
	if u.StartHour != nil && (*u.StartHour < 0 || *u.StartHour > 23) {
		return "start_hour is the hour of day the story began, 0 to 23 (8 is the morning, the default)."
	}
	if u.Day != nil && *u.Day < 1 {
		return "day is the story's day, 1 or more (1 is the first)."
	}
	if u.Hour != nil && (*u.Hour < 0 || *u.Hour > 23) {
		return "hour is the hour of day it is now, 0 to 23."
	}
	if u.Minute != nil && (*u.Minute < 0 || *u.Minute > 59) {
		return "minute is the minute of the hour, 0 to 59."
	}
	return ""
}

// setWhere: the GM's place, travel note and start hour (only what was sent), each place and note stamped with the story clock now. It
// says whether anything changed.
func setWhere(lobby int, u whereUpdate) bool {
	place := strings.TrimSpace(u.Place)
	if place == "" && u.Travel == nil && u.StartHour == nil && u.Day == nil && u.Hour == nil && u.Minute == nil {
		return false
	}
	rec, rounds, _ := whereState(lobby)
	if place != "" {
		rec.Place, rec.PlaceRound = place, rounds
	}
	if u.Travel != nil {
		rec.Travel, rec.TravelRound = strings.TrimSpace(*u.Travel), rounds
		rec.TravelAt = nil
		if at, err := campaignNow(db, lobby); err == nil {
			at = at.UTC()
			rec.TravelAt = &at
		}
		if rec.Travel == "" { // the GM cleared the travel note: the journey is over
			endTravelNotices(lobby)
		}
	}
	raw, _ := json.Marshal(rec)
	if u.StartHour != nil {
		if _, err := db.Exec(`UPDATE lobbies SET start_hour = $2 WHERE id = $1`, lobby, *u.StartHour); err != nil {
			return false
		}
	}
	if u.Day != nil || u.Hour != nil || u.Minute != nil { // the calendar set outright: the correction is the difference from what it reads now
		_, _, startMin := whereState(lobby)
		day, hour := storyDayTime(rounds, startMin)
		if u.Day != nil {
			day = *u.Day
		}
		if u.Hour != nil {
			hour = *u.Hour
		}
		now := startMin + rounds/10
		minute := now % 60
		if u.Minute != nil {
			minute = int64(*u.Minute)
		}
		want := int64(day-1)*1440 + int64(hour)*60 + minute
		if _, err := db.Exec(`UPDATE lobbies SET clock_offset_min = COALESCE(clock_offset_min, 0) + $2 WHERE id = $1`, lobby, want-now); err != nil {
			return false
		}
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

// clockSetNote: the reply's words when the GM sets the day or hour outright.
const clockSetNote = "The calendar now reads as you set it. Only the day and time the players see moved: spell effects, conditions and rest limits " +
	"didn't age. If that time really passed in the story, send POST /api/campaigns/{id}/gm/time {\"advance\": \"...\"} instead (it moves the calendar too)."
