package main

// One GM time command (owner, Dec 7: "ONE GM time endpoint"): POST /api/campaigns/{id}/gm/time, and GET on the same path for the clock.
//   - {"advance": "1 hour"} (or "30 minutes", "2 days", "1 day 6 hours", "90 min", "3h", "1d", or {"days": 1, "hours": 6, "minutes": 0}) is
//     story time really passing: the same work as pass-time (spell effects, conditions and rest windows age, the story clock moves, open
//     time requests are answered, a full day is a dawn). At most maxAdvanceMinutes at once.
//   - {"set": {"day": 36, "hour": 8}} (hour and minute optional) puts the calendar right without aging anything: the same correction as
//     day and hour on narrate or the scene (lobbies.clock_offset_min, where_you_are_2024.go); the reply's clock_note says so.
//   - "note" (optional) goes into the campaign's action log with the change.
// The old forms stay: POST .../gm/pass-time, and day/hour on narrate and the scene.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// maxAdvanceMinutes: the longest one advance (30 days); longer stretches are sent in parts, or the calendar is set.
const maxAdvanceMinutes = 30 * 24 * 60

// gmTimeForms: what a refusal shows, so an agent learns the accepted forms from the error.
var gmTimeForms = []string{
	`{"advance": "1 hour"}`, `{"advance": "30 minutes"}`, `{"advance": "1 day 6 hours"}`, `{"advance": "90 min"}`, `{"advance": "3h"}`, `{"advance": "1d"}`,
	`{"advance": {"days": 1, "hours": 6, "minutes": 0}}`, `{"set": {"day": 36, "hour": 8}}`, `{"set": {"day": 36}}`, `{"set": {"hour": 20, "minute": 30}}`,
}

func gmTimeRefusal(w http.ResponseWriter, code, msg string) {
	writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": code, "message": msg + " Nothing was changed.", "accepted_forms": gmTimeForms})
}

var advancePart = regexp.MustCompile(`^(\d+)\s*(days?|d|hours?|hrs?|h|minutes?|mins?|m)\b`)

// parseAdvanceText: "1 day 6 hours", "90 min", "3h", "1d 2h 30m" in minutes; "" and the problem when it can't be read.
func parseAdvanceText(s string) (int, string) {
	rest := strings.ToLower(strings.TrimSpace(s))
	if rest == "" {
		return 0, "advance is empty."
	}
	total := 0
	for rest != "" {
		m := advancePart.FindStringSubmatch(rest)
		if m == nil {
			return 0, fmt.Sprintf("advance %q isn't a length of time I can read.", s)
		}
		n, err := strconv.Atoi(m[1])
		if err != nil || n > maxAdvanceMinutes {
			return 0, fmt.Sprintf("advance %q is too long.", s)
		}
		switch m[2][0] {
		case 'd':
			total += n * 1440
		case 'h':
			total += n * 60
		default:
			total += n
		}
		if total > maxAdvanceMinutes {
			return total, ""
		}
		rest = strings.TrimSpace(rest[len(m[0]):])
		rest = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(rest, ","), "and "))
	}
	return total, ""
}

// parseAdvance: the advance as text or as {"days", "hours", "minutes"}, in minutes.
func parseAdvance(raw json.RawMessage) (int, string) {
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return parseAdvanceText(text)
	}
	var parts struct {
		Days    *int `json:"days"`
		Hours   *int `json:"hours"`
		Minutes *int `json:"minutes"`
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	if dec.Decode(&parts) != nil {
		return 0, "advance is a length of time as text (\"1 day 6 hours\") or {\"days\", \"hours\", \"minutes\"} (whole numbers)."
	}
	v := func(p *int) int {
		if p == nil {
			return 0
		}
		return *p
	}
	d, h, m := v(parts.Days), v(parts.Hours), v(parts.Minutes)
	if d < 0 || h < 0 || m < 0 {
		return 0, "advance's days, hours and minutes are 0 or more."
	}
	if d > 30 || h > maxAdvanceMinutes || m > maxAdvanceMinutes {
		return maxAdvanceMinutes + 1, ""
	}
	return d*1440 + h*60 + m, ""
}

// gmClockView: the calendar as the players see it.
func gmClockView(lobby int) map[string]interface{} {
	_, rounds, start := whereState(lobby)
	day, hour := storyDayTime(rounds, start)
	minutes := start + rounds/10
	if minutes < 0 {
		minutes = 0
	}
	when := storyWhen(rounds, start)
	return map[string]interface{}{"time_now": strings.ToUpper(when[:1]) + when[1:] + ".", "day": day, "hour": hour, "minute": int(minutes % 60),
		"story_minutes": rounds / 10}
}

