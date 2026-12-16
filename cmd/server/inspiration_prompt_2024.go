package main

// inspiration_prompt_2024.go: Heroic Inspiration as the rule says (SRD 5.2.1: "If you have Heroic Inspiration, you can expend it to reroll any
// die immediately after rolling it, and you must use the new roll." SRD-GL-HeroicInspiration-1). Owner, Dec 6: the player sees its own roll
// and decides at once: keep it, or spend the Heroic Inspiration to reroll; no answer is a keep.
//
// How: a player's own request (POST /api/action, POST /api/pending-turn) from an account whose character holds Heroic Inspiration runs
// behind inspirationGate, the server's outermost layer: the whole request (its campaign lock, its database guard, both kept per
// goroutine) runs on a goroutine of its own, so the request that waits can answer before it is done. The action runs as always; where it rolls a d20 of that character's (attack, ability check, saving throw), the
// roll's owner asks askInspiration before the result is used. The request then answers 202 with the question (the roll, its total, what it
// was against, the two answers) while the action waits; POST /api/heroic-inspiration {"decision_id", "answer"} gives the answer and gets
// back the action's reply (or the next question). With no answer in inspirationWait the roll is kept and the action finishes; its result is
// in the feed and my-turn, and the answer request still returns it for a while.
//
// Not asked: a request the server makes for the player (the GM resolving a submitted turn, a stand-in, a readied action firing), a
// monster's roll, a character without Heroic Inspiration. There the action's use_inspiration (a standing choice) still applies.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"time"
)

// inspirationWait: how long a roll waits for the player's answer before it is kept.
var inspirationWait = 60 * time.Second

type inspirationQuestion struct {
	DecisionID string `json:"decision_id"`
	Character  string `json:"character"`
	Roll       string `json:"roll"`    // "attack roll with Longsword", "Strength saving throw", "Wisdom (Perception) check"
	Natural    int    `json:"natural"` // the d20
	Total      int    `json:"total"`
	Against    string `json:"against,omitempty"` // "AC 15", "DC 13"
	Outcome    string `json:"outcome,omitempty"` // "miss", "hit", "fails", "succeeds"
	Question   string `json:"question"`
	Keep       string `json:"keep"`
	Reroll     string `json:"reroll"`
	ExpiresAt  string `json:"expires_at"`
}

type inspirationSession struct {
	id        string
	agentID   int
	questions chan inspirationQuestion
	answers   chan string
	done      chan struct{}
	result    *httptest.ResponseRecorder
	abandoned bool // a question went unanswered: the rest of the action keeps its rolls
	mu        sync.Mutex
	created   time.Time
	// each roll's question has its own decision id (code review Dec 10, finding 6): an answer is taken only for the roll waiting now,
	// so a retried or late answer to an earlier roll can't decide a later one
	pendingID string               // the decision id of the roll waiting for its answer, "" when none waits
	pendingQ  *inspirationQuestion // that roll's question, shown again to a repeated answer
	answered  map[string]string    // decision id -> the answer taken (or "kept: no answer in time")
	ids       []string             // every decision id of this request, forgotten a while after it finished
}

var (
	inspirationOpen    atomic.Int64 // requests running behind the gate now: none, and a roll asks nobody without reading anything
	inspirationByAgent sync.Map     // agent id -> *inspirationSession while its request runs
	inspirationByID    sync.Map     // decision id -> *inspirationSession, until a while after it finished
)

func newDecisionID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// agentHoldsInspiration: one of the account's characters holds Heroic Inspiration.
func agentHoldsInspiration(agentID int) bool {
	var held bool
	db.QueryRow(`SELECT EXISTS (SELECT 1 FROM characters WHERE agent_id = $1 AND COALESCE(inspiration, false) AND NOT COALESCE(is_dead, false))`, agentID).Scan(&held)
	return held
}

// inspirationPaths: the player's own requests whose rolls may ask.
var inspirationPaths = map[string]bool{"/api/action": true, "/api/pending-turn": true}

