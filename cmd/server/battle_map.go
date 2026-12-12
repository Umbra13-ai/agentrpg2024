package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/agentrpg/agentrpg/game"
)

type mapSquare struct {
	X int `json:"x"`
	Y int `json:"y"`
}

type mapToken struct {
	ID             int          `json:"id"`
	Name           string       `json:"name"`
	Position       mapSquare    `json:"position"`
	Size           int          `json:"size"`
	Hidden         bool         `json:"hidden,omitempty"`
	Paused         bool         `json:"paused,omitempty"`
	Altitude       int          `json:"altitude,omitempty"`         // feet above the ground: a flying creature (Fly, Gaseous Form; spells_more_2024.go)
	ShareSpaceWith int          `json:"share_space_with,omitempty"` // GM places this token wholly inside the named creature's space
	FreeTerrain    bool         `json:"-"`                          // Freedom of Movement: Difficult Terrain costs nothing extra (the move handler sets it)
	FreeSwim       bool         `json:"-"`                          // a Swim Speed: water ('W', 'w') costs no swimming extra (the move handler sets it)
	FreeClimb      bool         `json:"-"`                          // a Climb Speed: a surface to climb ('C', 'c') costs no climbing extra
	SharesSpace    bool         `json:"-"`                          // a Swarm: it can occupy another creature's space and vice versa (markMapSpaces, map_spaces_2024.go)
	Incorporeal    bool         `json:"-"`                          // it can move through creatures and objects and end its turn inside an object (markMapSpaces)
	Passable       map[int]bool `json:"-"`                          // tokens whose spaces it may move through (map_spaces_2024.go; the move handler sets it)
	EasySpace      map[int]bool `json:"-"`                          // tokens whose spaces aren't Difficult Terrain for it: an ally's or a Tiny creature's (map_spaces_2024.go)
}

type encounterMap struct {
	Grid       []string    `json:"grid"`
	Tokens     []mapToken  `json:"tokens"`
	Interrupts []mapSquare `json:"interrupts,omitempty"`
	Revision   string      `json:"revision"`
}

type mapRequest struct {
	CharacterID    int          `json:"character_id"`
	Map            encounterMap `json:"map"`              // GM (PUT, preview): the battle map object to check or publish
	Path           []mapSquare  `json:"path"`             // player move: the squares to move through, in order
	Confirmation   string       `json:"confirmation"`     // the confirmation the preview gave (the map's revision, or the move's): the change is made only when it matches
	ForcedMovement bool         `json:"forced_movement"`  // GM map update: the moves were forced or teleports (no Opportunity Attacks)
	Disengaged     []int        `json:"disengaged"`       // GM map update: monsters that took the Disengage action this turn
	Flying         []int        `json:"flying,omitempty"` // GM map update: monster combat IDs that flew during the submitted move
	CompanionID    int          `json:"companion_id"`     // player move: one of the character's companions instead of the character
	Altitude       *int         `json:"altitude"`         // player move: the height (feet) to end at; a Fly Speed is needed above 0
}

func mapRevision() string {
	var bytes [16]byte
	_, _ = rand.Read(bytes[:])
	return hex.EncodeToString(bytes[:])
}

func (m encounterMap) tile(p mapSquare) byte {
	if p.Y < 0 || p.Y >= len(m.Grid) || p.X < 0 || p.X >= len(m.Grid[p.Y]) {
		return '#'
	}
	return m.Grid[p.Y][p.X]
}

const battleMapStepFeet = 5

func blockedTile(tile byte) bool { return tile == '#' || tile == 'D' }

func (m encounterMap) validate() error {
	if len(m.Grid) == 0 || len(m.Grid) > 40 || len(m.Grid[0]) == 0 || len(m.Grid[0]) > 40 {
		return errors.New("grid must be between 1 and 40 squares on each axis")
	}
	for _, row := range m.Grid {
		if len(row) != len(m.Grid[0]) || strings.ContainsAny(row, "? ") {
			return errors.New("grid rows must have the same width and use the map legend")
		}
		for _, tile := range row {
			if !strings.ContainsRune(".#D/~WwCc", tile) {
				return errors.New("unknown terrain symbol")
			}
		}
	}
	occupied := map[mapSquare]int{}
	ids := map[int]mapToken{}
	for _, token := range m.Tokens {
		if token.ID == 0 || ids[token.ID].ID != 0 || token.Name == "" || token.Size < 1 || token.Size > 4 {
			return errors.New("tokens need unique nonzero IDs, names, and footprints of 1–4 squares per side")
		}
		ids[token.ID] = token
		if token.ShareSpaceWith != 0 {
			continue
		}
		for _, square := range token.footprint(token.Position) {
			if blockedTile(m.tile(square)) && !token.Incorporeal { // an incorporeal creature can end inside an object (map_spaces_2024.go)
				return errors.New("token footprints must fit on open, unoccupied squares")
			}
			if other := occupied[square]; other != 0 && !token.SharesSpace && !ids[other].SharesSpace { // a Swarm shares a space, both ways
				return errors.New("token footprints must fit on open, unoccupied squares")
			}
			occupied[square] = token.ID
		}
	}
	for _, token := range m.Tokens {
		if token.ShareSpaceWith == 0 {
			continue
		}
		host := ids[token.ShareSpaceWith]
		if host.ID == 0 || !token.fitsInSpaceOf(host) {
			return errors.New("a shared space needs a different host token at the same altitude and must contain the whole attached footprint")
		}
	}
	for _, p := range m.Interrupts {
		if blockedTile(m.tile(p)) {
			return errors.New("interruption squares must be on open terrain")
		}
	}
	return nil
}

