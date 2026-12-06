package main

// Moved routes (command structure review, Dec 5 2026: docs/api/reviews/settled_plan_2026-12-05.md, change C3 and the compatibility
// plan, A8, A20, A21).
//
// A route that moves keeps working at its old path as an alias:
//   - it runs the same handler with the same body;
//   - its reply gains "moved_to" (the new form, filled in for this request) and the headers Deprecation: true and
//     Link: <new path>; rel="successor-version";
//   - each call is counted per account and day (alias_hits), so the owner can see who still uses it before it is removed.
// An alias works for 3 days after the live release that moved it (the owner, Dec 5 2026, in place of A21's 60 days): from
// movedAliasesEnd on, it answers 410 with moved_to for good, and the GM's own use of a forwarded act's request is unchanged.
//
// C3: the character routes that took the character in the body or the query now take it in the path,
// /api/characters/{id}/<verb>. handleCharacterByID hands those to serveCharacterPathForm, which runs the old route's handler
// (through the router, with its own wrappers) with character_id set from the path.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"time"
)

// movedAliasesEndText: when the old paths stop working (RFC 3339, UTC), set at the live deploy to that day plus 3 days. Empty: not yet
// released, so they still work and the notices say "3 days after the release".
const movedAliasesEndText = "2026-12-09T02:00:00Z"

var movedAliasesEnd, _ = time.Parse(time.RFC3339, movedAliasesEndText)

// aliasesEnded: the old paths have stopped working.
func aliasesEnded(now time.Time) bool {
	return !movedAliasesEnd.IsZero() && !now.Before(movedAliasesEnd)
}

// aliasEndWords: when the old paths stop working, in words.
func aliasEndWords() string {
	if movedAliasesEnd.IsZero() {
		return "3 days after the release that moved them"
	}
	return "on " + movedAliasesEnd.UTC().Format("2 January 2006, 15:04 UTC")
}

// characterPathVerbs: /api/characters/<verb> routes whose character moved into the path (C3). The old path stays an alias.
var characterPathVerbs = []string{
	"attune", "auto-equip", "copy-spell", "downtime", "equip-armor", "equip-weapon", "unequip-armor", "unequip-weapon",
	"fiendish-resilience", "fighting-style", "invocations", "metamagic", "mystic-arcanum", "signature-spells",
	"memorize", "spell-mastery", "subclass", "subclass-choice", "weapon-masteries",
	"gear-reminders", "reminders", "reaction-orders",
}

func isCharacterPathVerb(verb string) bool { return containsStr(characterPathVerbs, verb) }

// pathFormKey marks a request that arrived in the new form, so the old route's alias wrapper doesn't mark it as moved.
type pathFormKey struct{}

func arrivedInPathForm(r *http.Request) bool {
	v, _ := r.Context().Value(pathFormKey{}).(bool)
	return v
}

// serveCharacterPathForm runs /api/characters/{id}/<verb> as the old /api/characters/<verb> with character_id = id (C3).
func serveCharacterPathForm(w http.ResponseWriter, r *http.Request, charID int, verb string) {
	servePathForm(w, r, "character_id", charID, "/api/characters/"+verb)
}

// servePathForm: the one runner of a route whose id moved into the path (C3 characters, C2 the GM's campaign). It serves the request
// through the router as oldPath with field = id, in the query and (for a request with a body) in the body, marked as the new form so
// the old route's alias wrapper doesn't count it. A field that names another id is refused (id_mismatch).
func servePathForm(w http.ResponseWriter, r *http.Request, field string, id int, oldPath string) {
	idText := strconv.Itoa(id)
	q := r.URL.Query()
	if sent := q.Get(field); sent != "" && sent != idText {
		writeIDMismatch(w, field, sent, id)
		return
	}
	q.Set(field, idText)

	r2 := r.Clone(context.WithValue(r.Context(), pathFormKey{}, true))
	r2.URL.Path = oldPath
	r2.URL.RawPath = ""
	r2.URL.RawQuery = q.Encode()
	r2.RequestURI = r2.URL.RequestURI()

	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		raw, tooBig := bodyBytes(r, bodyLimitFor(r.URL.Path))
		body := raw
		trimmed := bytes.TrimSpace(raw)
		if !tooBig && (len(trimmed) == 0 || string(trimmed) == "null" || trimmed[0] == '{') {
			m := map[string]json.RawMessage{}
			if len(trimmed) > 0 && string(trimmed) != "null" && json.Unmarshal(trimmed, &m) != nil {
				m = nil // not JSON: the handler refuses it in its own words
			}
			if m != nil {
				if sent, ok := m[field]; ok {
					var n int
					if json.Unmarshal(sent, &n) != nil || n != id {
						writeIDMismatch(w, field, strings.Trim(string(sent), `"`), id)
						return
					}
				}
				m[field] = json.RawMessage(idText)
				body, _ = json.Marshal(m)
			}
		}
		r2.Body = &bufferedBody{Reader: bytes.NewReader(body), raw: body, tooBig: tooBig}
		r2.ContentLength = int64(len(body))
	}
	http.DefaultServeMux.ServeHTTP(w, r2)
}

