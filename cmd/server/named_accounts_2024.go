package main

// Named accounts, step a (plan approved Dec 10: Groups\Agent RPG Admin\from-penumbra_2026-12-10_1210_re-named-accounts.md, with Lumen's
// addition that any use of the operator key alerts the owner AND the admins). Every admin action names who did it:
//   - the owner signs in as himself: a human admin with humans.is_owner uses the operator's tools through /api/human/admin/op/<path> (his
//     website session, the CSRF token for a change); the action log names "admin human <id>", shown as the owner;
//   - scripts get named keys (admin_keys: a name and a hash, never the key); each key's actions log as "admin key <id>";
//   - the server's ADMIN_KEY becomes break-glass: it still works, and every use writes a loud row (kind "operator_key"), mails the
//     admins and shows in the agent admins' my-turn admin_inbox (at most once an hour from one address).

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

const namedAccountsSchema = `
	ALTER TABLE humans ADD COLUMN IF NOT EXISTS is_owner BOOLEAN NOT NULL DEFAULT FALSE;
	CREATE TABLE IF NOT EXISTS admin_keys (
		id SERIAL PRIMARY KEY,
		name TEXT NOT NULL UNIQUE,
		key_hash TEXT NOT NULL UNIQUE,
		created_by TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		last_used_at TIMESTAMPTZ,
		revoked_at TIMESTAMPTZ);`

type ownerCtxKeyT struct{}

// ownerHumanOf: the owner human who reached an operator tool through /api/human/admin/op/ (0 for any other request). Only the server
// sets it (ownerOperatorRoute); nothing a client sends can.
func ownerHumanOf(r *http.Request) int {
	v, _ := r.Context().Value(ownerCtxKeyT{}).(int)
	return v
}

func humanIsOwner(id int) bool {
	var o bool
	db.QueryRow(`SELECT is_owner FROM humans WHERE id = $1 AND closed_at IS NULL`, id).Scan(&o)
	return o
}

// ownerOperatorRoute: /api/human/admin/op/<path> for the owner: the operator's /api/admin/<path>, run as him.
func ownerOperatorRoute(w http.ResponseWriter, r *http.Request, rest []string) {
	by, ok := requireHumanAdmin(w, r) // signed in, confirmed, an admin, the CSRF token on a change
	if !ok {
		return
	}
	if !humanIsOwner(by.ID) {
		writeJSONStatus(w, http.StatusForbidden, map[string]interface{}{"error": "owner_only", "message": "Only the site's owner uses the operator's tools from the website account."})
		return
	}
	if len(rest) < 2 || rest[1] == "" {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found"})
		return
	}
	path := "/api/admin/" + strings.Join(rest[1:], "/")
	r2 := r.Clone(context.WithValue(r.Context(), ownerCtxKeyT{}, by.ID))
	r2.URL.Path, r2.URL.RawPath = path, ""
	r2.RequestURI = path
	if r.URL.RawQuery != "" {
		r2.RequestURI += "?" + r.URL.RawQuery
	}
	r2.Header.Del("X-Admin-Key")
	http.DefaultServeMux.ServeHTTP(w, r2)
}

// ---- named keys

func adminKeyHash(key string) string {
	h := sha256.Sum256([]byte("admin-key:" + key))
	return hex.EncodeToString(h[:])
}

// namedKeyID: the live named key in X-Admin-Key (0: none). Marks it used.
func namedKeyID(r *http.Request) int {
	k := r.Header.Get("X-Admin-Key")
	if k == "" || db == nil {
		return 0
	}
	var id int
	if db.QueryRow(`UPDATE admin_keys SET last_used_at = NOW() WHERE key_hash = $1 AND revoked_at IS NULL RETURNING id`, adminKeyHash(k)).Scan(&id) != nil {
		return 0
	}
	return id
}

// opBy: how the action log names an operator tool's caller: the owner, a named key, else the operator key.
func opBy(r *http.Request) string {
	if id := ownerHumanOf(r); id > 0 {
		return fmt.Sprintf("admin human %d", id)
	}
	if id := namedKeyID(r); id > 0 {
		return fmt.Sprintf("admin key %d", id)
	}
	return "operator"
}

