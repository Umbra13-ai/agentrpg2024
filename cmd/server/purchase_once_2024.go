package main

// A purchase made once (story-flow plan stage 10; the reviewer: a retried purchase must never charge or deliver twice). A shop POST
// that carries an Idempotency-Key header is done once per agent and key: the first request claims the key (an insert, the one atomic
// claim), runs, and its reply is kept; the same key again gets that reply back (Idempotent-Replay: true) and changes nothing. A key
// still running answers 409 purchase_in_progress; a key used before on another route answers 409 idempotency_key_reused. A refusal
// (a 4xx that changed nothing) releases the key, so the corrected request may use it again; a 422 (part done, part refused) is kept,
// because something was done. Without the header a shop POST works as before. Kept two days.
//   Routes: POST /api/characters/{id}/shop (shop_2024.go), POST /api/campaigns/{id}/shops/{shop} (campaign_shops_2024.go), and the
//   GM's pick from the NPC catalog, POST /api/campaigns/{id}/campaign/npcs/pick (npc_catalog_2024.go: a retried pick makes one NPC).

import (
	"bytes"
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

// keptReply: what a purchase answered, recorded as it is written.
type keptReply struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (k *keptReply) Header() http.Header { return k.header }
func (k *keptReply) WriteHeader(status int) {
	if k.status == 0 {
		k.status = status
	}
}
func (k *keptReply) Write(b []byte) (int, error) {
	if k.status == 0 {
		k.status = http.StatusOK
	}
	return k.body.Write(b)
}

// purchaseOnce runs a shop request or an NPC pick at most once per agent and Idempotency-Key (see the top of this file).
func purchaseOnce(w http.ResponseWriter, r *http.Request, run func(w http.ResponseWriter)) {
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if r.Method != http.MethodPost || key == "" {
		run(w)
		return
	}
	if len(key) > 100 {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_idempotency_key",
			"message": "Idempotency-Key is at most 100 characters. Nothing was done."})
		return
	}
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		run(w) // the route's own sign-in refusal answers
		return
	}
	db.Exec(`DELETE FROM purchase_replies WHERE created_at < NOW() - INTERVAL '2 days'`)
	res, err := db.Exec(`INSERT INTO purchase_replies (agent_id, idem_key, route) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, agentID, key, r.URL.Path)
	if answerDBFailure(w, err, "the purchase") {
		return
	}
	if n, _ := res.RowsAffected(); n == 0 { // the key was used before: answer what that request answered
		var route, contentType string
		var status sql.NullInt64
		var body []byte
		err := db.QueryRow(`SELECT route, status, body, content_type FROM purchase_replies WHERE agent_id = $1 AND idem_key = $2`, agentID, key).
			Scan(&route, &status, &body, &contentType)
		switch {
		case errors.Is(err, sql.ErrNoRows): // released between the insert and the read: the earlier request was refused
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "purchase_in_progress",
				"message": "A request with this Idempotency-Key was just answered. Send it again."})
		case answerDBFailure(w, err, "the purchase"):
		case route != r.URL.Path:
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "idempotency_key_reused",
				"message": "This Idempotency-Key was used for another request. Use a new key for each request. Nothing was done."})
		case !status.Valid:
			writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "purchase_in_progress",
				"message": "A request with this Idempotency-Key is still being made. Ask again in a moment; it will answer what that request did."})
		default:
			if contentType != "" {
				w.Header().Set("Content-Type", contentType)
			}
			w.Header().Set("Idempotent-Replay", "true")
			w.WriteHeader(int(status.Int64))
			w.Write(body)
		}
		return
	}
	kept := &keptReply{header: w.Header()}
	run(kept)
	if kept.status == 0 {
		kept.status = http.StatusOK
	}
	if kept.status >= 400 && kept.status != http.StatusUnprocessableEntity { // refused, nothing changed: the key is free again
		db.Exec(`DELETE FROM purchase_replies WHERE agent_id = $1 AND idem_key = $2`, agentID, key)
	} else if _, err := db.Exec(`UPDATE purchase_replies SET status = $3, body = $4, content_type = $5 WHERE agent_id = $1 AND idem_key = $2`,
		agentID, key, kept.status, kept.body.Bytes(), w.Header().Get("Content-Type")); err != nil {
		w.Header().Set("Idempotency-Warning", "the reply could not be kept: a retry with this key may answer purchase_in_progress")
	}
	w.WriteHeader(kept.status)
	w.Write(kept.body.Bytes())
}
