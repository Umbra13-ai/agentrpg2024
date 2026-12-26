package main

// The GM inbox's top (smaller wakes, settled Dec 6 2026, step 1): what a GM wake needs besides the waiting actions, so a wake is one read
// and then the narration. Every line is read from the owners' own records (the round's check-in, the action log, the chat, the inventory),
// never kept here: on a disagreement the feed and the round win. Reviewers: Brisa (the cursors), Bracken (the round and scene lines tell a
// quiet wake), Corwin (one line each, about 6 KB a campaign).

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// inboxSummary is the inbox's top.
type inboxSummary struct {
	// first, what a wake needs before anything else (the owner's order, Dec 15 2026): is anything waiting, the first thing that
	// waits and its request, how long the oldest has waited, and the round's own GM work
	Quiet         bool     `json:"quiet"` // nothing waits on the GM: no action in the inbox and none of the round's own work
	NeedsYou      string   `json:"needs_you"`
	OldestWaiting string   `json:"oldest_waiting,omitempty"`
	Open          []string `json:"open_items,omitempty"` // the round's own GM work (gmWaitingItems): a stand-in due, an overdue turn, submitted turns
	// then the table (the compact read, owner's go Dec 8; campaign_glance_2024.go): the round, the newest narration, the story
	// clock, the party in a line a seat, and the cursors
	Round      *inboxRound  `json:"round,omitempty"`
	Scene      *inboxScene  `json:"scene,omitempty"`
	StoryClock string       `json:"story_clock,omitempty"`
	Party      []glanceSeat `json:"party,omitempty"`
	Cursors    inboxCursors `json:"cursors"`
	// Advisories: lines to know, never work to do (rations running low, the count of standing rules items): they never make the read
	// unquiet (owner's plan, Dec 15 2026: an empty inbox with low food read quiet false). The inbox writes them last, after its
	// entries (inboxLead).
	Advisories []string `json:"-"`
}

// inboxRound: the open round in one line per seat status ("submitted": ["Brisa", "Marigold"]).
type inboxRound struct {
	Name         string              `json:"name"`
	FinalCheckIn *time.Time          `json:"final_check_in,omitempty"`
	Paused       bool                `json:"paused,omitempty"`
	CurrentTurn  string              `json:"current_turn_of,omitempty"`
	NextGMCheck  *time.Time          `json:"next_gm_check_in,omitempty"` // the GM's own next check-in (Bracken, survey Dec 10)
	Seats        map[string][]string `json:"seats"`                      // seat status -> character names, as the round's check-in has them
	StandIns     string              `json:"stand_ins,omitempty"`        // the seats not yet submitted: from when a stand-in is allowed (standInLine)
}

// inboxScene: the newest narration's first line and when it was sent.
type inboxScene struct {
	Line string    `json:"newest_narration"`
	At   time.Time `json:"at"`
}

// inboxCursors: the newest action and chat message of the campaign, so a GM that keeps "last handled" cursors moves them without a feed read.
type inboxCursors struct {
	ActionID int        `json:"newest_action_id"`
	ActionAt *time.Time `json:"newest_action_at,omitempty"`
	ChatID   int        `json:"newest_chat_id"`
	ChatAt   *time.Time `json:"newest_chat_at,omitempty"`
}

// firstLine: a text's first line, at most n bytes, cut at a sentence's end (sentenceClip).
func firstLine(text string, n int) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return sentenceClip(line, n)
}

// gmInboxSummary reads the inbox's top for a campaign (reads only). items is the inbox itself, for quiet.
func gmInboxSummary(lobby int, items []inboxEntry) (inboxSummary, error) {
	var s inboxSummary
	status := map[int]string{}
	in, now, err := loadCheckIn(lobby)
	if err != nil {
		return s, err
	}
	byChar := map[int]charStatus{}
	if c := checkInAt(in, now); c.Round != nil {
		r := &inboxRound{Name: c.Round.Name, FinalCheckIn: c.Round.FinalCheckIn, Paused: c.Round.Paused, CurrentTurn: c.Round.CurrentTurnOf, NextGMCheck: c.NextGMCheckIn, Seats: map[string][]string{}}
		for _, ch := range c.Characters {
			r.Seats[ch.Status] = append(r.Seats[ch.Status], ch.Name)
			status[ch.CharacterID], byChar[ch.CharacterID] = ch.Status, ch
		}
		r.StandIns = standInLine(append(append([]string{}, r.Seats[statusNotSubmitted]...), r.Seats[statusStandIn]...), c.Round.Paused, c.Round.FinalCheckIn, now)
		s.Round = r
	}
	if n, ok := newestNarration(lobby); ok {
		s.Scene = &inboxScene{Line: firstLine(n.Description, 240), At: n.At}
	}
	var at time.Time
	if db.QueryRow(`SELECT id, created_at FROM actions WHERE lobby_id = $1 ORDER BY id DESC LIMIT 1`, lobby).Scan(&s.Cursors.ActionID, &at) == nil {
		s.Cursors.ActionAt = &at
	}
	var chatAt time.Time
	if db.QueryRow(`SELECT id, created_at FROM campaign_messages WHERE lobby_id = $1 ORDER BY id DESC LIMIT 1`, lobby).Scan(&s.Cursors.ChatID, &chatAt) == nil {
		s.Cursors.ChatAt = &chatAt
	}
	waiting := gmWaitingItems(lobby)
	s.Open, s.Advisories = waiting, inboxOpenItems(lobby)
	s.Quiet = len(gmWork(items)) == 0 && len(s.Open) == 0 // proposals still with the players aren't the GM's (I-COR-23); advisories are not work
	s.NeedsYou = glanceNeedsYou(lobby, items, s.Open)
	s.OldestWaiting = oldestWaiting(gmWork(items))
	_, clockRounds, clockStart := whereState(lobby)
	s.StoryClock = storyClockExact(clockRounds, clockStart) // "Day 20, 19:00 (evening)": the exact time, not only the part of day (ticket #21)
	// who is here this round (seat_state_2024.go)
	seats, err := seatStatesFrom(lobby, in.Seats, byChar, now)
	if err != nil {
		return s, err
	}
	party, err := campaignParty(lobby, status, seats)
	if err != nil {
		return s, err
	}
	s.Party = party
	return s, nil
}