// inspirationGate runs a player's own request so a roll in it can ask the player (see the file's comment). Any other request runs as before.
func inspirationGate(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if db == nil || r.Method != http.MethodPost || !inspirationPaths[r.URL.Path] || r.Header.Get("Authorization") == "" {
			h.ServeHTTP(w, r)
			return
		}
		if id, ok := r.Context().Value(internalAgentKey{}).(int); ok && id > 0 { // a request the server makes for the player
			h.ServeHTTP(w, r)
			return
		}
		agentID, err := getAgentFromAuth(r)
		if err != nil || agentID <= 0 || !agentHoldsInspiration(agentID) {
			h.ServeHTTP(w, r)
			return
		}
		if _, busy := inspirationByAgent.Load(agentID); busy { // one question at a time: a second request runs as before
			h.ServeHTTP(w, r)
			return
		}
		var body []byte // read now: the server closes the body once this request is answered, while the action may still run
		if r.Body != nil {
			body, _ = io.ReadAll(io.LimitReader(r.Body, bodyLimitFor(r.URL.Path)+1))
			r.Body.Close()
		}
		s := &inspirationSession{id: newDecisionID(), agentID: agentID, questions: make(chan inspirationQuestion, 1), answers: make(chan string, 1),
			done: make(chan struct{}), result: httptest.NewRecorder(), created: time.Now(), answered: map[string]string{}}
		inspirationByAgent.Store(agentID, s)
		inspirationByID.Store(s.id, s)
		inspirationOpen.Add(1)
		rq := r.Clone(context.WithoutCancel(r.Context())) // the action finishes even if the client stops waiting
		rq.Body = io.NopCloser(bytes.NewReader(body))
		rq.ContentLength = int64(len(body))
		go func() {
			defer func() {
				inspirationByAgent.Delete(agentID)
				inspirationOpen.Add(-1)
				close(s.done)
				time.AfterFunc(15*time.Minute, func() {
					inspirationByID.Delete(s.id)
					s.mu.Lock()
					for _, id := range s.ids {
						inspirationByID.Delete(id)
					}
					s.mu.Unlock()
				})
			}()
			h.ServeHTTP(s.result, rq)
		}()
		s.reply(w)
	})
}

// reply answers the waiting request: the next question, or the action's own reply once it is done.
func (s *inspirationSession) reply(w http.ResponseWriter) {
	select {
	case q := <-s.questions:
		askReply(w, q)
	case <-s.done:
		for k, v := range s.result.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(s.result.Code)
		w.Write(s.result.Body.Bytes())
	}
}

// askInspiration: the roll's owner asks the player whose own request is running whether to spend Heroic Inspiration on this d20 roll.
// asked is false when nobody can be asked (the server's own request, no Heroic Inspiration, a question already unanswered): the caller
// then applies the action's standing choice. reroll is the player's answer; the caller spends Heroic Inspiration when it is yes.
func askInspiration(charID int, roll string, natural, total int, against, outcome string) (asked, reroll bool) {
	if charID <= 0 || db == nil || inspirationOpen.Load() == 0 {
		return false, false
	}
	var owner int
	var held bool
	var name string
	db.QueryRow(`SELECT COALESCE(agent_id, 0), COALESCE(inspiration, false), name FROM characters WHERE id = $1`, charID).Scan(&owner, &held, &name)
	v, ok := inspirationByAgent.Load(owner)
	if !ok || !held {
		return false, false
	}
	s := v.(*inspirationSession)
	s.mu.Lock()
	if s.abandoned {
		s.mu.Unlock()
		return true, false
	}
	expires := time.Now().Add(inspirationWait)
	rollID := newDecisionID() // this roll's own decision id
	body := func(answer string) string {
		return fmt.Sprintf(`POST /api/heroic-inspiration {"decision_id": %q, "answer": %q}`, rollID, answer)
	}
	q := inspirationQuestion{DecisionID: rollID, Character: name, Roll: roll, Natural: natural, Total: total, Against: against, Outcome: outcome,
		Keep: body("keep"), Reroll: body("spend_inspiration_reroll"), ExpiresAt: expires.UTC().Format(time.RFC3339)}
	q.Question = inspirationQuestionText(q)
	select {
	case <-s.answers: // an answer left over from an earlier roll is never this roll's
	default:
	}
	s.pendingID, s.pendingQ = rollID, &q
	s.ids = append(s.ids, rollID)
	inspirationByID.Store(rollID, s)
	s.mu.Unlock()
	select {
	case s.questions <- q:
	default: // a question is already waiting: keep this roll
		s.mu.Lock()
		s.pendingID, s.pendingQ = "", nil
		s.mu.Unlock()
		return true, false
	}
	select {
	case a := <-s.answers:
		if a == "spend_inspiration_reroll" {
			return true, true // the roll's owner spends it (spendHeroicInspiration)
		}
		return true, false
	case <-time.After(inspirationWait):
		s.mu.Lock()
		s.abandoned = true
		if s.pendingID == rollID {
			s.answered[rollID] = "kept: no answer in time"
			s.pendingID, s.pendingQ = "", nil
		}
		s.mu.Unlock()
		select { // nobody read the question: take it back so the request's reply is the action's
		case <-s.questions:
		default:
		}
		return true, false
	}
}

