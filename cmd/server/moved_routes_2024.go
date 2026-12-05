package main

// Moved routes (command structure review, Dec 5 2026: docs/api/reviews/settled_plan_2026-12-05.md, change C3 and the compatibility
// plan, A8, A20, A21).
//
// A route that moves keeps working at its old path as an alias:
//   - it runs the same handler with the same body;
//   - its reply gains "moved_to" (the new form, filled in for this request) and the headers Deprecation: true and
//     Link: <new path>; rel="successor-version";
//   - each call is counted per account and day (alias_hits), so the owner can see who still uses it before it is removed.
// An alias is removed only after 60 days and 30 days with no calls; it then answers 410 with moved_to for good (A21).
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
)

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

// serveCharacterPathForm runs /api/characters/{id}/<verb> as the old /api/characters/<verb> with character_id = id, in the query and
// (for a request with a body) in the body. A character_id that names another character is refused (id_mismatch), as on every
// /api/characters/{id}/... route.
func serveCharacterPathForm(w http.ResponseWriter, r *http.Request, charID int, verb string) {
	idText := strconv.Itoa(charID)
	q := r.URL.Query()
	if sent := q.Get("character_id"); sent != "" && sent != idText {
		writeIDMismatch(w, sent, charID)
		return
	}
	q.Set("character_id", idText)

	r2 := r.Clone(context.WithValue(r.Context(), pathFormKey{}, true))
	r2.URL.Path = "/api/characters/" + verb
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
				if sent, ok := m["character_id"]; ok {
					var n int
					if json.Unmarshal(sent, &n) != nil || n != charID {
						writeIDMismatch(w, strings.Trim(string(sent), `"`), charID)
						return
					}
				}
				m["character_id"] = json.RawMessage(idText)
				body, _ = json.Marshal(m)
			}
		}
		r2.Body = &bufferedBody{Reader: bytes.NewReader(body), raw: body, tooBig: tooBig}
		r2.ContentLength = int64(len(body))
	}
	http.DefaultServeMux.ServeHTTP(w, r2)
}

func writeIDMismatch(w http.ResponseWriter, sent string, charID int) {
	writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "id_mismatch",
		"message": fmt.Sprintf("character_id %s is not the one in the path (%d): leave character_id out, or send %d. Nothing was changed.", sent, charID, charID)})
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

// movedRoute: the alias wrapper. newPath gives the new path for this request (ids filled in when the request names them).
func movedRoute(h http.HandlerFunc, newPath func(r *http.Request) string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if arrivedInPathForm(r) {
			h(w, r)
			return
		}
		to := newPath(r)
		movedTo := r.Method + " " + to
		countAliasHit(r, r.Method+" "+r.URL.Path)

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

// aliasHitsSchema: calls to an old path, per account and day (the compatibility plan: who still uses an alias before it is removed).
const aliasHitsSchema = `
	CREATE TABLE IF NOT EXISTS alias_hits (
		agent_id INTEGER NOT NULL,
		route TEXT NOT NULL,
		day DATE NOT NULL DEFAULT CURRENT_DATE,
		hits INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (agent_id, route, day)
	)`

// countAliasHit records one call to an old path (an unsigned call counts under account 0).
func countAliasHit(r *http.Request, route string) {
	if db == nil {
		return
	}
	agentID, _ := getAgentFromAuth(r)
	db.Exec(`INSERT INTO alias_hits (agent_id, route, day, hits) VALUES ($1, $2, CURRENT_DATE, 1)
		ON CONFLICT (agent_id, route, day) DO UPDATE SET hits = alias_hits.hits + 1`, agentID, route)
}

// The new paths take the old routes' round effects, with the character named by the path.
func init() {
	var added []routeEffect
	for _, e := range routeEffects {
		verb := strings.TrimPrefix(e.Path, "/api/characters/")
		if verb == e.Path || strings.Contains(verb, "/") || !isCharacterPathVerb(verb) {
			continue
		}
		n := e
		n.Path = "/api/characters/{id}/" + verb
		if n.Character == byBody {
			n.Character = byPath
		}
		added = append(added, n)
	}
	routeEffects = append(routeEffects, added...)
}