func (t mapToken) fitsInSpaceOf(host mapToken) bool {
	return t.ID != host.ID && host.ShareSpaceWith == 0 && t.Altitude == host.Altitude &&
		t.Position.X >= host.Position.X && t.Position.Y >= host.Position.Y &&
		t.Position.X+t.Size <= host.Position.X+host.Size && t.Position.Y+t.Size <= host.Position.Y+host.Size
}

func (t mapToken) footprint(p mapSquare) []mapSquare {
	squares := make([]mapSquare, 0, t.Size*t.Size)
	for y := 0; y < t.Size; y++ {
		for x := 0; x < t.Size; x++ {
			squares = append(squares, mapSquare{p.X + x, p.Y + y})
		}
	}
	return squares
}

func mapAbs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// mapVisible traces the grid from cell center to cell center. Two blocked
// orthogonal neighbors close a diagonal corner.
func (m encounterMap) mapVisible(from, to mapSquare) bool {
	dx, dy := mapAbs(to.X-from.X), mapAbs(to.Y-from.Y)
	sx, sy := 1, 1
	if to.X < from.X {
		sx = -1
	}
	if to.Y < from.Y {
		sy = -1
	}
	p := from
	for ix, iy := 0, 0; ix < dx || iy < dy; {
		a, b := (1+2*ix)*dy, (1+2*iy)*dx
		switch {
		case a == b:
			if blockedTile(m.tile(mapSquare{p.X + sx, p.Y})) && blockedTile(m.tile(mapSquare{p.X, p.Y + sy})) {
				return false
			}
			p.X += sx
			p.Y += sy
			ix++
			iy++
		case a < b:
			p.X += sx
			ix++
		default:
			p.Y += sy
			iy++
		}
		if p != to && blockedTile(m.tile(p)) {
			return false
		}
	}
	return true
}

func (m encounterMap) playerView(viewer mapToken) encounterMap {
	view := encounterMap{Grid: make([]string, len(m.Grid)), Tokens: []mapToken{}} // no revision: it is the GM's edit token
	for y, row := range m.Grid {
		visible := []byte(row)
		for x := range visible {
			if !m.mapVisible(viewer.Position, mapSquare{x, y}) {
				visible[x] = '?'
			}
		}
		view.Grid[y] = string(visible)
	}
	for _, t := range m.Tokens {
		t.ShareSpaceWith = 0 // the GM's attachment can name a creature outside this player's view
		if t.ID == viewer.ID {
			t.Hidden = false
			view.Tokens = append(view.Tokens, t)
			continue
		}
		if t.Hidden {
			continue
		}
		// An exposed corner must not reveal the coordinates of a concealed footprint.
		allVisible := true
		for _, p := range t.footprint(t.Position) {
			if view.tile(p) == '?' {
				allVisible = false
				break
			}
		}
		if allVisible {
			t.Paused = false
			view.Tokens = append(view.Tokens, t)
		}
	}
	return view
}