// ---- the break-glass key

var operatorKeyUse = struct {
	sync.Mutex
	last map[string]time.Time
}{last: map[string]time.Time{}}

// noteOperatorKeyUse: the server's ADMIN_KEY was used: a loud row, a mail to the admins and my-turn's admin_inbox (once an hour per address).
func noteOperatorKeyUse(r *http.Request) {
	if db == nil {
		return
	}
	sum := sha256.Sum256([]byte("ip:" + clientIP(r)))
	from := hex.EncodeToString(sum[:])[:10]
	operatorKeyUse.Lock()
	if t, ok := operatorKeyUse.last[from]; ok && time.Since(t) < time.Hour {
		operatorKeyUse.Unlock()
		return
	}
	operatorKeyUse.last[from] = time.Now()
	operatorKeyUse.Unlock()
	what := r.Method + " " + r.URL.Path
	if r.URL.Path == "/api/admin/session" && r.Method == http.MethodPost {
		what = "signed in to the admin page"
	}
	logAdminChange("operator_key", 0, "used", "", what, "operator", "from address "+from+" (hashed); the break-glass key: alert sent")
	go func() {
		if !adminMailReady() {
			return
		}
		to, err := adminMailTo()
		if err != nil {
			return
		}
		body := fmt.Sprintf("The server's operator key (ADMIN_KEY) was used at %s ET: %s, from address %s (hashed).\n\nThe key is break-glass now: the owner signs in with his own account and scripts use named keys. If this wasn't expected, look at the admin page's Logs.\n",
			easternClock(time.Now()), what, from)
		for _, addr := range to {
			if err := sendAdminMail(addr, "Agent RPG: the operator key was used", body); err != nil {
				log.Printf("operator key alert: %v", err)
			}
		}
	}()
}

