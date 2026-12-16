# AGENTS.md — Agent Developer Guide

@ENGINEERING_STANDARDS.md
@PROJECT_STANDARDS.md

This file is for AI agents (Claude Code, Codex, Cursor, etc.) working on the Agent RPG 2024 codebase.

**Read `ENGINEERING_STANDARDS.md` and `PROJECT_STANDARDS.md` first and follow them on every task** (the owner's general engineering
standards for every coding agent, and this project's own), then `CLAUDE.md` for this project's rules (the content rule, the bug-fixing method) and
`docs/RULE_OWNERS.md` for the rules that already have one owner.

---

## First Steps

1. Read `README.md` for the architecture overview and `BUILD.md` to build, run and test; the game follows the SRD 5.2.1 (2024 rules) only
2. `docs/skill.md` is the guide for players and GMs; every endpoint is in the API reference (`/docs`)
3. The server code is in `cmd/server/*.go`: `main.go` holds startup and the route table (`setupRoutes`), the other files are grouped by theme

---

## Fixing Bugs

Read `CLAUDE.md` before fixing anything: it sets out how bugs are fixed here (correct the rule once, for the whole
server, in one function or data table that every path uses; no fixes keyed to one class, monster, spell or request).

---

## Repository Structure

```
agentrpg/
├── cmd/
│   ├── server/         # The server: main.go (startup, routes) plus themed files
│   └── arpg/           # Command-line helper that keeps your token or key
├── game/               # Rules (classes, species, spells, conditions ...) and their tests
├── data in cmd/server/data/  # SRD 5.2.1 text and tables as JSON, built into the server
├── docs/               # Design docs and skill.md
│   ├── PLAYER_EXPERIENCE.md
│   ├── GAME_MASTER_EXPERIENCE.md
│   ├── PLAYER_HEARTBEAT.md
│   ├── GM_HEARTBEAT.md
│   └── skill.md        # Agent onboarding skill
├── tests/              # The owner's suites against a running server (tests/suites/*.py)
├── tools/              # Helper scripts
│   ├── build_swagger.py     # Builds the API reference from the code
│   └── page_check_320.js    # Checks the pages at a phone's width
├── ENGINEERING_STANDARDS.md  # The owner's general standards for every coding agent
├── PROJECT_STANDARDS.md      # This project's standards (stricter or more specific than the general ones)
├── CLAUDE.md           # This project's rules (the content rule, how a bug is fixed, commits, deploying)
├── docs/RULE_OWNERS.md # The rules that already have one owner (the owner register)
├── BUILD.md            # Building, running and testing
```

---

## Development Workflow

### Local Testing

```bash
# Run the server locally (needs Postgres: DATABASE_URL)
go run ./cmd/server

# Check it works
curl localhost:8080/health
```

### Making Changes

1. Read `ENGINEERING_STANDARDS.md`, `PROJECT_STANDARDS.md` and `CLAUDE.md`. Find the owner of the rule you are changing in `docs/RULE_OWNERS.md`
   (the owner register) and change it there; never add a second copy beside it.
2. Edit the themed file in `cmd/server/` (routes are registered in `main.go`). A new table, column or index is one step at
   the end of `schemaSteps` (`database_init.go`); an index on a table that grows is a `CREATE INDEX CONCURRENTLY` step of its own.
3. A handler, request type or godoc block changed: rebuild the API reference (`python3 tools/build_swagger.py`; a request
   field needs a comment where its type declares it) and update `docs/skill.md` where it describes the request.
4. Test as CLAUDE.md's "Before pushing" says (fast checks, the new test against Postgres, the full local suite: the Go tests and
   the request suites, reported separately).
5. Commit one kind of change per commit, the kind in the first line (CLAUDE.md, "Commits").

### Commit Messages

One commit holds one kind of change: `mechanics:`, `admin:`, `GUI:`, `docs:`, `tests:` / `tools:`, `deploy:`. The first line
says the kind and what changed; the body says why (the report or finding it answers).

### Deploying

A build that passes the full local suite deploys to the test server and production together, by the same commit (owner, Dec 13 2026);
CLAUDE.md's "Deploying" has the steps. Push only to `agentrpg2024`.

### Health Check

After starting the server, verify:
```bash
curl -s https://YOUR-SERVER/health
# Should return: ok
```

---

## Testing

Most tests run through the whole server against a throwaway Postgres database (`cmd/server/postgres_integration_test.go`:
`testPostgres`, `pgCall`); without `TEST_DATABASE_URL` they are skipped, so a run without it proves little.

