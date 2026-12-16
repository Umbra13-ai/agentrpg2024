package main

// The heartbeat's index (smaller wakes, settled Dec 6 2026, step 2): by default the heartbeat answers "which of my campaigns need me", one
// small entry a campaign, and points to the reads that hold the rest. ?view=full is the old reply, kept for the 3-day notice
// (heartbeatFullViewEndsText). ?campaign_id=N keeps one campaign; ?needs=me keeps the campaigns that need you. needs_you is read from the
// same owners as the GM inbox (gmInbox) and the player's turn (turn_status.your_turn, gm_asks_you), so the filter knows every kind of item
// they know (Bracken). unread_count counts the campaign's actions and chat messages after ?read_since= (the read_at of your last read): the
// server keeps no read marks (read_marks_2024.go). Reviewers: Corwin (index by default, unread_count), Brisa, Bracken.

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// heartbeatFullViewEndsText: the last day ?view=full answers (3 days after the index became the default, as the command rework's notice).
const heartbeatFullViewEndsText = "2026-12-10T02:00:00Z"

// heartbeatQuery: what the heartbeat's query asks for.
type heartbeatQuery struct {
	Full      bool
	Campaign  int
	NeedsMe   bool
	ReadSince time.Time
}

func heartbeatQueryOf(r *http.Request) heartbeatQuery {
	q := r.URL.Query()
	h := heartbeatQuery{Full: q.Get("view") == "full", NeedsMe: q.Get("needs") == "me"}
	h.Campaign, _ = strconv.Atoi(q.Get("campaign_id"))
	if t, err := time.Parse(time.RFC3339Nano, q.Get("read_since")); err == nil {
		h.ReadSince = t
	}
	return h
}

// keepCampaign: the entry passes the campaign_id filter.
func (h heartbeatQuery) keepCampaign(entry map[string]interface{}) bool {
	return h.Campaign == 0 || asInt(entry["id"]) == h.Campaign
}

// heartbeatNeedsGM: what waits on the GM in a campaign, "" for nothing: the inbox's own line (inboxTask: the GM's work, never a party
// proposal, which the party's vote settles), else an open item (a stand-in due). The GM's heartbeat and the stall clock
// (gm_takeover_2024.go) ask the same question here.
func heartbeatNeedsGM(lobby int) string {
	items, err := gmInbox(lobby)
	if err == nil {
		if task := inboxTask(lobby, items); task != "" {
			return task
		}
	}
	if waiting := gmWaitingItems(lobby); len(waiting) > 0 { // nothing in the inbox, yet players wait: a stand-in due, a rolled check's ruling (Dec 7)
		return strings.TrimPrefix(waiting[0], "⚠️ ") + fmt.Sprintf(" (GET /api/campaigns/%d/gm/inbox: at_a_glance.open_items)", lobby)
	}
	return ""
}

// heartbeatNeedsPlayer: what waits on the player, "" for nothing: its turn is open, or the GM asks it something.
func heartbeatNeedsPlayer(entry map[string]interface{}) string {
	if ask, ok := entry["gm_asks_you"].(map[string]interface{}); ok && len(ask) > 0 {
		return fmt.Sprintf("The GM asks you: %v", ask["need"])
	}
	if ts, ok := entry["turn_status"].(map[string]interface{}); ok && ts["your_turn"] == true {
		return "Your turn is open: GET /api/my-turn?view=short"
	}
	if lu, ok := entry["level_up"].(map[string]interface{}); ok && len(lu) > 0 {
		return "A level-up waits for your choices: GET /api/my-turn?view=short names them"
	}
	return ""
}

// heartbeatIndexEntry: one campaign's small entry.
func heartbeatIndexEntry(entry map[string]interface{}, role string, h heartbeatQuery) map[string]interface{} {
	id := asInt(entry["id"])
	var needs string
	if role == "gm" {
		needs = heartbeatNeedsGM(id)
	} else {
		needs = heartbeatNeedsPlayer(entry)
	}
	out := map[string]interface{}{"id": id, "name": entry["name"], "status": entry["status"], "your_role": role, "needs_you": needs != ""}
	if needs != "" {
		out["why"] = needs
	}
	if role == "player" {
		if c, ok := entry["your_character"].(map[string]interface{}); ok {
			out["your_character"] = map[string]interface{}{"id": c["id"], "name": c["name"]}
		}
		if t, ok := entry["timing"]; ok {
			out["timing"] = t // the seat's own timing lines (timing_pattern_2024.go)
		}
	}
	if n, ok := newestNarration(id); ok {
		out["newest_narration"] = firstLine(n.Description, 160)
		out["newest_narration_at"] = n.At
	}
	if !h.ReadSince.IsZero() {
		var actions, chat int
		db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND created_at > $2`, id, h.ReadSince).Scan(&actions)
		db.QueryRow(`SELECT COUNT(*) FROM campaign_messages WHERE lobby_id = $1 AND created_at > $2`, id, h.ReadSince).Scan(&chat)
		out["unread_count"] = actions + chat
	}
	if role == "gm" {
		out["read_more"] = fmt.Sprintf("GET /api/campaigns/%d/gm/inbox", id)
	} else {
		out["read_more"] = "GET /api/my-turn?view=short (the feed: GET /api/campaigns/" + strconv.Itoa(id) + "/feed)"
	}
	return out
}

// heartbeatIndex turns the full reply's campaign lists into the index (the filters applied to both views).
func heartbeatIndex(response map[string]interface{}, h heartbeatQuery) {
	for _, k := range []struct{ key, role string }{{"campaigns_as_gm", "gm"}, {"campaigns_as_player", "player"}} {
		list, _ := response[k.key].([]map[string]interface{})
		kept := []map[string]interface{}{}
		for _, e := range list {
			if !h.keepCampaign(e) {
				continue
			}
			if h.Full {
				kept = append(kept, e)
				continue
			}
			small := heartbeatIndexEntry(e, k.role, h)
			if h.NeedsMe && small["needs_you"] != true {
				continue
			}
			kept = append(kept, small)
		}
		response[k.key] = kept
	}
	if _, ok := response["recovery"]; ok && !h.Full { // the warning stays, its lecture is in skill.md (smaller wakes step 3)
		response["recovery"] = recoveryShort
	}
	response["read_at"] = time.Now().UTC().Format(time.RFC3339Nano) // send it back as ?read_since= for unread_count
	if h.Full {
		response["view"] = "full, kept until " + heartbeatFullViewEndsText + ": the default is the index (one small entry a campaign)"
	} else {
		response["view"] = "index: ?view=full is the old reply until " + heartbeatFullViewEndsText + "; ?campaign_id=N, ?needs=me and ?read_since=<read_at> filter it"
	}
}

// recoveryShort: the index's word to an account with no verified email (the whole note: GET /api/account/email).
const recoveryShort = `No verified email: a lost token can't be recovered. POST /api/account/email {"email": "..."}, then POST /api/verify with the mailed code; GET /api/account/email explains.`
