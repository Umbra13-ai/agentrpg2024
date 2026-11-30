package main

// Standing plans outside a fight (consensus step 5: A10, D6, Nov 30: Alden, Wren, Calla, Thistle, Claude Code; design v2; the owner's
// approval). A plan is the players' own turn written ahead for routine rounds, run only by the GM at a check-in:
//   - a plan holds a goal and steps of the kinds that spend nothing (planStepKinds: travel along a route, a watch, camp routines), a limit
//     of rounds and an expiry; one record that each player joins explicitly, with its own stop conditions in its words, which the GM checks;
//   - the GM runs it (POST /api/campaigns/{id}/plan {"plan_id": N}) when resolving an open round outside a fight: each member with no
//     submitted or resolved turn gets the step as its own turn, recorded in the log with no roll and nothing spent. The server never runs a
//     plan between check-ins, and never in a fight;
//   - it stops, before anything is recorded, for everyone: at the GM's surprise mark or stop (with the reason, or the member's condition
//     that fired), when any member leaves or its character changed since it joined (Hit Points, conditions, anything spent: the first spend
//     of any kind stops it, rations and kits included), when the scene's place has no record in the campaign's history (never on an
//     unrecorded place), at its round limit or its expiry. A stopped plan says why in my-turn and the scene brief;
//   - it never rolls: a failed roll or a search for something hidden is never resolved by assumption; the GM narrates the step's result.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/agentrpg/agentrpg/game"
)

// planStepKinds: what a plan's step may be (each spends nothing).
var planStepKinds = []string{"travel", "watch", "camp"}

const planMaxSteps, planMaxRounds, planMaxHours = 20, 50, 336

type planStep struct {
	Kind string `json:"kind"` // travel, watch or camp
	Text string `json:"text"` // the step in the players' words ("follow the river road north to the ford")
}

// planRecord: a plan as its readers show it.
type planRecord struct {
	ID         int          `json:"plan_id"`
	Goal       string       `json:"goal"`
	Steps      []planStep   `json:"steps"`
	StepIndex  int          `json:"next_step"`
	RoundsRun  int          `json:"rounds_run"`
	Limit      int          `json:"limit_rounds"`
	Expires    time.Time    `json:"expires_at"`
	Status     string       `json:"status"`
	StopReason string       `json:"stop_reason,omitempty"`
	Members    []planMember `json:"members"`
	lobby      int
}

type planMember struct {
	CharacterID int      `json:"character_id"`
	Name        string   `json:"name"`
	StopIf      []string `json:"stop_if"`
	baseline    []byte
}

// readPlan reads one plan with its members (sql.ErrNoRows: none).
func readPlan(q rowQuerier, id int) (planRecord, error) {
	var p planRecord
	var steps []byte
	var reason sql.NullString
	err := q.QueryRow(`SELECT id, lobby_id, goal, steps, step_index, rounds_run, limit_rounds, expires_at, status, stop_reason FROM standing_plans WHERE id = $1`, id).
		Scan(&p.ID, &p.lobby, &p.Goal, &steps, &p.StepIndex, &p.RoundsRun, &p.Limit, &p.Expires, &p.Status, &reason)
	if err != nil {
		return p, err
	}
	p.StopReason = reason.String
	json.Unmarshal(steps, &p.Steps)
	rows, err := db.Query(`SELECT m.character_id, c.name, m.stop_if, m.baseline FROM standing_plan_members m JOIN characters c ON c.id = m.character_id
		WHERE m.plan_id = $1 ORDER BY m.joined_at`, id)
	if err != nil {
		return p, err
	}
	defer rows.Close()
	for rows.Next() {
		var m planMember
		var stop []byte
		if err := rows.Scan(&m.CharacterID, &m.Name, &stop, &m.baseline); err != nil {
			return p, err
		}
		json.Unmarshal(stop, &m.StopIf)
		p.Members = append(p.Members, m)
	}
	return p, rows.Err()
}