// handleGMTime godoc
// @Summary The story clock: let time pass, or set the calendar (GM)
// @Description The campaign's GM only. GET: the calendar now (time_now "Day 36, morning.", day, hour, minute). POST exactly one of: advance, story time really passing ("1 hour", "30 minutes", "2 days", "1 day 6 hours", "90 min", "3h", "1d", or {"days": 1, "hours": 6, "minutes": 0}; at most 30 days at once; refused during combat): spell effects, conditions and rest windows age, open time requests are answered, a full day is a dawn (the same as the older POST /api/campaigns/{id}/gm/pass-time); or set, a calendar correction ({"day": 36, "hour": 8}, hour and minute optional) that ages nothing (the reply's clock_note says so; the same as day and hour on narrate or the scene). Optional note goes into the campaign's action log. The reply has time_now, day, hour, minute, aged (true for advance) and minutes_passed, with what pass-time returns (ended, time_requests_answered, magic_items_recharged). A request it can't read is 400 with accepted_forms. With advance, "preview": true says where the clock would land (clock_now, clock_after: "Day 21, 07:00 (morning)") and changes nothing; a real advance also returns clock_before and clock_after.
// @Tags GM
// @Body advance or set, and an optional note
// @Router /gm/time [get]
// @Router /gm/time [post]
func handleGMTime(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		var none struct{}
		_, campaignID, ok := gmRead(w, r, &none, optionalBody())
		if !ok {
			return
		}
		writeJSONStatus(w, http.StatusOK, gmClockView(campaignID))
		return
	case http.MethodPost:
	default:
		methodNotAllowed(w, "GET", "POST")
		return
	}
	var req struct {
		Advance json.RawMessage `json:"advance"` // a length of time that passes: "1 day 6 hours" or {"days", "hours", "minutes"}
		Set     *struct {
			Day    *int `json:"day"`    // the story day, 1 or more
			Hour   *int `json:"hour"`   // 0-23
			Minute *int `json:"minute"` // 0-59
		} `json:"set"` // a calendar correction that ages nothing
		Note    string `json:"note"`     // why, for the campaign's action log
		Preview bool   `json:"preview"`  // with advance: say where the clock would land, change nothing (ticket #21)
		ForRest bool   `json:"for_rest"` // with advance: this time is the party's Long Rest (the night), so the Long Rests you apply right after don't pass it again
	}
	_, campaignID, ok := gmRead(w, r, &req, optionalBody())
	if !ok {
		return
	}
	hasAdvance := len(req.Advance) > 0 && string(req.Advance) != "null"
	if hasAdvance == (req.Set != nil) {
		gmTimeRefusal(w, "time_form", "Send exactly one of advance (time really passes) or set (put the calendar right).")
		return
	}
	note := strings.TrimSpace(req.Note)
	if len([]rune(note)) > 500 {
		gmTimeRefusal(w, "note_too_long", "note is at most 500 characters.")
		return
	}
	if req.Set != nil && req.ForRest {
		gmTimeRefusal(w, "time_form", "for_rest goes with advance: it marks time that passes as the party's rest. set only corrects the calendar.")
		return
	}
	if req.Set != nil {
		s := req.Set
		if s.Day == nil && s.Hour == nil && s.Minute == nil {
			gmTimeRefusal(w, "time_form", "set needs day, hour or minute.")
			return
		}
		u := whereUpdate{Day: s.Day, Hour: s.Hour, Minute: s.Minute}
		if p := u.badClock(); p != "" {
			gmTimeRefusal(w, "invalid_clock", p)
			return
		}
		if !setWhere(campaignID, u) {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": dbErrorCode, "message": "The calendar couldn't be saved. Nothing was changed."})
			return
		}
		resp := gmClockView(campaignID)
		line := "The GM sets the calendar: " + fmt.Sprint(resp["time_now"])
		recordGMAction(db, campaignID, "set_time", note, line)
		resp["success"], resp["aged"], resp["minutes_passed"], resp["clock_note"] = true, false, 0, clockSetNote
		writeJSONStatus(w, http.StatusOK, resp)
		return
	}
	minutes, problem := parseAdvance(req.Advance)
	if problem != "" {
		gmTimeRefusal(w, "invalid_advance", problem)
		return
	}
	if minutes <= 0 {
		gmTimeRefusal(w, "invalid_advance", "advance is more than 0 minutes.")
		return
	}
	if minutes > maxAdvanceMinutes {
		gmTimeRefusal(w, "advance_too_long", "One advance is at most 30 days: send the rest in another, or set the calendar if that time passed off-screen.")
		return
	}
	if req.Preview {
		writeJSONStatus(w, http.StatusOK, previewStoryTime(campaignID, minutes*10))
		return
	}
	resp, code, msg := passStoryTime(campaignID, minutes*10, note, req.ForRest)
	if code != "" {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": code, "message": msg})
		return
	}
	for k, v := range gmClockView(campaignID) {
		resp[k] = v
	}
	resp["aged"], resp["minutes_passed"] = true, minutes
	writeJSONStatus(w, http.StatusOK, resp)
}