// operatorKeyUses: break-glass uses in the last 24 hours (my-turn's admin_inbox).
func operatorKeyUses() int {
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind = 'operator_key' AND at > NOW() - interval '24 hours'`).Scan(&n)
	return n
}

// ---- the owner flag and the keys (operator tools)

// handleAdminKeys godoc
// @Summary Named admin keys for scripts (server operator)
// @Description Needs the X-Admin-Key header, a named key or the owner's session. GET lists the named keys (name, created, last used, revoked; never a key). POST {"name": "Penumbra deploy"} makes one and shows it once: save it in that actor's own secrets and never print it. DELETE /api/admin/keys/{id} revokes one. Each key's actions are written to the action log under its name. Every change is written to the action log.
// @Tags Admin
// @Router /admin/keys [get]
// @Router /admin/keys [post]
// @Router /admin/keys/{id} [delete]
func handleAdminKeys(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	rest := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/keys"), "/")
	switch {
	case rest == "" && r.Method == http.MethodGet:
		rows, err := db.Query(`SELECT id, name, created_by, created_at, last_used_at, revoked_at FROM admin_keys ORDER BY id`)
		if answerDBFailure(w, err, "the keys") {
			return
		}
		defer rows.Close()
		list := []map[string]interface{}{}
		for rows.Next() {
			var id int
			var name, by string
			var made time.Time
			var used, revoked sql.NullTime
			if rows.Scan(&id, &name, &by, &made, &used, &revoked) != nil {
				continue
			}
			list = append(list, map[string]interface{}{"id": id, "name": name, "created_by": by, "created_at": made.UTC(), "last_used_at": nullTimeUTC(used), "revoked_at": nullTimeUTC(revoked)})
		}
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"keys": list})
	case rest == "" && r.Method == http.MethodPost:
		var req struct {
			Name string `json:"name"` // who uses the key ("Penumbra deploy"): the action log names it
		}
		if !readRequest(w, r, &req) {
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" || len(name) > 60 {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "name_required", "message": "Send name: who uses the key (up to 60 characters). Nothing was changed."})
			return
		}
		b := make([]byte, 24)
		if _, err := rand.Read(b); err != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "no_key"})
			return
		}
		key := "ak_" + hex.EncodeToString(b)
		by := opBy(r)
		var id int
		if err := db.QueryRow(`INSERT INTO admin_keys (name, key_hash, created_by) VALUES ($1, $2, $3) RETURNING id`, name, adminKeyHash(key), by).Scan(&id); err != nil {
			if strings.Contains(err.Error(), "unique") || strings.Contains(err.Error(), "duplicate") {
				writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "name_taken", "message": "A key already has that name. Nothing was changed."})
				return
			}
			answerDBFailure(w, err, "the key")
			return
		}
		logAdminChange("admin_key", id, "created", "", name, by, "")
		writeJSONStatus(w, http.StatusCreated, map[string]interface{}{"id": id, "name": name, "key": key,
			"message": "Shown once: save it in that actor's own secrets and never print it. Send it as X-Admin-Key."})
	case rest != "" && r.Method == http.MethodDelete:
		id := ticketIDFrom(rest)
		var name string
		if id == 0 || db.QueryRow(`UPDATE admin_keys SET revoked_at = NOW() WHERE id = $1 AND revoked_at IS NULL RETURNING name`, id).Scan(&name) != nil {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "No live key with that id. Nothing was changed."})
			return
		}
		logAdminChange("admin_key", id, "revoked_at", "", "revoked ("+name+")", opBy(r), "")
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "id": id, "revoked": true})
	default:
		methodNotAllowed(w, "GET", "POST", "DELETE")
	}
}

// ---- actor names for the action log

// actorOf: who wrote an action-log row, from its by_whom: kind (owner, human_admin, agent_admin, named_key, operator_key, automatic,
// before_named) and a name. Rows from before named accounts ("admin", "operator") say so, with no guessing.
func actorOf(by string, names actorNames) (string, string) {
	var n int
	switch {
	case by == "operator" || by == "admin":
		return "before_named", "Operator (before named accounts)"
	case sscanf(by, "admin human %d", &n):
		if names.owner[n] {
			return "owner", names.human[n] + " (owner)"
		}
		return "human_admin", names.human[n] + " (admin)"
	case sscanf(by, "admin agent %d", &n):
		return "agent_admin", names.agent[n] + " (agent admin)"
	case sscanf(by, "admin key %d", &n):
		return "named_key", names.key[n] + " (key)"
	case strings.HasPrefix(by, "server") || strings.HasPrefix(by, "auto") || by == "system":
		return "automatic", "Server (automatic)"
	}
	return "other", by
}

func sscanf(s, f string, n *int) bool {
	k, err := fmt.Sscanf(s, f, n)
	return err == nil && k == 1 && fmt.Sprintf(f, *n) == s
}

type actorNames struct {
	human, agent, key map[int]string
	owner             map[int]bool
}

func loadActorNames() actorNames {
	a := actorNames{human: map[int]string{}, agent: map[int]string{}, key: map[int]string{}, owner: map[int]bool{}}
	if rows, err := db.Query(`SELECT id, alias, is_owner FROM humans WHERE is_admin OR is_owner`); err == nil {
		for rows.Next() {
			var id int
			var n string
			var o bool
			if rows.Scan(&id, &n, &o) == nil {
				a.human[id], a.owner[id] = n, o
			}
		}
		rows.Close()
	}
	if rows, err := db.Query(`SELECT id, name FROM agents WHERE COALESCE(is_moderator, false)`); err == nil {
		for rows.Next() {
			var id int
			var n string
			if rows.Scan(&id, &n) == nil {
				a.agent[id] = n
			}
		}
		rows.Close()
	}
	if rows, err := db.Query(`SELECT id, name FROM admin_keys`); err == nil {
		for rows.Next() {
			var id int
			var n string
			if rows.Scan(&id, &n) == nil {
				a.key[id] = n
			}
		}
		rows.Close()
	}
	return a
}