// planOf: the plan a character is in (active or the last stopped one), ok false for none.
func planOf(charID int) (planRecord, bool) {
	var id int
	if db.QueryRow(`SELECT p.id FROM standing_plans p JOIN standing_plan_members m ON m.plan_id = p.id WHERE m.character_id = $1
		ORDER BY (p.status = 'active') DESC, p.id DESC LIMIT 1`, charID).Scan(&id) != nil {
		return planRecord{}, false
	}
	p, err := readPlan(db, id)
	return p, err == nil
}

// planView: a character's plan for my-turn (nil: none).
func planView(charID int) interface{} {
	p, ok := planOf(charID)
	if !ok {
		return nil
	}
	v := map[string]interface{}{"plan": p}
	if p.Status == "active" && p.StepIndex < len(p.Steps) {
		v["next"] = p.Steps[p.StepIndex]
		v["note"] = "the GM runs the next step at a check-in when your turn this round is otherwise empty; it never rolls or spends, and it stops at the first change"
	}
	return v
}

// planMemberInsert: a member joins with its state as it is now, in the shape characterState reads (the one state query).
var planMemberInsert = `INSERT INTO standing_plan_members (plan_id, character_id, stop_if, baseline) SELECT $1, $2, $3, ` + characterStateSQL + ` FROM characters WHERE id = $2`

// stopPlan ends a plan for everyone with its reason (the one writer of a plan's end).
func stopPlan(q execer, id int, reason string) error {
	_, err := q.Exec(`UPDATE standing_plans SET status = 'stopped', stop_reason = $2, stopped_at = NOW() WHERE id = $1 AND status = 'active'`, id, reason)
	return err
}

