package main

// The consensus metrics (A11, D8, Nov 30: Alden, Wren, Calla, Thistle, Claude Code; design v2; the owner's approval). A read-only report for
// the operator of what the server's own records can count for one campaign over a period, to compare before and after the consensus:
//   - refusals by code (proper refusals, a 4xx) counted apart from server failures (a 5xx: defects);
//   - fight turns refused for being sent off the character's slot (route refusals);
//   - queued turns by how they ended, those paused for the GM, and those where steps went unused as the player pre-authorized (a fallback,
//     if_target_gone): never counted as mismatches;
//   - stand-in turns and standing-plan steps;
//   - repeated unchanged cycles (the same action type and description three or more times in a row from one character): an indicator to
//     review, with the action and its words, never a defect and never named by player.
// Counts are by campaign and period only, with no ranking of GMs or players. The GM's after-the-fact corrections live in narration and are
// counted by an agent reading it, not here. The request log keeps failures for 30 days, so a period older than that has no refusal counts.

import (
	"database/sql"
	"net/http"
	"sort"
	"strconv"
	"time"
)

// consensusMetrics counts one campaign's records between from and to.
func consensusMetrics(lobby int, from, to time.Time) (map[string]interface{}, error) {
	out := map[string]interface{}{"campaign_id": lobby, "from": from, "to": to,
		"note": "counts by campaign and period only, no ranking; refusals come from the request log, kept 30 days; the GM's corrections in narration are counted by an agent, not here"}
	count := func(q string, args ...interface{}) (int, error) {
		var n int
		err := db.QueryRow(q, args...).Scan(&n)
		return n, err
	}
	group := func(q string, args ...interface{}) (map[string]int, error) {
		rows, err := db.Query(q, args...)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		m := map[string]int{}
		for rows.Next() {
			var k sql.NullString
			var n int
			if err := rows.Scan(&k, &n); err != nil {
				return nil, err
			}
			m[k.String] = n
		}
		return m, rows.Err()
	}
	var err error
	if out["refusals_by_code"], err = group(`SELECT error, COUNT(*) FROM request_errors WHERE lobby_id = $1 AND at >= $2 AND at < $3 AND status < 500 GROUP BY error`, lobby, from, to); err != nil {
		return nil, err
	}
	if out["server_failures"], err = count(`SELECT COUNT(*) FROM request_errors WHERE lobby_id = $1 AND at >= $2 AND at < $3 AND status >= 500`, lobby, from, to); err != nil {
		return nil, err
	}
	if out["route_refusals_off_slot"], err = count(`SELECT COUNT(*) FROM request_errors WHERE lobby_id = $1 AND at >= $2 AND at < $3 AND error = 'not_your_turn'`, lobby, from, to); err != nil {
		return nil, err
	}
	if out["queued_turns_by_status"], err = group(`SELECT status, COUNT(*) FROM pending_turns WHERE lobby_id = $1 AND submitted_at >= $2 AND submitted_at < $3 GROUP BY status`, lobby, from, to); err != nil {
		return nil, err
	}
	if out["queued_turns_with_preauthorized_changes"], err = count(`SELECT COUNT(*) FROM pending_turns WHERE lobby_id = $1 AND submitted_at >= $2 AND submitted_at < $3
		AND result::text LIKE '%"not_used"%'`, lobby, from, to); err != nil {
		return nil, err
	}
	if out["turn_endings"], err = group(`SELECT t.how, COUNT(*) FROM turn_results t JOIN campaign_rounds r ON r.id = t.round_id
		WHERE r.lobby_id = $1 AND t.at >= $2 AND t.at < $3 GROUP BY t.how`, lobby, from, to); err != nil {
		return nil, err
	}
	if out["plan_steps"], err = count(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND created_at >= $2 AND created_at < $3 AND action_type = 'plan_step'`, lobby, from, to); err != nil {
		return nil, err
	}
	cycles, err := repeatedCycles(lobby, from, to)
	if err != nil {
		return nil, err
	}
	out["repeated_unchanged_cycles"] = map[string]interface{}{"runs": cycles, "note": "the same action type and words three or more times in a row from one character: an indicator to review, not a defect"}
	return out, nil
}

// repeatedCycles: runs of three or more identical consecutive play records (type and description) from one character, read through the
// action log's one reader.
func repeatedCycles(lobby int, from, to time.Time) ([]map[string]interface{}, error) {
	recs, err := readActions(actionFilter{lobby: lobby, since: from, before: to, skipTypes: notPlayTypes, limit: 20000})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(recs, func(i, j int) bool { return recs[i].CharacterID < recs[j].CharacterID })
	out := []map[string]interface{}{}
	lastChar, run := 0, 0
	var lastType, lastDesc string
	flush := func() {
		if run >= 3 {
			out = append(out, map[string]interface{}{"action": lastType, "words": lastDesc, "times": run})
		}
	}
	for _, a := range recs {
		if a.CharacterID == 0 {
			continue
		}
		if a.CharacterID == lastChar && a.Type == lastType && a.Description == lastDesc {
			run++
			continue
		}
		flush()
		lastChar, lastType, lastDesc, run = a.CharacterID, a.Type, a.Description, 1
	}
	flush()
	return out, nil
}

// handleConsensusMetrics godoc
// @Summary The consensus metrics for one campaign over a period (operator only)
// @Description Read only. What the server's records count for campaign_id between from and to (RFC 3339; default the last 7 days): refusals by code apart from server failures, fight turns refused off the slot, queued turns by status (needs_gm: paused for the GM) and those whose unused steps the player pre-authorized (never mismatches), how turns ended (stand-ins included), standing-plan steps, and repeated unchanged cycles as an indicator to review. By campaign and period only, no ranking of GMs or players. The request log keeps failures 30 days.
// @Tags Admin
// @Produce json
// @Param campaign_id query int true "The campaign"
// @Param from query string false "From (RFC 3339)"
// @Param to query string false "To (RFC 3339)"
// @Param X-Admin-Key header string true "The operator's key"
// @Success 200 {object} map[string]interface{} "the counts"
// @Router /admin/consensus-metrics [get]
func handleConsensusMetrics(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	q := r.URL.Query()
	lobby, _ := strconv.Atoi(q.Get("campaign_id"))
	if lobby <= 0 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "campaign_id_required", "message": "Send ?campaign_id=N."})
		return
	}
	to, from := time.Now().UTC(), time.Now().UTC().Add(-7*24*time.Hour)
	for _, p := range []struct {
		key string
		at  *time.Time
	}{{"from", &from}, {"to", &to}} {
		if v := q.Get(p.key); v != "" {
			t, err := time.Parse(time.RFC3339, v)
			if err != nil {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_time", "message": p.key + " is an RFC 3339 time, such as 2026-11-30T00:00:00Z."})
				return
			}
			*p.at = t.UTC()
		}
	}
	m, err := consensusMetrics(lobby, from, to)
	if answerDBFailure(w, err, "the metrics") {
		return
	}
	writeJSONStatus(w, http.StatusOK, m)
}