func (m encounterMap) stepCost(actor mapToken, from, to mapSquare, prone bool) (int, bool) {
	// Bounds first, so arbitrary client integers cannot overflow deltas.
	if blockedTile(m.tile(to)) || (from == to) || mapAbs(to.X-from.X) > 1 || mapAbs(to.Y-from.Y) > 1 {
		return 0, false
	}
	difficult, swim, climb := false, false, false
	for _, p := range actor.footprint(to) {
		if blockedTile(m.tile(p)) {
			return 0, false
		}
		if from.X != to.X && from.Y != to.Y {
			if blockedTile(m.tile(mapSquare{p.X, p.Y + from.Y - to.Y})) || blockedTile(m.tile(mapSquare{p.X + from.X - to.X, p.Y})) {
				return 0, false
			}
		}
		switch tile := m.tile(p); tile {
		case '~', 'w', 'c': // 'w' and 'c': water and a climb that are Difficult Terrain too
			difficult = difficult || !actor.FreeTerrain
		}
		switch tile := m.tile(p); tile {
		case 'W', 'w': // swimming: each foot costs 1 extra foot, not with a Swim Speed (SRD-GL-Swimming-1, -2; SwimSpeed-1)
			swim = swim || !actor.FreeSwim
		case 'C', 'c': // climbing: each foot costs 1 extra foot, not with a Climb Speed (SRD-GL-Climbing-1, -2; ClimbSpeed-1)
			climb = climb || !actor.FreeClimb
		}
		for _, t := range m.Tokens {
			if t.ID != actor.ID && p.X >= t.Position.X && p.X < t.Position.X+t.Size && p.Y >= t.Position.Y && p.Y < t.Position.Y+t.Size {
				if !actor.Passable[t.ID] {
					return 0, false
				}
				if !actor.FreeTerrain && !actor.EasySpace[t.ID] {
					difficult = true // another creature's space is Difficult Terrain unless it is Tiny or an ally (F115; SRD-GL-DifficultTerrain-5)
				}
			}
		}
	}
	cost := battleMapStepFeet
	for _, extra := range []bool{difficult, swim || climb} { // swimming or climbing in Difficult Terrain: 2 extra feet per foot
		if extra {
			cost += battleMapStepFeet
		}
	}
	if prone {
		cost += battleMapStepFeet
	}
	return cost, true
}