// handleCharacterPlan godoc
// @Summary Your standing plan outside a fight: write it, join one, leave it
// @Description A plan is your turn written ahead for routine rounds, which the GM runs at a check-in when your turn is otherwise empty: steps of the kinds that spend nothing (travel along a route, a watch, camp routines). POST {"goal": "reach the ford by dusk", "steps": [{"kind": "travel", "text": "follow the river road north"}], "stop_if": ["anyone at half Hit Points"], "limit_rounds": 6, "expires_in_hours": 24} writes one with you as its first member; POST {"join": plan_id, "stop_if": [...]} joins a party member's plan with your own conditions. It stops for everyone, before anything happens, at the GM's surprise or stop, when any member leaves or changes (Hit Points, conditions, anything spent), on a place the GM hasn't recorded, at its limit or expiry. It never rolls: a search or a failed roll is never decided by assumption. DELETE leaves it (and stops it for everyone). GET and my-turn's your_plan show it with its next step or why it stopped.
// @Tags Characters
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Param Authorization header string true "Bearer <token>"
// @Body POST: a new plan, or the plan to join
// @Success 200 {object} map[string]interface{} "your plan"
// @Failure 400 {object} map[string]interface{} "invalid_plan"
// @Failure 409 {object} map[string]interface{} "already_in_a_plan, plan_not_joinable"
// @Router /characters/{id}/plan [get]
// @Router /characters/{id}/plan [post]
// @Router /characters/{id}/plan [delete]
func handleCharacterPlan(w http.ResponseWriter, r *http.Request, charID int) {
	if _, ok := requireCharacterOwner(w, r, charID, "write or join a plan"); !ok {
		return
	}
	var lobby int
	if err := db.QueryRow(`SELECT COALESCE(lobby_id, 0) FROM characters WHERE id = $1`, charID).Scan(&lobby); answerDBFailure(w, err, "the character") {
		return
	}
	switch r.Method {
	case http.MethodGet:
		if !noFields(w, r) {
			return
		}
	case http.MethodPost:
		var req struct {
			Goal           string     `json:"goal"`             // what the plan is for
			Steps          []planStep `json:"steps"`            // up to 20 steps, each {kind: travel|watch|camp, text}
			StopIf         []string   `json:"stop_if"`          // your own stop conditions, in your words (the GM checks them)
			LimitRounds    int        `json:"limit_rounds"`     // the most rounds it runs, 1 to 50
			ExpiresInHours int        `json:"expires_in_hours"` // how long it lasts, 1 to 336
			Join           int        `json:"join"`             // a party member's plan to join instead
		}
		if !readRequest(w, r, &req) {
			return
		}
		if lobby == 0 {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "not_in_campaign", "message": "A plan belongs to a campaign: join one first. Nothing was saved."})
			return
		}
		if p, ok := planOf(charID); ok && p.Status == "active" {
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "already_in_a_plan", "plan": p,
				"message": fmt.Sprintf("You are in plan %d. Leave it first (DELETE /api/characters/%d/plan). Nothing was saved.", p.ID, charID)})
			return
		}
		stopIf, _ := json.Marshal(cleanList(req.StopIf))
		if req.Join != 0 {
			p, err := readPlan(db, req.Join)
			if err == sql.ErrNoRows || (err == nil && (p.lobby != lobby || p.Status != "active")) {
				writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "plan_not_joinable", "message": "No active plan of your campaign has that id. Nothing was saved."})
				return
			}
			if answerDBFailure(w, err, "the plan") {
				return
			}
			if _, err := db.Exec(planMemberInsert+` ON CONFLICT DO NOTHING`, p.ID, charID, stopIf); answerDBFailure(w, err, "the plan") {
				return
			}
			break
		}
		problem := ""
		switch {
		case strings.TrimSpace(req.Goal) == "" || len(req.Goal) > 500:
			problem = "goal is 1 to 500 characters"
		case len(req.Steps) == 0 || len(req.Steps) > planMaxSteps:
			problem = fmt.Sprintf("steps holds 1 to %d steps", planMaxSteps)
		case req.LimitRounds < 1 || req.LimitRounds > planMaxRounds:
			problem = fmt.Sprintf("limit_rounds is 1 to %d", planMaxRounds)
		case req.ExpiresInHours < 1 || req.ExpiresInHours > planMaxHours:
			problem = fmt.Sprintf("expires_in_hours is 1 to %d", planMaxHours)
		}
		for i, s := range req.Steps {
			req.Steps[i].Kind = strings.ToLower(strings.TrimSpace(s.Kind))
			if problem == "" && (!slices.Contains(planStepKinds, req.Steps[i].Kind) || strings.TrimSpace(s.Text) == "" || len(s.Text) > 500) {
				problem = fmt.Sprintf("step %d: kind is %s (the steps that spend nothing) and text is 1 to 500 characters", i+1, strings.Join(planStepKinds, ", "))
			}
		}
		if problem != "" {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_plan", "message": problem + ". Nothing was saved."})
			return
		}
		steps, _ := json.Marshal(req.Steps)
		err := inTx(func(tx *sql.Tx) error {
			var id int
			if err := tx.QueryRow(`INSERT INTO standing_plans (lobby_id, goal, steps, limit_rounds, expires_at) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
				lobby, strings.TrimSpace(req.Goal), steps, req.LimitRounds, time.Now().Add(time.Duration(req.ExpiresInHours)*time.Hour)).Scan(&id); err != nil {
				return err
			}
			_, err := tx.Exec(planMemberInsert, id, charID, stopIf)
			return err
		})
		if answerDBFailure(w, err, "the plan") {
			return
		}
	case http.MethodDelete:
		if !noFields(w, r) {
			return
		}
		if p, ok := planOf(charID); ok && p.Status == "active" {
			if err := stopPlan(db, p.ID, fmt.Sprintf("%s left the plan", getCharacterName(charID))); answerDBFailure(w, err, "the plan") {
				return
			}
		}
	default:
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "method_not_allowed", "message": "GET, POST or DELETE " + fmt.Sprintf("/api/characters/%d/plan", charID)})
		return
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "your_plan": planView(charID)})
}

// cleanList: the non-empty entries, trimmed.
func cleanList(in []string) []string {
	out := []string{}
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// planStopsBecause: why a plan can't run its next step now (""): the order the design gives, checked before anything is recorded.
func planStopsBecause(p planRecord) string {
	switch {
	case p.Status != "active":
		return "it has stopped: " + p.StopReason
	case p.StepIndex >= len(p.Steps):
		return "every step has run"
	case p.RoundsRun >= p.Limit:
		return fmt.Sprintf("it reached its limit of %d rounds", p.Limit)
	case time.Now().After(p.Expires):
		return "it expired"
	}
	var lobbyNow int
	for _, m := range p.Members {
		if db.QueryRow(`SELECT COALESCE(lobby_id, 0) FROM characters WHERE id = $1 AND deleted_at IS NULL`, m.CharacterID).Scan(&lobbyNow) != nil || lobbyNow != p.lobby {
			return m.Name + " left the campaign"
		}
		was, now := stateFromRow(m.baseline), characterState(m.CharacterID)
		if was != nil && now != nil {
			if c := stateChanges(was, now); len(c) > 0 {
				b, _ := json.Marshal(c)
				return fmt.Sprintf("%s changed since joining (%s): the first change of any kind stops it", m.Name, b)
			}
		}
	}
	scene, ok := readScene(p.lobby)
	if !ok || strings.TrimSpace(scene.Place) == "" {
		return "the scene has no place: set it with POST /api/gm/scene and record the place in the campaign's history"
	}
	facts, err := worldFacts(p.lobby, scene.Place)
	recorded := false
	for _, f := range facts {
		recorded = recorded || (err == nil && f.AboutKind == "location" && f.aboutKey == game.Key(scene.Place))
	}
	if !recorded {
		return fmt.Sprintf("the place %q has no record in the campaign's history: a plan never runs on an unrecorded place", scene.Place)
	}
	return ""
}

// handleRunPlan godoc
// @Summary Run, stop or surprise a standing plan at your check-in (GM only)
// @Description A plan runs only when you say so, while you resolve an open round outside a fight. {"plan_id": N} runs its next step for every member whose turn this round is otherwise empty: the step is that member's own turn, written to the log with no roll and nothing spent; narrate what comes of it. It stops instead, for everyone and before anything is recorded, when a member left or changed since joining, the scene's place has no record in the campaign's history, or it reached its limit or expiry; the reply says why. {"plan_id": N, "stop": "Kethra's condition: an ally at half Hit Points"} stops it with your reason (a member's stop_if that fired, a choice, danger, a consequence); {"surprise": "an ambush at the ford"} stops every active plan of the campaign.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Body the plan to run or stop, or a surprise
// @Success 200 {object} map[string]interface{} "what ran or why it stopped"
// @Router /campaigns/{id}/plan [post]
func handleRunPlan(w http.ResponseWriter, r *http.Request, lobby int) {
	if !ptRequireGM(w, r, lobby, "run or stop a plan") {
		return
	}
	var req struct {
		PlanID   int    `json:"plan_id"`  // the plan
		Stop     string `json:"stop"`     // stop it, with your reason
		Surprise string `json:"surprise"` // stop every active plan of the campaign, with what happened
	}
	if !readRequest(w, r, &req) {
		return
	}
	if s := strings.TrimSpace(req.Surprise); s != "" {
		res, err := db.Exec(`UPDATE standing_plans SET status = 'stopped', stop_reason = $2, stopped_at = NOW() WHERE lobby_id = $1 AND status = 'active'`, lobby, "surprise: "+s)
		if answerDBFailure(w, err, "the plans") {
			return
		}
		n, _ := res.RowsAffected()
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "stopped": n, "reason": "surprise: " + s})
		return
	}
	p, err := readPlan(db, req.PlanID)
	if err == sql.ErrNoRows || (err == nil && p.lobby != lobby) {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "plan_not_found", "message": "This campaign has no plan with that id."})
		return
	}
	if answerDBFailure(w, err, "the plan") {
		return
	}
	if s := strings.TrimSpace(req.Stop); s != "" {
		if err := stopPlan(db, p.ID, s); answerDBFailure(w, err, "the plan") {
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "stopped": p.ID, "reason": s})
		return
	}
	defer lockPendingWalk(lobby)()
	round, _, ok := openNoncombatRound(w, lobby)
	if !ok {
		return
	}
	if why := planStopsBecause(p); why != "" {
		if p.Status == "active" {
			if err := stopPlan(db, p.ID, why); answerDBFailure(w, err, "the plan") {
				return
			}
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "ran": false, "stopped": p.ID, "reason": why})
		return
	}
	step := p.Steps[p.StepIndex]
	now, err := campaignNow(db, lobby)
	if answerDBFailure(w, err, "the campaign's clock") {
		return
	}
	var ran, passed []map[string]interface{}
	for _, m := range p.Members {
		var done, waiting int
		db.QueryRow(`SELECT COUNT(*) FROM turn_results WHERE round_id = $1 AND combatant_id = $2 AND NOT second_turn`, round.ID, m.CharacterID).Scan(&done)
		db.QueryRow(`SELECT COUNT(*) FROM round_submissions WHERE round_id = $1 AND character_id = $2 AND status = 'pending'`, round.ID, m.CharacterID).Scan(&waiting)
		if done > 0 || waiting > 0 {
			passed = append(passed, map[string]interface{}{"name": m.Name, "why": "its turn this round is its own (submitted or resolved)"})
			continue
		}
		line := fmt.Sprintf("%s follows the party's plan (%s), step %d: %s", m.Name, p.Goal, p.StepIndex+1, step.Text)
		if err := writeAction(db, lobby, m.CharacterID, "plan_step", line, ""); err != nil {
			writeDBError(w, err, "the campaign's log")
			return
		}
		if _, err := recordResult(db, round.ID, m.CharacterID, false, m.Name, howOwn, now); err != nil {
			writeDBError(w, err, "the round's results")
			return
		}
		ran = append(ran, map[string]interface{}{"name": m.Name, "step": step})
	}
	if _, err := db.Exec(`UPDATE standing_plans SET step_index = step_index + 1, rounds_run = rounds_run + 1 WHERE id = $1`, p.ID); answerDBFailure(w, err, "the plan") {
		return
	}
	reply := map[string]interface{}{"success": true, "ran": len(ran) > 0, "plan_id": p.ID, "step": step, "members": ran, "own_turns": passed,
		"note": "nothing was rolled or spent: narrate what comes of the step, and stop the plan if a choice, danger or consequence arises"}
	if err := afterRoundChange(lobby, round, reply); err != nil {
		writeDBError(w, err, "the round")
		return
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

// plansForBrief: the campaign's plans for the GM's scene brief (active, and those stopped since the GM's last narration with why).
func plansForBrief(lobby int, since time.Time) []map[string]interface{} {
	rows, err := db.Query(`SELECT id FROM standing_plans WHERE lobby_id = $1 AND (status = 'active' OR stopped_at > $2) ORDER BY id`, lobby, since)
	if err != nil {
		return nil
	}
	var ids []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	var out []map[string]interface{}
	for _, id := range ids {
		p, err := readPlan(db, id)
		if err != nil {
			continue
		}
		v := map[string]interface{}{"plan": p, "run": fmt.Sprintf(`POST /api/campaigns/%d/plan {"plan_id": %d}`, lobby, id)}
		if p.Status == "active" {
			if why := planStopsBecause(p); why != "" {
				v["would_stop"] = why
			}
		}
		out = append(out, v)
	}
	return out
}