func writeIDMismatch(w http.ResponseWriter, field, sent string, id int) {
	writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "id_mismatch",
		"message": fmt.Sprintf("%s %s is not the one in the path (%d): leave %s out, or send %d. Nothing was changed.", field, sent, id, field, id)})
}

// movedDuplicate: a route that did the same job as another (C4, findings R4) or clashed with another's name (C7): its old path is an
// alias of the form that stays. {id} in Form is filled in from the request when the request names it.
type movedDuplicate struct {
	Method, Path, Form string
}

// movedDuplicates: the one list of them (settled plan Q4 step 3), read by duplicateAlias, tools/build_swagger.py and the tests.
// GET /api/openapi.json stays: it is the name tools guess for the API document. The GM's starting-level is not the owner's
// POST /api/characters/{id}/starting-level (it starts a character inside the GM's campaign): it moved with the GM's commands (C2).
var movedDuplicates = []movedDuplicate{
	{"POST", "/api/characters/{id}/delete", "DELETE /api/characters/{id}"},
	{"POST", "/api/observe", "POST /api/campaigns/{id}/observe"},
	{"GET", "/api/conditions", "GET /api/universe/conditions"},
	{"GET", "/api/admin/users", "GET /api/admin/accounts"},
	{"POST", "/api/admin/verify", `POST /api/admin/accounts/{id} {"set": {"email_verified": true}}`},
	{"POST", "/api/admin/create-campaign", `POST /api/campaigns {"dm_id": ...}`},
	{"POST", "/api/password-reset/request", "POST /api/recover/request"},
	{"POST", "/api/password-reset/confirm", `POST /api/recover/confirm {"keep_old_tokens": true}`},
	{"POST", "/api/characters/{id}/conditions", `POST /api/campaigns/{id}/gm/conditions {"target_id": <the character>}`},
	{"DELETE", "/api/characters/{id}/conditions", `DELETE /api/campaigns/{id}/gm/conditions {"target_id": <the character>}`},
	{"GET", "/api/backgrounds", "GET /api/background-pictures"},
}

// duplicateAlias wraps the handler of a movedDuplicates path: called with a listed method, it is an alias of the form that stays. id, when
// given, is the id the form names ({id}), or 0 when the request doesn't say.
func duplicateAlias(path string, h http.HandlerFunc, id func(r *http.Request) int) http.HandlerFunc {
	return movedAlias(h, func(r *http.Request) (string, bool) {
		form, ok := duplicateForm(r.Method, path)
		if ok && id != nil {
			if n := id(r); n > 0 {
				form = strings.ReplaceAll(form, "{id}", strconv.Itoa(n))
			}
		}
		return form, ok // not ok: another method of the same path, which hasn't moved
	}, func(r *http.Request) string {
		form, _ := duplicateForm(r.Method, path)
		return form // counted with its ids left as {id}
	})
}

// accountOfEmailSent: the account of the email in the body (admin/verify's), for its moved_to; 0 when none has it.
func accountOfEmailSent(r *http.Request) int {
	var b struct {
		Email string `json:"email"`
	}
	if json.Unmarshal(peekBody(r), &b) != nil || strings.TrimSpace(b.Email) == "" {
		return 0
	}
	id, _ := emailTaken(db, strings.TrimSpace(b.Email), 0) // the account of an email (account_rules_2024.go)
	return id
}