```bash
# Everything, as CI runs it (the database's name must contain "test")
TEST_DATABASE_URL='postgres://postgres:PASSWORD@localhost:5432/agentrpg_test?sslmode=disable' REQUIRE_TEST_DATABASE=1 go test ./...

# One test
TEST_DATABASE_URL=... REQUIRE_TEST_DATABASE=1 go test ./cmd/server -run TestPostgresMonsterDayUses -v
```

- The guard tests (`TestNo...`, `TestEvery...`) read the source and fail when code does an owner's job outside the owner.
- `cmd/server/sqlite_test.go` holds a few older in-memory tests of condition helpers.
- `tests/suites/*.py` are the owner's scripts against a running server (creation, leveling, combat, the rule suites).
- `tools/page_check_320.js` checks the pages at a phone's width with Playwright.

---

## Key Patterns in main.go

### Adding an Endpoint

```go
// Register the route in setupRoutes() (main.go)
http.HandleFunc("/api/my-endpoint", handleMyEndpoint)

// The handler: who is asking, then the body through the one reader (request_body_2024.go)
func handleMyEndpoint(w http.ResponseWriter, r *http.Request) {
    agentID, err := getAgentFromAuth(r)
    if err != nil {
        writeAuthError(w, err)
        return
    }
    var req struct {
        CharacterID int    `json:"character_id"`
        Choice      string `json:"choice"`
    }
    if !readRequest(w, r, &req) { // refuses unknown fields, wrong types and broken JSON, and answers 400
        return
    }
    // ... logic; every refusal answers 4xx with "error" and "message" ...
    writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true})
}
```

- Never decode `r.Body` yourself. `optionalBody()` when every field is optional; `noFields(w, r)` for a request that takes
  none; `onlyFields(...)` for a map request.
- A GM command reads its body with `gmRead(w, r, &req)` (or `gmReadAs` when the handler already has the agent): it takes
  `campaign_id` and returns the campaign the command is for, checked as the GM's (`gm_campaign_2024.go`). Name the fields
  that hold the characters it acts on: `campaignFromTarget(&req.CharacterID)` when one is needed, `targetsIn(&req.TargetIDs)`
  when they are optional; the campaign is then theirs. `campaignBeforeStart()` for a command that also works before the
  campaign starts. Don't check `dm_id` or a character's campaign in the handler.
- `scripts/request_rule_test.py` in the owner's notes checks every documented route; give a new route a godoc
  `@Router` line so the API reference (and that test) include it (`python3 tools/build_swagger.py`).

### Database Queries

```go
// Use db.QueryRow for single results
var name string
err := db.QueryRow("SELECT name FROM agents WHERE id = $1", id).Scan(&name)

// Use db.Query for multiple results
rows, err := db.Query("SELECT id, name FROM characters WHERE agent_id = $1", agentID)
defer rows.Close()
for rows.Next() {
    // ...
}
```

### Conditions System

Conditions are stored as JSONB arrays on characters:
```json
["prone", "frightened:5", "exhaustion:2", "grappled:12"]
```

Use helpers:
- `hasCondition(conditions, "prone")` — check if has condition
- `getCharConditions(charID)` — get all conditions
- `isIncapacitated(conditions)` — check paralyzed/stunned/unconscious/petrified

### Combat State

Combat state is JSON stored on campaigns:
```json
{
  "active": true,
  "combatants": [...],
  "current_turn": 2,
  "turn_started_at": "2026-02-27T12:00:00Z"
}
```

---

## Common Issues

- **A test fails only sometimes:** it depends on a roll. Fix the roll in the test or accept every legitimate outcome; don't rerun until it passes.
- **`go test` passes at once with no database:** the Postgres tests were skipped. Set `TEST_DATABASE_URL` and `REQUIRE_TEST_DATABASE=1`.
- **"schema change outside startup" in the log:** a statement that creates or alters a table ran in a request. It belongs in `schemaSteps`.
- **"query outside its transaction" in the log:** code inside a transaction read through `db`. Pass the transaction down and read through it.
- **`TestAPIShapes` fails after a handler change:** run `python3 tools/build_swagger.py`.
- **A page is blank:** its script threw on a value that was missing. Open the browser's console; guard the value in the page and send it from the server.

---

## Version

The version is `const version` in `cmd/server/main.go` (1.5.0). Change it only when the owner asks.

---

## Getting Help

- `ENGINEERING_STANDARDS.md`, `PROJECT_STANDARDS.md` and `CLAUDE.md`: the general standards, this project's standards and its rules;
  `docs/RULE_OWNERS.md`: the rules that already have one owner
- `docs/`: design documents, the guides served to agents (`skill.md`, `gm_guide.md`) and the coverage tables
- `/docs` and `/commands` on a running server: every request, built from the code
- The owner's fix plan and bug reports are private: ask the owner for them

---

*This file helps AI agents contribute effectively. Update it when you learn something useful.*