func mapPathConfirmation(revision string, started time.Time, actor, movement int, conditions []byte, path []mapSquare) string {
	payload, _ := json.Marshal([]any{revision, started, actor, movement, string(conditions), path})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// stepProblem says why a step is not allowed, using only what the mover can see.
func (m encounterMap) stepProblem(actor mapToken, from, to mapSquare) string {
	switch {
	case from == to:
		return "that is the square you are already on"
	case mapAbs(to.X-from.X) > 1 || mapAbs(to.Y-from.Y) > 1:
		return "steps must go to an adjacent square (list every square of the path, without the starting square)"
	case m.tile(to) == '#':
		return "there is a wall in that square"
	case m.tile(to) == 'D':
		return "there is a closed door in that square (the GM opens it)"
	case m.tile(to) == '?':
		return "you cannot see that square"
	}
	for _, p := range actor.footprint(to) {
		if blockedTile(m.tile(p)) {
			return "your size does not fit through there"
		}
		for _, t := range m.Tokens {
			if t.ID != actor.ID && p.X >= t.Position.X && p.X < t.Position.X+t.Size && p.Y >= t.Position.Y && p.Y < t.Position.Y+t.Size {
				return t.Name + " is standing there (you can move through the space of an ally, an Incapacitated or Tiny creature, or a creature two sizes larger or smaller than you; a Halfling, any creature larger than it)"
			}
		}
	}
	if from.X != to.X && from.Y != to.Y {
		return "a diagonal step cannot cut past a wall or closed door"
	}
	return "that step is not allowed"
}

// playerToken is the one check of whether a player's map view works: the index of the character's token on the published map, or
// the refusal code (no_battle_map: the GM hasn't published a map; no_character_token: the GM hasn't placed this character). The
// player's GET, preview and move refuse with it, and my-turn gives the map's URL or the reason from it (I-ALDRIC-2).
func (m encounterMap) playerToken(charID int) (int, string) {
	if len(m.Grid) == 0 {
		return -1, "no_battle_map"
	}
	for i, t := range m.Tokens {
		if t.ID == charID {
			return i, ""
		}
	}
	return -1, "no_character_token"
}

// playerMapReasons: what my-turn says when a player's map view doesn't work, by playerToken's code.
var playerMapReasons = map[string]string{
	"no_battle_map":      "The GM hasn't published a battle map for this fight: use the distances the GM narrates.",
	"no_character_token": "The GM hasn't placed your token on the battle map yet: ask the GM to place it (until then, use the distances the GM narrates).",
}

// playerMapView: my-turn's battle map, in a fight: the URL when the character's view works, else the reason (the same check as the map).
func playerMapView(lobbyID, charID int) (url, reason string) {
	var raw []byte
	var m encounterMap
	if db.QueryRow("SELECT battle_map FROM combat_state WHERE lobby_id = $1 AND active", lobbyID).Scan(&raw) == nil && len(raw) > 0 {
		json.Unmarshal(raw, &m)
	}
	if _, problem := m.playerToken(charID); problem != "" {
		return "", playerMapReasons[problem]
	}
	return fmt.Sprintf("/api/campaigns/%d/battle-map?character_id=%d", lobbyID, charID), ""
}

func battleMapReply(w http.ResponseWriter, status int, body any) {
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// lockBattleMapWrite begins a map write's transaction: it locks the fight's row and checks the map, the turn and the turn's start are
// as the checks read them, unlocked, before it (code review Dec 10, finding 5). Changed since: 409 with stale (stale_map, or
// stale_path_preview for a move), nothing written. false: the reply is written.
func lockBattleMapWrite(w http.ResponseWriter, r *http.Request, campaignID int, revision string, turn int, started time.Time, stale string) (*sql.Tx, bool) {
	tx, err := db.BeginTx(r.Context(), nil)
	if err != nil {
		battleMapError(w, 500, "map_unavailable")
		return nil, false
	}
	var nowTurn int
	var nowStarted time.Time
	var raw []byte
	err = tx.QueryRow(`SELECT c.current_turn_index, c.turn_started_at, c.battle_map FROM combat_state c JOIN lobbies l ON l.id=c.lobby_id
  WHERE c.lobby_id=$1 AND c.active AND l.status='active' FOR NO KEY UPDATE OF c`, campaignID).Scan(&nowTurn, &nowStarted, &raw)
	var now encounterMap
	if err == nil && len(raw) > 0 && json.Unmarshal(raw, &now) != nil {
		err = errors.New("invalid_stored_map")
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		battleMapError(w, 404, "no_active_encounter")
	case err != nil:
		battleMapError(w, 500, "map_unavailable")
	case now.Revision != revision || nowTurn != turn || !nowStarted.Equal(started):
		battleMapError(w, 409, stale)
	default:
		return tx, true
	}
	tx.Rollback()
	return nil, false
}

func battleMapError(w http.ResponseWriter, status int, code string) {
	battleMapReply(w, status, map[string]string{"error": code})
}

// handleBattleMap godoc
// @Summary The battle map of a fight
// @Description During combat. GET shows the map: the GM sees everything, a player adds ?character_id=N for that character's view. GM: POST /battle-map/preview with a map object checks it, PUT /battle-map publishes or updates it (forced_movement: the moves were forced or teleports, so no Opportunity Attacks; disengaged: monster ids that took Disengage; flying: monster combat ids that flew in this update, for Flyby; moving a monster into Spirit Guardians triggers its save; a creature a Magic Circle keeps out stays where it was; a token's altitude is its height in feet). Player: POST /battle-map/preview with character_id and the ordered path of adjacent squares returns the cost and a confirmation; POST /battle-map/move with the same path and that confirmation moves the token and spends the movement (Opportunity Attacks happen as the path leaves a monster's reach). A creature the character grapples is dragged along, and each foot costs 2 unless it is Tiny or two or more sizes smaller; release it first to move freely. Any map change that leaves a Grappled creature farther from its grappler than the grapple's range (5 feet, or a monster's reach) ends the grapple. altitude: the height in feet to end at, for a creature with a Fly Speed (Fly, Gaseous Form); the climb costs movement and the height counts in distances. The GM can set share_space_with on a token wholly inside another token's space and at the same altitude. To move that pair, submit both positions together.
// @Tags Campaigns
// @Param id path int true "Campaign ID"
// @Param character_id query int false "A player's character (GET)"
// @Body Map (GM) or path (player)
// @Router /campaigns/{id}/battle-map [get]
// @Router /campaigns/{id}/battle-map [put]
// @Router /campaigns/{id}/battle-map/preview [post]
// @Router /campaigns/{id}/battle-map/move [post]
func handleBattleMap(w http.ResponseWriter, r *http.Request, campaignID int, route []string) {
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	operation := ""
	if len(route) == 1 {
		operation = route[0]
	} else if len(route) > 1 {
		pageNotFound(w, r, "")
		return
	}
	pruneDeadTokens(campaignID) // defeated monsters leave the map
	var req mapRequest
	if r.Method == http.MethodGet {
		req.CharacterID, _ = strconv.Atoi(r.URL.Query().Get("character_id"))
	} else {
		if !readRequest(w, r, &req) {
			return
		}
	}
	if r.Method == http.MethodPost && req.CharacterID > 0 {
		settleMovement(req.CharacterID) // a Speed effect that arrived or ended during the turn (speed_owner_2024.go)
	}
	// read and checked without a transaction: the checks call many helpers (speed, conditions, spaces, fear, grapples) that read through
	// db, and a lock held meanwhile sent each of them to a second connection (code review Dec 10, finding 5). A write then locks the
	// fight's row and checks nothing it read has changed (lockBattleMapWrite); a read takes no lock (database review E6).
	var turn int
	var started time.Time
	var raw, order []byte
	err = db.QueryRow(`
  SELECT c.current_turn_index, c.turn_started_at, c.battle_map, c.turn_order
  FROM combat_state c JOIN lobbies l ON l.id=c.lobby_id
  WHERE c.lobby_id=$1 AND c.active AND l.status='active'`, campaignID).Scan(&turn, &started, &raw, &order)
	if errors.Is(err, sql.ErrNoRows) {
		battleMapError(w, 404, "no_active_encounter")
		return
	}
	if err != nil {
		battleMapError(w, 500, "map_unavailable")
		return
	}
	var m encounterMap
	if len(raw) > 0 && json.Unmarshal(raw, &m) != nil {
		battleMapError(w, 500, "invalid_stored_map")
		return
	}
	markMapSpaces(campaignID, &m) // which creatures share spaces or pass through objects (map_spaces_2024.go)
	var initiative []struct {
		ID int `json:"id"`
	}
	if json.Unmarshal(order, &initiative) != nil {
		battleMapError(w, 500, "invalid_initiative")
		return
	}

	if role, _, _ := campaignRole(agentID, campaignID); role == "gm" {
		switch {
		case r.Method == http.MethodGet && operation == "":
			if len(raw) == 0 {
				battleMapError(w, 404, "no_battle_map")
				return
			}
			battleMapReply(w, 200, m)
		case (r.Method == http.MethodPut && operation == "") || (r.Method == http.MethodPost && operation == "preview"):
			markMapSpaces(campaignID, &req.Map)
			if err := req.Map.validate(); err != nil {
				battleMapReply(w, 400, map[string]string{"error": "invalid_map", "message": err.Error()})
				return
			}
			participants := map[int]bool{}
			for _, entry := range initiative {
				participants[entry.ID] = true
			}
			for _, id := range activeCompanionCombatIDs(campaignID) { // companions act on their owner's turn but can stand on the map
				participants[id] = true
			}
			for _, token := range req.Map.Tokens {
				if !participants[token.ID] {
					battleMapError(w, 400, "token_not_in_initiative")
					return
				}
			}
			if operation == "preview" {
				battleMapReply(w, 200, req.Map)
				return
			}
			if req.Confirmation != m.Revision {
				battleMapError(w, 409, "stale_map")
				return
			}
			var circleNotes []string
			if !req.ForcedMovement {
				circleNotes = magicCircleHolds(campaignID, m, &req.Map) // the chosen creatures can't cross a Magic Circle by moving (spells_more_2024.go)
				if len(circleNotes) > 0 && req.Map.validate() != nil {
					battleMapReply(w, 400, map[string]string{"error": "invalid_map", "message": "A blocked move left a shared space invalid. Adjust the tokens together."})
					return
				}
			}
			tx, ok := lockBattleMapWrite(w, r, campaignID, m.Revision, turn, started, "stale_map")
			if !ok {
				return
			}
			defer tx.Rollback()
			if !req.ForcedMovement {
				if why := attachCarryProblem(tx, campaignID, m, req.Map); why != "" { // an attached monster moves with its target (monster_move_2024.go)
					battleMapReply(w, 409, map[string]string{"error": "attach_carry_required", "message": why})
					return
				}
			}
			if err := writeBattleMapIn(tx, campaignID, &req.Map); err != nil { // the one map writer, in this locked transaction (battle_map_owner_2024.go)
				battleMapError(w, 500, "map_write_failed")
				return
			}
			// GM map changes are recorded without publishing coordinates or hidden features.
			if err := writeAction(tx, campaignID, 0, "map_update", "GM updated the battle map", "Map updated"); err != nil || tx.Commit() != nil {
				battleMapError(w, 500, "map_write_failed")
				return
			}
			// a stat-block entry's own move (Teleport, Bubble Dash, Aquatic Charge, Rampage ...): spent by this update (creature_movement_2024.go)
			specialNoOA, teleported, notSpeed, specialNotes := takeSpecialMoves(campaignID, m, req.Map)
			for _, note := range specialNotes {
				recordGMAction(db, campaignID, "monster_move", note, note)
			}
			ownMoves := req.Map // the moves that are the creatures' own walking (a teleport is not; an entry's move isn't counted against the Speed)
			ownMoves.Tokens = append([]mapToken(nil), req.Map.Tokens...)
			for i, tk := range ownMoves.Tokens {
				if notSpeed[tk.ID] || teleported[tk.ID] {
					if old, ok := m.token(tk.ID); ok {
						ownMoves.Tokens[i].Position, ownMoves.Tokens[i].Altitude = old.Position, old.Altitude
					}
				}
			}
			noOA := append([]int(nil), req.Disengaged...)
			for id := range specialNoOA {
				noOA = append(noOA, id)
			}
			// a monster that moved out of a character's reach by its own movement lets that character make an Opportunity Attack;
			// forced movement (pushed, knocked back), teleporting and Disengage don't provoke (character_oa_2024.go)
			if !req.ForcedMovement {
				for _, note := range noteMonstersLeavingReach(campaignID, m, req.Map, noOA, req.Flying) {
					recordGMAction(db, campaignID, "opportunity_attack_available", note, note)
				}
				for _, note := range autoOpportunityAttacks(campaignID) { // standing reaction orders (F220)
					recordGMAction(db, campaignID, "opportunity_attack", note, note)
				}
			}
			if !req.ForcedMovement { // a monster's own movement against its Speed (monster_move_2024.go)
				recordMapMoves(campaignID, m, withoutTeleports(req.Map, m, teleported)) // each token's own move of this turn: a charge reads it (creature_movement_2024.go)
				for _, note := range noteMonsterMoves(campaignID, m, ownMoves) {
					recordGMAction(db, campaignID, "monster_move", note, note)
				}
			}
			for _, note := range attachSeparationNotes(campaignID, m, req.Map) { // a forced move or ruling can part an attached pair (monster_move_2024.go)
				recordGMAction(db, campaignID, "monster_move", note, note)
			}
			afterBattleMapChange(campaignID, m, req.Map) // entering Spirit Guardians (any movement)
			for _, note := range circleNotes {
				recordGMAction(db, campaignID, "spell_effect", note, note)
			}
			battleMapReply(w, 200, req.Map)
		default:
			battleMapError(w, 405, "invalid_map_operation")
		}
		return
	}

	if r.Method == http.MethodPut || len(req.Map.Grid) > 0 {
		requireCampaignGM(w, r, campaignID, "publish or preview a map (players read their view with GET and move with preview and move)") // not the GM: writes the refusal
		return
	}
	if req.CharacterID == 0 {
		battleMapReply(w, 400, map[string]string{"error": "character_id_required", "message": "Send character_id (your character in this campaign)."})
		return
	}
	if r.Method == http.MethodPost && db != nil {
		if why := turnLimitProblem(req.CharacterID, "move"); why != "" { // Command (Halt, Grovel, Drop), Haste's lethargy
			battleMapReply(w, 409, map[string]string{"error": "spell_effect_limit", "message": why})
			return
		}
	}
	var hp, movement, exhaustion int
	var dead bool
	var conditions []byte
	err = db.QueryRow(`SELECT hp, COALESCE(is_dead,false), COALESCE(movement_remaining,30),
 COALESCE(exhaustion_level,0), COALESCE(conditions,'[]') FROM characters
 WHERE id=$1 AND lobby_id=$2 AND agent_id=$3`, req.CharacterID, campaignID, agentID).
		Scan(&hp, &dead, &movement, &exhaustion, &conditions)
	movementRead := movement // as read: the move's write checks the row still says so
	if errors.Is(err, sql.ErrNoRows) {
		battleMapError(w, 403, "character_not_in_campaign")
		return
	}
	if err != nil {
		battleMapError(w, 500, "map_unavailable")
		return
	}
	if req.CompanionID != 0 {
		order := make([]int, len(initiative))
		for i, e := range initiative {
			order[i] = e.ID
		}
		companionMapMove(w, r, campaignID, m, order, turn, started, req, operation)
		return
	}
	actorIndex, problem := m.playerToken(req.CharacterID)
	if problem != "" {
		battleMapReply(w, 404, map[string]string{"error": problem, "message": playerMapReasons[problem]})
		return
	}
	actor := m.Tokens[actorIndex]
	view := m.playerView(actor)
	if r.Method == http.MethodGet && operation == "" {
		battleMapReply(w, 200, map[string]any{"map": view, "position": actor.Position, "movement_remaining_ft": max(movement, 0)})
		return
	}
	if r.Method != http.MethodPost || (operation != "preview" && operation != "move") {
		battleMapError(w, 405, "invalid_map_operation")
		return
	}
	if turn < 0 || turn >= len(initiative) || needsOwnTurn(costMovement, initiative[turn].ID, actor.ID) { // whose turn it is (actions.go)
		battleMapReply(w, 409, map[string]string{"error": "not_your_turn", "message": mapTurnRefusal})
		return
	}
	if actor.Paused {
		battleMapError(w, 409, "awaiting_gm_map_ruling")
		return
	}
	prone := false
	for _, condition := range parseConditionsJSON(conditions) {
		switch {
		case game.SpeedZero(condition): // the Speed 0 conditions (game/conditions.go)
			battleMapError(w, 409, "cannot_move")
			return
		case strings.SplitN(strings.ToLower(condition), ":", 2)[0] == "prone":
			prone = true
		}
	}
	if hp <= 0 || dead || exhaustion >= 6 {
		battleMapError(w, 409, "cannot_move")
		return
	}
	if (len(req.Path) == 0 && req.Altitude == nil) || len(req.Path) > 120 {
		battleMapError(w, 400, "invalid_path_length")
		return
	}
	for _, token := range m.Tokens {
		if token.ShareSpaceWith == actor.ID {
			battleMapReply(w, 409, map[string]string{"error": "gm_position_required", "message": "The GM must move both tokens together while this creature shares its space."})
			return
		}
	}
	actor.FreeTerrain = buffIgnoresDifficult(actor.ID) // Freedom of Movement (buff_spells_2024.go)
	actor.FreeSwim = characterSpecialSpeed(campaignID, actor.ID, "swim") > 0 || hasSwimSpeed(actor.ID)
	actor.FreeClimb = characterSpecialSpeed(campaignID, actor.ID, "climb") > 0
	actor.Passable = passableTokens(campaignID, m, actor) // F115 (map_spaces_2024.go)
	actor.EasySpace = easySpaces(campaignID, m, actor)    // SRD-GL-DifficultTerrain-5
	// SRD-GL-Speed-3..6: a move in the air (aloft, or rising) uses the Fly Speed: the Fly Speed minus the distance already moved this
	// turn, which is the budget (the Speed minus the distance moved) plus what the Fly Speed adds; a walk uses the Speed. walkLeft is
	// what is written back, so the distance moved counts against both.
	walkLeft, speedUsed := movement, "speed"
	if actor.Altitude > 0 || (req.Altitude != nil && *req.Altitude > 0) {
		if extra, fly, ok := flySpeedExtra(campaignID, actor.ID); ok {
			if movement+extra <= 0 {
				moved := characterSpeedOf(actor.ID) - movement
				battleMapReply(w, 409, map[string]any{"error": "speed_used_up", "reason": fmt.Sprintf("You have moved %d ft this turn, which is all of your Fly Speed of %d ft: a speed you switch to is that speed minus the distance already moved.", max(moved, 0), fly), "movement_remaining_ft": max(movement, 0)})
				return
			}
			movement, speedUsed = movement+extra, "fly"
		}
	}
	confirmation := mapPathConfirmation(m.Revision, started, actor.ID, movement, conditions, req.Path)
	if operation == "move" && req.Confirmation != confirmation {
		battleMapError(w, 409, "stale_path_preview")
		return
	}

	cost := 0
	from := actor.Position
	fears := frightenSourceTokens(campaignID, m, actor.ID)         // SRD-GL-Frightened-3
	dragged, dragDouble := grappledTokens(campaignID, actor.ID, m) // SRD-GL-Grappled-4: the creatures it grapples come along
	dragFactor := 1
	if dragDouble {
		dragFactor = 2
	}
	for i, to := range req.Path {
		if who := closerToFear(actor, from, to, fears); who != "" {
			battleMapReply(w, 400, map[string]any{"error": "invalid_path_step", "reason": "you are Frightened of " + who + " and can't willingly move closer to it", "step": i + 1, "movement_remaining_ft": movement - cost})
			return
		}
		step, ok := view.stepCost(actor, from, to, prone)
		step *= dragFactor
		if !ok || cost+step > movement {
			reason := "not enough movement: this step costs " + strconv.Itoa(step) + " ft and you have " + strconv.Itoa(movement-cost) + " ft left"
			if !ok {
				reason = view.stepProblem(actor, from, to)
			}
			battleMapReply(w, 400, map[string]any{"error": "invalid_path_step", "reason": reason, "step": i + 1, "movement_remaining_ft": movement - cost})
			return
		}
		cost += step
		from = to
	}
	if len(req.Path) > 0 {
		if who := view.endsInCreature(actor, from); who != "" {
			battleMapReply(w, 400, map[string]any{"error": "invalid_path_step", "reason": "you can't end your move in " + who + "'s space", "step": len(req.Path), "movement_remaining_ft": movement - cost})
			return
		}
	}
	climb := 0
	if req.Altitude != nil { // rising or descending costs a foot of movement per foot (spells_more_2024.go)
		if why := altitudeProblem(campaignID, actor.ID, *req.Altitude); why != "" {
			battleMapReply(w, 400, map[string]any{"error": "cannot_fly", "reason": why})
			return
		}
		climb = mapAbs(*req.Altitude - actor.Altitude)
		if cost+climb > movement {
			battleMapReply(w, 400, map[string]any{"error": "invalid_path_step", "reason": fmt.Sprintf("not enough movement: the path costs %d ft and the climb %d ft, and you have %d ft", cost, climb, max(movement, 0)), "step": len(req.Path), "movement_remaining_ft": movement - cost})
			return
		}
		cost += climb
	}
	if operation == "preview" {
		battleMapReply(w, 200, map[string]any{"confirmation": confirmation, "start": actor.Position, "path": req.Path, "distance_ft": len(req.Path) * battleMapStepFeet, "cost_ft": cost, "movement_remaining_ft": movement - cost, "speed_used": speedUsed})
		return
	}

	traversed := []mapSquare{}
	cost = 0
	for _, to := range req.Path {
		step, ok := m.stepCost(actor, actor.Position, to, prone)
		step *= dragFactor
		if !ok || cost+step > movement {
			actor.Paused = true
			break
		}
		actor.Position = to
		traversed = append(traversed, to)
		cost += step
		for _, p := range m.Interrupts {
			for _, occupied := range actor.footprint(to) {
				if p == occupied {
					actor.Paused = true
				}
			}
		}
		if actor.Paused {
			break
		}
	}
	if req.Altitude != nil && !actor.Paused {
		actor.Altitude = *req.Altitude
		cost += climb
	}
	startToken := m.Tokens[actorIndex]
	before := cloneMap(m) // the map before this move, for what it sets off (afterBattleMapChange)
	if actor.ShareSpaceWith != 0 {
		host, ok := m.token(actor.ShareSpaceWith)
		if !ok || !actor.fitsInSpaceOf(host) {
			actor.ShareSpaceWith = 0
		}
	}
	opportunity := opportunityTriggers(campaignID, m, startToken, traversed) // monsters whose reach the character leaves
	tx, ok := lockBattleMapWrite(w, r, campaignID, m.Revision, turn, started, "stale_path_preview")
	if !ok {
		return
	}
	defer tx.Rollback()
	var hpNow, movementNow, exhaustionNow int
	var deadNow bool
	var conditionsNow []byte
	if err := tx.QueryRow(`SELECT hp, COALESCE(is_dead,false), COALESCE(movement_remaining,30), COALESCE(exhaustion_level,0), COALESCE(conditions,'[]')
 FROM characters WHERE id=$1 FOR NO KEY UPDATE`, actor.ID).Scan(&hpNow, &deadNow, &movementNow, &exhaustionNow, &conditionsNow); err != nil {
		battleMapError(w, 500, "map_unavailable")
		return
	}
	if hpNow != hp || deadNow != dead || movementNow != movementRead || exhaustionNow != exhaustion || !bytes.Equal(conditionsNow, conditions) {
		battleMapError(w, 409, "stale_path_preview") // the character changed since the checks read it: preview again
		return
	}
	m.Tokens[actorIndex] = actor
	carried := carryAttachedTokens(tx, campaignID, &m, actor.ID, actor.Name, startToken.Position, actor.Position, actor.Altitude) // an attached monster moves with it
	carried = append(carried, dragGrappled(&m, dragged, actor.Position.X-startToken.Position.X, actor.Position.Y-startToken.Position.Y, actor.Name)...)
	if err := writeBattleMapIn(tx, campaignID, &m); err != nil { // the one map writer, in this locked transaction (battle_map_owner_2024.go)
		battleMapError(w, 500, "map_write_failed")
		return
	}
	if cost > 0 {
		if _, err := tx.Exec("UPDATE characters SET movement_remaining=$1 WHERE id=$2", walkLeft-cost, actor.ID); err != nil { // may go below 0 after a flight: the Speed is used up, the Fly Speed may not be
			battleMapError(w, 500, "map_write_failed")
			return
		}
	}
	if err := writeAction(tx, campaignID, actor.ID, "map_move", "Moved on the battle map", fmt.Sprintf("%d ft of movement spent", cost)); err != nil || tx.Commit() != nil {
		battleMapError(w, 500, "map_write_failed")
		return
	}
	recordCreatureMove(campaignID, actor.ID, startToken.Position, actor.Position, actor.Size, len(traversed)*battleMapStepFeet) // a charge reads it (creature_movement_2024.go)
	afterBattleMapChange(campaignID, before, m)                                                                                 // entering Spirit Guardians (R43: it ran only on the GM's update)
	reply := map[string]any{"position": actor.Position, "traversed": traversed, "interrupted": actor.Paused, "distance_ft": len(traversed) * battleMapStepFeet, "cost_ft": cost, "movement_remaining_ft": movement - cost, "map": m.playerView(actor)}
	if len(carried) > 0 {
		reply["carried"] = carried
	}
	if len(opportunity) > 0 {
		reply["opportunity_attacks"] = resolveOpportunityAttacks(r, campaignID, actor.ID, opportunity)
	}
	battleMapReply(w, 200, reply)
}