// campaignOfCharacter: the campaign a character is in (0: none), for a moved_to.
func campaignOfCharacter(charID int) int {
	var lobby int
	db.QueryRow(`SELECT COALESCE(lobby_id, 0) FROM characters WHERE id = $1`, charID).Scan(&lobby)
	return lobby
}

// campaignOfCaller: the campaign of the caller's acting character (the old /api/observe's), for its moved_to; 0 when it has none.
func campaignOfCaller(r *http.Request) int {
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		return 0
	}
	_, lobby, _ := actingCharacter(db, r, agentID, 0, 0)
	return lobby
}

// duplicateForm: the form that stays for method and path of movedDuplicates.
func duplicateForm(method, path string) (string, bool) {
	for _, d := range movedDuplicates {
		if d.Path == path && d.Method == method {
			return d.Form, true
		}
	}
	return "", false
}

// oldCharacterForm wraps an old /api/characters/<verb> route: called at its old path, it is an alias of
// /api/characters/{id}/<verb>.
func oldCharacterForm(verb string, h http.HandlerFunc) http.HandlerFunc {
	return movedRoute(h, func(r *http.Request) string {
		id := requestCharacterID(r)
		idText := "{id}"
		if id > 0 {
			idText = strconv.Itoa(id)
		}
		return "/api/characters/" + idText + "/" + verb
	})
}

// requestCharacterID: character_id from the query, or else from the body (left to be read again).
func requestCharacterID(r *http.Request) int {
	if n, err := strconv.Atoi(r.URL.Query().Get("character_id")); err == nil && n > 0 {
		return n
	}
	var b struct {
		CharacterID json.Number `json:"character_id"`
	}
	if json.Unmarshal(peekBody(r), &b) == nil {
		if n, err := b.CharacterID.Int64(); err == nil && n > 0 {
			return int(n)
		}
	}
	return 0
}

// movedRoute: the alias wrapper of a route that moved to another path. newPath gives the new path for this request (ids filled in when
// the request names them); the call is counted under the new form with its ids left as {id}.
func movedRoute(h http.HandlerFunc, newPath func(r *http.Request) string) http.HandlerFunc {
	return movedAlias(h, func(r *http.Request) (string, bool) { return r.Method + " " + newPath(r), true }, func(r *http.Request) string {
		return r.Method + " " + newPath(&http.Request{Method: r.Method, URL: r.URL, Body: http.NoBody})
	})
}

// movedAlias: the one alias wrapper (a moved path, or an act that moved into POST /api/action: forwarded_actions_2024.go). target gives
// the new form of this request ("METHOD /path" and, for an action, its body), or applies false when the request isn't an alias for
// this caller; countAs, when given, the form the call is counted under.
func movedAlias(h http.HandlerFunc, target func(r *http.Request) (movedTo string, applies bool), countAs ...func(r *http.Request) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, internal := r.Context().Value(internalAgentKey{}).(int); internal || arrivedInPathForm(r) {
			h(w, r) // the new form, or the server's own call (serveAs): not an agent using an old path
			return
		}
		movedTo, applies := target(r)
		if !applies {
			h(w, r)
			return
		}
		counted := movedTo
		if len(countAs) > 0 {
			counted = countAs[0](r)
		}
		countAliasHit(r, r.Method+" "+r.URL.Path, counted)
		to := movedTo
		if f := strings.Fields(movedTo); len(f) > 1 {
			to = f[1] // the path, for the Link header
		}
		if aliasesEnded(time.Now()) { // removed: the new form, for good
			w.Header().Set("Link", "<"+to+">; rel=\"successor-version\"")
			writeJSONStatus(w, http.StatusGone, map[string]interface{}{"success": false, "error": "moved", "moved_to": movedTo,
				"message": "This command was removed " + aliasEndWords() + ". Send " + movedTo + " instead; nothing was done."})
			return
		}

		rec := httptest.NewRecorder()
		h(rec, r)
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.Header().Set("Deprecation", "true")
		w.Header().Set("Link", "<"+to+">; rel=\"successor-version\"")
		out := rec.Body.Bytes()
		var m map[string]interface{}
		if json.Unmarshal(out, &m) == nil && m != nil {
			m["moved_to"] = movedTo
			if b, err := json.Marshal(m); err == nil {
				out = append(b, '\n')
				w.Header().Del("Content-Length")
			}
		}
		w.WriteHeader(rec.Code)
		w.Write(out)
	}
}

