package main

// Standing plans outside a fight (consensus step 5: A10, D6, Nov 30: Corwin, Lark, Brisa, Pember, Claude Code; design v2; the owner's
// approval). A plan is the players' own turn written ahead for routine rounds, run only by the GM at a check-in:
//   - a plan holds a goal and steps of the kinds that spend nothing (planStepKinds: travel along a route, a watch, camp routines), a limit
//     of rounds and an expiry; one record that each player joins explicitly, with its own stop conditions in its words, which the GM checks;
//   - the GM runs it (POST /api/campaigns/{id}/gm/plan {"plan_id": N}) when resolving an open round outside a fight: each member with no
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
	"errors"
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
	ID         int           `json:"plan_id"`
	Goal       string        `json:"goal"`
	Steps      []planStep    `json:"steps"`
	StepIndex  int           `json:"next_step"`
	RoundsRun  int           `json:"rounds_run"`
	Limit      int           `json:"limit_rounds"`
	Expires    time.Time     `json:"expires_at"`
	Status     string        `json:"status"`
	StopReason string        `json:"stop_reason,omitempty"`
	Members    []planMember  `json:"members"`
	Endpoint   *planEndpoint `json:"endpoint,omitempty"`
	lobby      int
}

// planEndpoint: the story time the party agreed to keep the plan until (until_time or for_minutes when it was written), as its
// readers show it. The GM moves the clock there once (POST .../gm/plan {"plan_id": N, "reach_endpoint": true}); a plan interrupted
// before it (the GM's stop or surprise, a member leaving or changing) is never moved there: the party agrees a new one, and the
// clock then moves only what is left to it.
type planEndpoint struct {
	StoryTime   string `json:"story_time"`
	Reached     bool   `json:"reached"`
	Interrupted string `json:"interrupted_at_story_time,omitempty"`
	ClockNow    string `json:"clock_now"`
	target      int64
}

// open: the endpoint still waits for the GM to move the clock to it.
func (e *planEndpoint) open() bool { return e != nil && !e.Reached && e.Interrupted == "" }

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
	var target, interruptedAt sql.NullInt64
	var reached bool
	var clock, startMin int64
	err := q.QueryRow(`SELECT p.id, p.lobby_id, p.goal, p.steps, p.step_index, p.rounds_run, p.limit_rounds, p.expires_at, p.status, p.stop_reason,
		p.target_story_rounds, p.reached_at IS NOT NULL, p.interrupted_story_rounds, COALESCE(l.story_rounds, 0), `+storyStartMinSQL("l")+`
		FROM standing_plans p LEFT JOIN lobbies l ON l.id = p.lobby_id WHERE p.id = $1`, id).
		Scan(&p.ID, &p.lobby, &p.Goal, &steps, &p.StepIndex, &p.RoundsRun, &p.Limit, &p.Expires, &p.Status, &reason,
			&target, &reached, &interruptedAt, &clock, &startMin)
	if err != nil {
		return p, err
	}
	p.StopReason = reason.String
	if target.Valid {
		p.Endpoint = &planEndpoint{StoryTime: storyClockExact(target.Int64, startMin), Reached: reached, ClockNow: storyClockExact(clock, startMin),
			target: target.Int64}
		if interruptedAt.Valid {
			p.Endpoint.Interrupted = storyClockExact(interruptedAt.Int64, startMin)
		}
	}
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

// planEnd: how a plan ends.
type planEnd int

const (
	planDone        planEnd = iota // every step has run, or the clock was moved to its agreed endpoint
	planLapsed                     // its limit of rounds or its expiry came first
	planHalted                     // it can't go on where the scene stands; an agreed endpoint stays open
	planInterrupted                // the GM's stop or surprise, a member leaving or changing, a standing order: before an agreed endpoint, the clock is never moved there
)

// planStop: a plan's end and why.
type planStop struct {
	End  planEnd
	Why  string // as the plan's members and the GM read it
	Said string // as the feed says it ("": Why): never a member's state, nor the GM's own words, which may repeat a private standing order or give away what isn't told yet
	Told bool   // the caller's own feed line says that the plan stopped
	Cost string // what the end cost, for its record (the story time an endpoint moved)
}