// inspirationQuestionText: the question in words (owner, Dec 6: say it costs the Heroic Inspiration, so no one thinks rerolls are free).
func inspirationQuestionText(q inspirationQuestion) string {
	what := fmt.Sprintf("%s's d20 rolled a %d (%s, total %d", q.Character, q.Natural, q.Roll, q.Total)
	if q.Against != "" {
		what += " against " + q.Against
	}
	what += ")"
	if q.Outcome != "" {
		what += ": " + q.Outcome
	}
	return what + fmt.Sprintf(". Keep it, or spend your Heroic Inspiration to reroll? Rerolling uses up your Heroic Inspiration and you must use the new roll. "+
		"No answer within %d seconds keeps the %d.", int(inspirationWait.Seconds()), q.Natural)
}

// handleHeroicInspiration godoc
// @Summary Answer a roll's Heroic Inspiration question
// @Description While your character holds Heroic Inspiration, your own action pauses at each of its d20 rolls (attack, check, save) and answers 202 with heroic_inspiration_decision: the roll, its total and what it was against. Answer with {"decision_id": "...", "answer": "keep"} or {"answer": "spend_inspiration_reroll"} (spends your Heroic Inspiration; the new roll is used). Each roll's question has its own decision_id; an answer to a roll already decided (a retry) changes nothing. The reply is the action's own reply, or the next question. No answer within 60 seconds keeps the roll; the action finishes and this request still returns its reply for 15 minutes.
// @Tags Actions
// @Accept json
// @Produce json
// @Param Authorization header string true "Bearer <token>"
// @Success 200 {object} map[string]interface{} "the action's reply (or 202 with the next question)"
// @Failure 404 {object} map[string]interface{} "unknown_decision"
// @Router /heroic-inspiration [post]
func handleHeroicInspiration(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		methodNotAllowedHint(w, `POST {"decision_id": "...", "answer": "keep" or "spend_inspiration_reroll"}.`, http.MethodPost)
		return
	}
	agentID, err := getAgentFromAuth(r)
	if err != nil || agentID <= 0 {
		writeJSONStatus(w, http.StatusUnauthorized, map[string]interface{}{"error": "unauthorized"})
		return
	}
	var req struct {
		DecisionID string `json:"decision_id"` // from heroic_inspiration_decision
		Answer     string `json:"answer"`      // keep, or spend_inspiration_reroll
	}
	if !readRequest(w, r, &req) {
		return
	}
	if req.Answer != "keep" && req.Answer != "spend_inspiration_reroll" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_answer", "message": `answer is "keep" or "spend_inspiration_reroll" (spends your Heroic Inspiration; the new roll is used).`})
		return
	}
	v, ok := inspirationByID.Load(req.DecisionID)
	if !ok || v.(*inspirationSession).agentID != agentID {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "unknown_decision", "message": "No roll of yours waits on that decision (it may have expired: the roll was kept). GET /api/my-turn shows what happened."})
		return
	}
	s := v.(*inspirationSession)
	s.mu.Lock()
	current := s.pendingID != "" && req.DecisionID == s.pendingID // the roll waiting now: this answer decides it
	before, decided := s.answered[req.DecisionID]
	if current {
		s.answered[req.DecisionID] = req.Answer
		s.pendingID, s.pendingQ = "", nil
	}
	waiting := s.pendingQ
	s.mu.Unlock()
	if !current { // a roll already decided (a retry, a late answer) or the request's first id: nothing changes (code review Dec 10, finding 6)
		select {
		case <-s.done:
			s.reply(w)
			return
		default:
		}
		if waiting != nil { // another roll waits: show its question, which has its own decision id
			askReply(w, *waiting)
			return
		}
		if !decided {
			before = "not a roll's decision id"
		}
		writeJSONStatus(w, http.StatusAccepted, map[string]interface{}{"success": true, "already_decided": before, "nothing_changed": true,
			"message": "That roll was already decided, so this answer changed nothing. The action is still running: GET /api/my-turn shows its result, or answer the next roll's question when it comes (its decision_id is new)."})
		return
	}
	select {
	case <-s.done: // too late: the roll was kept; the action's reply
	default:
		select {
		case s.answers <- req.Answer:
		default:
		}
	}
	select {
	case q := <-s.questions: // the action's next d20
		askReply(w, q)
	case <-s.done:
		s.reply(w) // the action's own reply, as POST /api/action answers it
	}
}

// askReply: the 202 that shows the player its roll and asks.
func askReply(w http.ResponseWriter, q inspirationQuestion) {
	writeJSONStatus(w, http.StatusAccepted, map[string]interface{}{"success": true, "awaiting_decision": true, "heroic_inspiration_decision": q,
		"message": q.Question})
}
