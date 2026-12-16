package main

// A settled health flag (owner, Dec 13, through the admin agent): when the admin agent's newest recommendation for a campaign is no_action and a human
// admin or the operator agreed, the flag is settled. A settled campaign is a working campaign: its card shows green, in the green
// group and the green count (owner, Dec 13: "it should show as green, not absent"; card_color, healthCardColor), with who agreed;
// its health keeps the flag's own color and reasons. GET /api/admin/health marks it "settled": true so an alert script can skip it.
// It comes back by itself, as a
// fresh flag for the admin agent to judge, when something new happens after the agreement:
//   - the color gets worse (yellow to red);
//   - a reason appears that the recommendation's snapshot didn't have (matched by its key, healthReason);
//   - a reason that was there has grown past its mark: a wait, quiet spell or count doubled, or a percentage moved
//     settledPctMark points the wrong way.
// A disagree verdict settles nothing. The snapshot is the card as it was when the admin agent posted the recommendation (health_seat_2024.go).

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/lib/pq"
)

// settledPctMark: how many percentage points worse a settled percentage reason may get before the flag comes back.
const settledPctMark = 15

// settledGrowth: how many times its agreed size a wait, a quiet spell or a count may reach before the flag comes back.
const settledGrowth = 2

// healthCard: a card's health as the health list writes it (campaign_glance_2024.go) and a snapshot keeps it.
type healthCard struct {
	Color   string         `json:"color"`
	Reasons []string       `json:"reasons"`
	Marks   []healthReason `json:"marks"`
}

// healthCardOf reads a card's health from the list's map or a snapshot's JSON.
func healthCardOf(v interface{}) healthCard {
	var h healthCard
	if raw, err := json.Marshal(v); err == nil {
		json.Unmarshal(raw, &h)
	}
	return h
}

// healthColorRank: how bad a card's color is (grey and none: 0).
func healthColorRank(c string) int {
	return map[string]int{"red": 3, "yellow": 2, "green": 1}[c]
}

// digitsRun: a reason's numbers, left out when a snapshot from before reasons had keys is matched by its words.
var digitsRun = regexp.MustCompile(`[0-9]+`)

// stillSettled: whether a flag agreed as no_action when the card was agreed stays settled now; when it doesn't, why it came back.
func stillSettled(agreed, now healthCard) (bool, string) {
	if now.Color != "red" && now.Color != "yellow" {
		return false, "" // nothing flagged: nothing to settle
	}
	if healthColorRank(now.Color) > healthColorRank(agreed.Color) {
		return false, fmt.Sprintf("the color got worse: %s to %s", agreed.Color, now.Color)
	}
	if len(agreed.Marks) == 0 { // a snapshot from before reasons had keys: match the words, numbers left out
		seen := map[string]bool{}
		for _, r := range agreed.Reasons {
			seen[digitsRun.ReplaceAllString(r, "#")] = true
		}
		for _, r := range now.Reasons {
			if !seen[digitsRun.ReplaceAllString(r, "#")] {
				return false, "a new reason: " + r
			}
		}
		return true, ""
	}
	was := map[string]healthReason{}
	for _, m := range agreed.Marks {
		was[m.Key] = m
	}
	for _, m := range now.Marks {
		a, ok := was[m.Key]
		if !ok {
			return false, "a new reason: " + m.Text
		}
		if why := reasonGrew(a, m); why != "" {
			return false, why
		}
	}
	return true, ""
}

// reasonGrew: how a reason has grown past its mark since it was agreed ("" when it hasn't).
func reasonGrew(agreed, now healthReason) string {
	switch now.Unit {
	case healthMinutes, healthCount:
		if agreed.Measure > 0 && now.Measure >= settledGrowth*agreed.Measure {
			return fmt.Sprintf("it has doubled since it was agreed: %s", now.Text)
		}
	case healthPctUp:
		if now.Measure >= agreed.Measure+settledPctMark {
			return fmt.Sprintf("up %d points since it was agreed: %s", int(now.Measure-agreed.Measure), now.Text)
		}
	case healthPctDown:
		if now.Measure <= agreed.Measure-settledPctMark {
			return fmt.Sprintf("down %d points since it was agreed: %s", int(agreed.Measure-now.Measure), now.Text)
		}
	}
	return ""
}

// settleHealthCard marks one card of the health list settled, or says why its agreed no_action no longer holds. rec is the campaign's
// newest health recommendation (latestHealthRecommendations), with its snapshot.
func settleHealthCard(c map[string]interface{}, rec map[string]interface{}) {
	if rec["recommendation"] != "no_action" || rec["verdict"] != "agree" {
		return
	}
	snap, _ := rec["snapshot"].(map[string]interface{})
	ok, why := stillSettled(healthCardOf(snap["health"]), healthCardOf(c["health"]))
	if !ok {
		if why != "" {
			c["settle_lapsed"] = why
		}
		return
	}
	c["settled"] = true
	c["needs_someone"] = false
	c["settled_by"], c["settled_at"] = rec["decided_by_name"], rec["decided_at"]
}

// healthCardColor: the color a card shows on Campaign Health and is counted and sorted by: green while its flag is settled, else its
// health's color (grey when it has none).
func healthCardColor(c map[string]interface{}) string {
	if c["settled"] == true {
		return "green"
	}
	if h := healthCardOf(c["health"]); h.Color != "" {
		return h.Color
	}
	return "grey"
}

// showHealthCards sets each card's card_color and puts the list in its colors' order (red, yellow, green, grey), keeping the list's
// order within a color: a settled card moves to the front of the green cards.
func showHealthCards(list []map[string]interface{}) {
	for _, c := range list {
		c["card_color"] = healthCardColor(c)
	}
	sort.SliceStable(list, func(i, j int) bool {
		return healthColorRank(list[i]["card_color"].(string)) > healthColorRank(list[j]["card_color"].(string))
	})
}

// recommendationDeciders: who recorded each recommendation's verdict, by name: the newest verdict in the admin action log, which
// recordRecommendationVerdict (the one writer) always writes, named as the log names its actors (named_accounts_2024.go). The log,
// not the row's decided_by_kind, because the owner deciding through the operator's route is named there.
func recommendationDeciders(ids []int) map[int]string {
	out := map[int]string{}
	if len(ids) == 0 {
		return out
	}
	rows, err := db.Query(`SELECT DISTINCT ON (row_id) row_id, by_whom FROM admin_changes
		WHERE kind = 'recommendation' AND field = 'verdict' AND row_id = ANY($1) ORDER BY row_id, id DESC`, pq.Array(ids))
	if err != nil {
		handledDBError(err)
		return out
	}
	defer rows.Close()
	byWhom := map[int]string{}
	for rows.Next() {
		var id int
		var by string
		if rows.Scan(&id, &by) == nil {
			byWhom[id] = by
		}
	}
	names := loadActorNames()
	for id, by := range byWhom {
		_, n := actorOf(by, names)
		if i := strings.LastIndex(n, " ("); i > 0 && strings.HasSuffix(n, ")") {
			n = n[:i]
		}
		out[id] = n
	}
	return out
}