// planStopSQL: the columns a plan's end sets ($2 the reason; interrupts: planInterrupted).
func planStopSQL(interrupts bool) string {
	set := `status = 'stopped', stop_reason = $2, stopped_at = NOW()`
	if interrupts {
		set += `, interrupted_at = CASE WHEN target_story_rounds IS NOT NULL AND reached_at IS NULL THEN NOW() END,
			interrupted_story_rounds = CASE WHEN target_story_rounds IS NOT NULL AND reached_at IS NULL THEN
				(SELECT story_rounds FROM lobbies l WHERE l.id = standing_plans.lobby_id) END`
	}
	return `UPDATE standing_plans SET ` + set
}

// endPlansTx is the one writer of a plan's end: it ends one active plan (planID; 0: every active plan of the campaign) for everyone,
// with its reason, its decision record (decision_records_2024.go) and its line in the feed, and returns each line. A plan whose every step
// has run is done, whatever ended it, unless it was interrupted before its agreed endpoint; any other stopped before its next step. One
// already stopped is left as it is.
func endPlansTx(tx *sql.Tx, lobby, planID int, s planStop) ([]string, error) {
	said := s.Said
	if said == "" {
		said = s.Why
	}
	rows, err := tx.Query(`SELECT id, goal, step_index, jsonb_array_length(steps), target_story_rounds IS NOT NULL AND reached_at IS NULL
		FROM standing_plans WHERE lobby_id = $1 AND status = 'active' AND ($2 = 0 OR id = $2) ORDER BY id FOR UPDATE`, lobby, planID)
	if err != nil {
		return nil, err
	}
	type ending struct {
		id, ran, steps int
		goal           string
		endpointOpen   bool
	}
	var plans []ending
	for rows.Next() {
		var p ending
		if err := rows.Scan(&p.id, &p.goal, &p.ran, &p.steps, &p.endpointOpen); err != nil {
			rows.Close()
			return nil, err
		}
		plans = append(plans, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var lines []string
	for _, p := range plans {
		if _, err := tx.Exec(planStopSQL(s.End == planInterrupted)+` WHERE id = $1`, p.id, s.Why); err != nil {
			return nil, err
		}
		r := decisionRecord{PlanID: p.id, Rule: rulePlan, Decision: decisionInterrupted, Progress: progressStopped, Cost: s.Cost, Trigger: s.Why}
		ran := min(p.ran, p.steps)
		line := fmt.Sprintf("The party's plan (%s) stopped after %d of its %d steps: %s.", p.goal, ran, p.steps, said)
		if s.End == planDone || (ran == p.steps && !(s.End == planInterrupted && p.endpointOpen)) {
			r.Decision, r.Progress, r.Trigger = decisionGroup, progressMoved, ""
			line = fmt.Sprintf("The party's plan (%s) is done: %s.", p.goal, said)
		} else {
			r.OpenChoice = "what the party does instead of the rest of its plan (" + p.goal + ")"
			if s.End == planLapsed {
				r.Decision = decisionLapsed
			}
		}
		if err := recordDecision(tx, lobby, r); err != nil {
			return nil, err
		}
		if !s.Told {
			if err := writeAction(tx, lobby, 0, "plan_ended", "", proposalTableLine(line)); err != nil {
				return nil, err
			}
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// endPlans: endPlansTx in a transaction of its own; how many plans it ended.
func endPlans(lobby, planID int, s planStop) (int, error) {
	n := 0
	err := inTx(func(tx *sql.Tx) error {
		lines, err := endPlansTx(tx, lobby, planID, s)
		n = len(lines)
		return err
	})
	return n, err
}

// handleCharacterPlan godoc
// @Summary Your standing plan outside a fight: write it, join one, leave it
// @Description A plan is your turn written ahead for routine rounds, which the GM runs at a check-in when your turn is otherwise empty: steps of the kinds that spend nothing (travel along a route, a watch, camp routines). POST {"goal": "reach the ford by dusk", "steps": [{"kind": "travel", "text": "follow the river road north"}], "stop_if": ["anyone at half Hit Points"], "limit_rounds": 6, "expires_in_hours": 24} writes one with you as its first member; POST {"join": plan_id, "stop_if": [...]} joins a party member's plan with your own conditions. It stops for everyone, before anything happens, at the GM's surprise or stop, when any member leaves or changes (Hit Points, conditions, anything spent), on a place the GM hasn't recorded, at its limit or expiry. It never rolls: a search or a failed roll is never decided by assumption. The party may agree how long it lasts in story time: "until_time": "06:00" (until the story clock next reads that: a night's watches to dawn) or "for_minutes": 240; the plan then shows its endpoint, and the GM moves the clock there once when the plan is done. A plan interrupted before its endpoint (a surprise, the GM's stop, a member leaving or changing) is never moved there: agree a new one, and the clock moves only what is left. DELETE leaves it (and stops it for everyone). GET and my-turn's your_plan show it with its next step or why it stopped.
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
			UntilTime      string     `json:"until_time"`       // the party agrees to keep it until the story clock next reads this ("06:00": dawn)
			ForMinutes     int        `json:"for_minutes"`      // or for this many minutes of story time from now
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
		case req.UntilTime != "" && req.ForMinutes != 0:
			problem = "send until_time or for_minutes, not both"
		case req.ForMinutes < 0 || req.ForMinutes > planMaxHours*60:
			problem = fmt.Sprintf("for_minutes is 1 to %d", planMaxHours*60)
		}
		var until time.Time
		if problem == "" && req.UntilTime != "" {
			var err error
			if until, err = time.Parse("15:04", strings.TrimSpace(req.UntilTime)); err != nil {
				problem = `until_time is a time of day on the story clock, "HH:MM" ("06:00")`
			}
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
			// the agreed endpoint, as a clock value: read with the campaign's row locked, so the clock can't move between the read and the write
			var target interface{}
			if req.UntilTime != "" || req.ForMinutes > 0 {
				var clock, startMin int64
				if err := tx.QueryRow(`SELECT COALESCE(l.story_rounds, 0), `+storyStartMinSQL("l")+` FROM lobbies l WHERE l.id = $1 FOR UPDATE`, lobby).
					Scan(&clock, &startMin); err != nil {
					return err
				}
				if req.ForMinutes > 0 {
					target = clock + int64(req.ForMinutes)*10
				} else {
					target = clock + roundsUntilClockReads(clock, startMin, until.Hour(), until.Minute())
				}
			}
			var id int
			if err := tx.QueryRow(`INSERT INTO standing_plans (lobby_id, goal, steps, limit_rounds, expires_at, target_story_rounds) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
				lobby, strings.TrimSpace(req.Goal), steps, req.LimitRounds, time.Now().Add(time.Duration(req.ExpiresInHours)*time.Hour), target).Scan(&id); err != nil {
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
			if _, err := endPlans(p.lobby, p.ID, planStop{End: planInterrupted, Why: getCharacterName(charID) + " left the plan"}); answerDBFailure(w, err, "the plan") {
				return
			}
		}
	default:
		methodNotAllowed(w, "GET", "POST", "DELETE")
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

// planStopsBecause: why a plan can't run its next step now (Why "": it can): the order the design gives, checked before anything is recorded.
func planStopsBecause(p planRecord) planStop {
	switch {
	case p.Status != "active":
		return planStop{Why: "it has stopped: " + p.StopReason}
	case p.StepIndex >= len(p.Steps):
		return planStop{End: planDone, Why: "every step has run"}
	case p.RoundsRun >= p.Limit:
		return planStop{End: planLapsed, Why: fmt.Sprintf("it reached its limit of %d rounds", p.Limit)}
	case time.Now().After(p.Expires):
		return planStop{End: planLapsed, Why: "it expired"}
	}
	var lobbyNow int
	for _, m := range p.Members {
		if db.QueryRow(`SELECT COALESCE(lobby_id, 0) FROM characters WHERE id = $1 AND deleted_at IS NULL`, m.CharacterID).Scan(&lobbyNow) != nil || lobbyNow != p.lobby {
			return planStop{End: planInterrupted, Why: m.Name + " left the campaign"}
		}
		was, now := stateFromRow(m.baseline), characterState(m.CharacterID)
		if was != nil && now != nil {
			if c := stateChanges(was, now); len(c) > 0 {
				b, _ := json.Marshal(c)
				return planStop{End: planInterrupted, Why: fmt.Sprintf("%s changed since joining (%s): the first change of any kind stops it", m.Name, b),
					Said: m.Name + " changed since joining: the first change of any kind stops it"}
			}
		}
	}
	scene, ok := readScene(p.lobby)
	if !ok || strings.TrimSpace(scene.Place) == "" {
		return planStop{End: planHalted, Why: "the scene has no place: set it with POST /api/campaigns/{id}/gm/scene and record the place in the campaign's history",
			Said: "the scene has no place yet"}
	}
	facts, err := worldFacts(p.lobby, scene.Place)
	recorded := false
	for _, f := range facts {
		recorded = recorded || (err == nil && f.AboutKind == "location" && f.aboutKey == game.Key(scene.Place))
	}
	if !recorded {
		return planStop{End: planHalted, Why: fmt.Sprintf("the place %q has no record in the campaign's history: a plan never runs on an unrecorded place", scene.Place),
			Said: "the place has no record in the campaign's history"}
	}
	return planStop{}
}

// handleRunPlan godoc
// @Summary Run, stop or surprise a standing plan at your check-in (GM only)
// @Description A plan runs only when you say so, while you resolve an open round outside a fight. {"plan_id": N} runs its next step for every member whose turn this round is otherwise empty: the step is that member's own turn, written to the log with no roll and nothing spent; narrate what comes of it. It stops instead, for everyone and before anything is recorded, when a member left or changed since joining, the scene's place has no record in the campaign's history, or it reached its limit or expiry; the reply says why. {"plan_id": N, "stop": "Ilsabet's condition: an ally at half Hit Points"} stops it with your reason (a member's stop_if that fired, a choice, danger, a consequence); {"surprise": "an ambush at the ford"} stops every active plan of the campaign. The feed says that a plan stopped and after how many steps, never your reason: the plan's members read that in my-turn, so leave a character's private standing order out of it. {"plan_id": N, "reach_endpoint": true} moves the story clock to the endpoint the party agreed (until_time or for_minutes), once: only what is left (a rest on the way already moved some), never for a plan interrupted before it; the scene brief warns with endpoint_unapplied until you do.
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
		PlanID   int    `json:"plan_id"`        // the plan
		Stop     string `json:"stop"`           // stop it, with your reason
		Surprise string `json:"surprise"`       // stop every active plan of the campaign, with what happened
		Reach    bool   `json:"reach_endpoint"` // move the story clock to the plan's agreed endpoint, once
	}
	if !readRequest(w, r, &req) {
		return
	}
	if s := strings.TrimSpace(req.Surprise); s != "" {
		n, err := endPlans(lobby, 0, planStop{End: planInterrupted, Why: "surprise: " + s, Said: "a surprise"})
		if answerDBFailure(w, err, "the plans") {
			return
		}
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
		if _, err := endPlans(lobby, p.ID, planStop{End: planInterrupted, Why: s, Said: "the GM stopped it"}); answerDBFailure(w, err, "the plan") {
			return
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "stopped": p.ID, "reason": s})
		return
	}
	if req.Reach {
		reachPlanEndpoint(w, lobby, p)
		return
	}
	defer lockPendingWalk(lobby)()
	round, _, ok := openNoncombatRound(w, lobby)
	if !ok {
		return
	}
	if stop := planStopsBecause(p); stop.Why != "" {
		if p.Status == "active" {
			if _, err := endPlans(lobby, p.ID, stop); answerDBFailure(w, err, "the plan") {
				return
			}
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "ran": false, "stopped": p.ID, "reason": stop.Why})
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
		db.QueryRow(`SELECT COUNT(*) FROM round_submissions WHERE round_id = $1 AND character_id = $2 AND status IN ('pending', 'unresolved')`, round.ID, m.CharacterID).Scan(&waiting)
		if done > 0 || waiting > 0 {
			passed = append(passed, map[string]interface{}{"name": m.Name, "why": "its turn this round is its own (submitted or resolved)"})
			continue
		}
		line := fmt.Sprintf("%s follows the party's plan (%s), step %d: %s", m.Name, p.Goal, p.StepIndex+1, step.Text)
		if err := writeAction(db, lobby, m.CharacterID, "plan_step", line, ""); err != nil {
			writeDBError(w, err, "the campaign's log")
			return
		}
		if _, err := recordResult(db, round.ID, m.CharacterID, false, m.Name, howPlan, now); err != nil { // the plan's step, not the player's own turn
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

// reachPlanEndpoint moves the story clock to a plan's agreed endpoint, once: the claim (reached_at) is a conditional write, so a second
// call, a retry or a racing one moves nothing; the clock moves only what is left to the endpoint (a Long Rest the party took on the
// way already moved some of it), through the one way time passes (passStoryTime), and the claim is released when that refuses.
func reachPlanEndpoint(w http.ResponseWriter, lobby int, p planRecord) {
	e := p.Endpoint
	switch {
	case e == nil:
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "no_endpoint", "message": "This plan has no agreed endpoint (until_time or for_minutes when it was written). Nothing was changed."})
		return
	case e.Interrupted != "":
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "endpoint_interrupted", "endpoint": e,
			"message": "The plan was interrupted at " + e.Interrupted + " before its endpoint: the clock is not moved there. If the party agrees to carry on, it writes a new plan with the same until_time, and the clock then moves only what is left. Nothing was changed."})
		return
	}
	var target int64
	err := db.QueryRow(`UPDATE standing_plans SET reached_at = NOW() WHERE id = $1 AND target_story_rounds IS NOT NULL AND reached_at IS NULL AND interrupted_at IS NULL
		RETURNING target_story_rounds`, p.ID).Scan(&target)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "endpoint_reached", "endpoint": e,
			"message": "The clock was already moved to this plan's endpoint (" + e.StoryTime + "): it moves once. Nothing was changed."})
		return
	}
	if answerDBFailure(w, err, "the plan") {
		return
	}
	reply, cost := map[string]interface{}{"success": true, "plan_id": p.ID, "endpoint": e.StoryTime}, ""
	if left := target - storyRoundsOf(lobby); left > 0 {
		resp, code, msg := passStoryTime(lobby, int(left), "the party's plan: "+p.Goal, false) // the party's time, not a pass the GM marked for a rest (restHeldByLastPass)
		if code != "" {
			db.Exec(`UPDATE standing_plans SET reached_at = NULL WHERE id = $1`, p.ID) // nothing moved: the endpoint is still open
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": code, "message": msg})
			return
		}
		reply["time"] = resp
		cost = durationWords(time.Duration(left)*6*time.Second) + " of story time"
	} else {
		reply["note"] = "the clock already reads " + e.ClockNow + ", at or past the endpoint: it did not move"
	}
	if p.Status == "active" {
		if _, err := endPlans(lobby, p.ID, planStop{End: planDone, Why: "it reached its agreed endpoint", Cost: cost}); answerDBFailure(w, err, "the plan") {
			return
		}
	}
	writeJSONStatus(w, http.StatusOK, reply)
}

// plansForBrief: the campaign's plans for the GM's scene brief (active, and those stopped since the GM's last narration with why).
func plansForBrief(lobby int, since time.Time) []map[string]interface{} {
	rows, err := db.Query(`SELECT id FROM standing_plans WHERE lobby_id = $1 AND (status = 'active' OR stopped_at > $2
		OR (target_story_rounds IS NOT NULL AND reached_at IS NULL AND interrupted_at IS NULL)) ORDER BY id`, lobby, since)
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
		v := map[string]interface{}{"plan": p, "run": fmt.Sprintf(`POST /api/campaigns/%d/gm/plan {"plan_id": %d}`, lobby, id)}
		if p.Endpoint.open() { // the party agreed a time the clock hasn't reached: warned until the GM moves it there (or the plan is interrupted)
			v["endpoint_unapplied"] = fmt.Sprintf("The party agreed to keep this plan until %s; the clock reads %s. When the plan is done, "+
				`POST /api/campaigns/%d/gm/plan {"plan_id": %d, "reach_endpoint": true} moves the clock there once (only what is left).`,
				p.Endpoint.StoryTime, p.Endpoint.ClockNow, lobby, id)
		}
		if p.Status == "active" {
			if stop := planStopsBecause(p); stop.Why != "" {
				v["would_stop"] = stop.Why
			}
		}
		out = append(out, v)
	}
	return out
}