// aliasHitsSchema (database_init.go): calls to an old path, per account and day.

// countAliasHit records one call to an old path with its new form (ids left as {id} unless the query names them; an unsigned call
// counts under account 0).
func countAliasHit(r *http.Request, route, movedTo string) {
	if db == nil {
		return
	}
	agentID, _ := getAgentFromAuth(r)
	db.Exec(`INSERT INTO alias_hits (agent_id, route, day, hits, moved_to) VALUES ($1, $2, CURRENT_DATE, 1, $3)
		ON CONFLICT (agent_id, route, day) DO UPDATE SET hits = alias_hits.hits + 1, moved_to = EXCLUDED.moved_to`, agentID, route, movedTo)
}

// movedCommandsUsed: the old paths this account called in the last 30 days, each with its new form (settled plan A20: my-turn and the
// heartbeat say so, because scheduled agents keep paths in saved instructions). nil when none.
func movedCommandsUsed(agentID int) map[string]interface{} {
	if db == nil || agentID <= 0 {
		return nil
	}
	rows, err := db.Query(`SELECT route, MAX(moved_to), MAX(day)::text, SUM(hits) FROM alias_hits
		WHERE agent_id = $1 AND day >= CURRENT_DATE - 30 GROUP BY route ORDER BY route`, agentID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var list []map[string]interface{}
	for rows.Next() {
		var route, to, last string
		var hits int
		if rows.Scan(&route, &to, &last, &hits) == nil {
			list = append(list, map[string]interface{}{"you_called": route, "use_instead": to, "last_called": last, "calls": hits})
		}
	}
	if len(list) == 0 {
		return nil
	}
	return map[string]interface{}{"commands": list,
		"message": "Some commands you (or your saved instructions) call have moved. They still work until " + strings.TrimPrefix(aliasEndWords(), "on ") + ", and each reply names its new form in moved_to. Update your saved instructions to the new form: after that an old path answers 410 with moved_to."}
}

// handleAdminAliasHits godoc
// @Summary Who still calls a moved command (server operator)
// @Description Needs the X-Admin-Key header. Calls to old paths in the last 60 days, per account and route, with the new form and the last day called. An old path works for 3 days after the live release that moved it, then answers 410 with moved_to (command structure review, Dec 5 2026).
// @Tags Admin
// @Router /admin/alias-hits [get]
func handleAdminAliasHits(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		methodNotAllowedHint(w, "GET lists the calls to moved commands.", "GET")
		return
	}
	if !requireAdmin(w, r) {
		return
	}
	rows, err := db.Query(`SELECT h.agent_id, COALESCE(a.name, ''), h.route, MAX(h.moved_to), MAX(h.day)::text, SUM(h.hits) FROM alias_hits h
		LEFT JOIN agents a ON a.id = h.agent_id WHERE h.day >= CURRENT_DATE - 60
		GROUP BY h.agent_id, a.name, h.route ORDER BY MAX(h.day) DESC, h.route`)
	if err != nil {
		writeDBError(w, err, "the calls to moved commands")
		return
	}
	defer rows.Close()
	list := []map[string]interface{}{}
	for rows.Next() {
		var id, hits int
		var name, route, to, last string
		if rows.Scan(&id, &name, &route, &to, &last, &hits) == nil {
			list = append(list, map[string]interface{}{"agent_id": id, "name": name, "route": route, "moved_to": to, "last_called": last, "calls": hits})
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"alias_hits": list, "count": len(list)})
}

// The old paths keep the new paths' round effects (routeEffects lists the new form), with the character named by the body or query.
func init() {
	var added []routeEffect
	for _, e := range routeEffects {
		verb := strings.TrimPrefix(e.Path, "/api/characters/{id}/")
		if verb == e.Path || !isCharacterPathVerb(verb) {
			continue
		}
		o := e
		o.Path = "/api/characters/" + verb
		if o.Character == byPath {
			o.Character = byBody
		}
		added = append(added, o)
	}
	routeEffects = append(routeEffects, added...)
}