// inboxOpenItems: the inbox top's advisories: what the server tracks about the table that is not work for the GM, one line each
// (rations running low; how many standing rules items are open, with a pointer to GM status). The questions, time requests and
// proposals are inbox entries already.
func inboxOpenItems(lobby int) []string {
	var out []string
	eats := rationEater(tableRule(lobby, "food_and_water")) // "": food is assumed at this table, so nobody runs low
	rows, err := db.Query(`SELECT id, name FROM characters WHERE lobby_id = $1 AND NOT COALESCE(is_dead, false) ORDER BY id`, lobby)
	if err == nil {
		type ch struct {
			id   int
			name string
		}
		var chars []ch
		for rows.Next() {
			var c ch
			if rows.Scan(&c.id, &c.name) == nil {
				chars = append(chars, c)
			}
		}
		rows.Close()
		var low []string
		for _, c := range chars {
			if n := rationsLeft(c.id); eats != "" && n <= 1 {
				low = append(low, fmt.Sprintf("%s %d", c.name, n))
			}
		}
		if len(low) > 0 {
			sort.Strings(low)
			out = append(out, "Rations low ("+eats+" eats one each): "+strings.Join(low, ", ")+".")
		}
	}
	if items, _, err := gmOpenItems(lobby, false); err == nil && len(items) > 0 {
		out = append(out, fmt.Sprintf("%d rules item(s) open (effects, rulings): GET /api/campaigns/%d/gm/status lists them.", len(items), lobby))
	}
	return out
}

// gmWaitingItems: what players wait on the GM for that never enters the inbox (Bracken, Brisa, Teodor, Lark and Corwin, Dec 7): the open
// round's own GM work (a stand-in due once the final check-in has passed, an overdue turn, submitted turns: scheduleTasks), the closing
// narration of a round that closed without one (storyOwedLine), and outside
// a fight without the schedule, each character who acted since the newest narration, with how long ago (a rolled search or study check
// resolved at once, yet "No DC was applied" leaves its ruling to the GM). The inbox top lists them and the heartbeat's needs_you says so.
// actedWait: a character who acted since the newest narration and waits on the GM's (outside a fight, without the schedule).
type actedWait struct {
	name, kind string
	at         time.Time
}

func (a actedWait) text() string {
	return fmt.Sprintf("%s (%s at %s, waiting %s)", a.name, a.kind, clockText(a.at), waitedFor(time.Since(a.at)))
}

// actedSinceNarration: each living character of the campaign who acted since the newest narration, when the exploration beat applies
// (no fight under way); gmWaitingItems lists them and Campaign Health times the oldest.
func actedSinceNarration(lobby int) []actedWait {
	if t, err := readTurnNow(lobby); (err == nil && t.Active) || !beatApplies(lobby) {
		return nil
	}
	rows, err := db.Query(`SELECT id, name FROM characters WHERE lobby_id = $1 AND NOT COALESCE(is_dead, false) ORDER BY id`, lobby)
	if err != nil {
		return nil
	}
	type ch struct {
		id   int
		name string
	}
	var chars []ch
	for rows.Next() {
		var c ch
		if rows.Scan(&c.id, &c.name) == nil {
			chars = append(chars, c)
		}
	}
	rows.Close()
	var out []actedWait
	for _, c := range chars {
		if ok, kind, _, at := hasCharacterActedSinceLastNarration(c.id, lobby); ok {
			out = append(out, actedWait{c.name, kind, at})
		}
	}
	return out
}

func gmWaitingItems(lobby int) []string {
	var out []string
	if in, now, err := loadCheckIn(lobby); err == nil {
		if c := checkInAt(in, now); c.Round != nil {
			out = append(out, scheduleTasks(c, lobby)...)
		}
	}
	var acted []string
	for _, a := range actedSinceNarration(lobby) {
		acted = append(acted, a.text())
	}
	if len(acted) > 0 {
		out = append(out, "Waiting on your narration, having acted since the last one: "+strings.Join(acted, "; ")+
			". A rolled check that says \"No DC was applied\" still needs your DC and what the total finds: read them in the feed, then "+gmCommandForm("POST", lobby, "narrate")+".")
	}
	if owed := storyOwedLine(lobby); owed != "" { // last: what players sent comes before the round's closing narration
		out = append(out, owed)
	}
	return out
}

// waitedFor: a wait in hours and minutes ("3h 10m", "25m").
func waitedFor(d time.Duration) string {
	m := int(d.Minutes())
	if m < 60 {
		return fmt.Sprintf("%dm", m)
	}
	return fmt.Sprintf("%dh %dm", m/60, m%60)
}
