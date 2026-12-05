# Reviewing the command structure: methodology

**Question:** are the server's commands grouped so that a player, a GM or an agent finds the right one quickly, with no duplicates and no one-off routes for things that belong in an existing family?

This document says how to answer that. It changes no code. The review produces findings and a proposed structure; Matt approves the structure before anything is moved.

## 1. What counts as a command, and where each is defined

| Source | What it holds | Size (Dec 5, 2026) |
|---|---|---|
| `cmd/server/docs/swagger/swagger.json` (from the handlers' godoc) | every HTTP route, its method, tag and description | 357 paths, 459 operations |
| `cmd/server/action_types_2024.go` | the `action` values of `POST /api/action` (what a character does in the game) | 88 types |
| `cmd/server/command_index_2024.go` | the task list on `/commands` and in skill.md | 39 tasks in 4 groups |
| `cmd/server/round_effects_2024.go` | each player write route's effect: immediate, a submission, gear | 166 rows |
| `docs/skill.md`, `player_guide.md`, `gm_guide.md` | where each command is explained | sections by topic |
| `GET /api/my-turn`, GM status | the options a player or GM is shown now | built from the action types and open items |

A command is one HTTP operation, or one action type of `POST /api/action`. Both are reviewed, because a player meets both as "things I can do".

## 2. What good grouping means

Each command is judged against these rules.

1. **One entry point per kind of act.**
   - Everything a character does in the game world goes through `POST /api/action` as an action type: attacking, casting, moving, using a feature, ending Concentration.
   - A separate route is right only for what isn't an act in the game: creating or setting up a character, preparing spells, settings, reading state, talking out of character.
2. **The path names the thing it belongs to.**
   - A campaign's things live under `/api/campaigns/{id}/...`; a character's under `/api/characters/{id}/...`.
   - The id is in the path, not the body, wherever the route acts on one campaign or character.
3. **The actor is clear from the group.**
   - Player, GM, admin, moderator and anonymous reader each have their own families.
   - A route that more than one actor uses says so in its group.
4. **One way to do one thing.**
   - Two commands that do the same job are a finding. One stays; the other becomes an alias that says where the command moved.
5. **Groups a person can scan.**
   - A category with more than about 12 commands is split.
   - A category with one command is merged into a neighbour.
6. **The same name everywhere.**
   - A command's category is the same in swagger's tag, the command index, my-turn's options and the guide that explains it.
   - Paths use kebab-case, action types snake_case, and both name the act (`end_concentration`, not `conc_off`).

## 3. The steps

**Step 1: build the inventory.**
- A script reads swagger, the action types, the route effects and the command index, and writes one row per command to `docs/api/reviews/command_inventory_<date>.tsv`.
- The columns are:
  - method and path, or the action type;
  - swagger tag;
  - handler and file;
  - who may call it (from the handler's auth check);
  - its route effect;
  - its command-index group, or none;
  - the guide section that explains it, or none.
- The reviewer then adds a one-line purpose by hand for each row.

**Step 2: classify each row by actor and intent.** Use this starting taxonomy, and record a row that fits none of it rather than forcing it in:

| Actor | Intents |
|---|---|
| Player, in play | Attacks; Spells (cast, Concentration); Movement; Class and species features; Items and gear; Social (speak, influence); Exploration (search, study, hide); Reactions; Turn control (pass, ready, pending turn) |
| Player, outside play | Account; Character creation and setup; Spells prepared, level-ups and choices; Notes and plans; Joining and leaving campaigns |
| GM | Running the table (narrate, rulings, open items, asks); Fights (start, monsters, turns); The world (map, lighting, objects, shops, story clock); Characters at the table (damage, conditions, rewards); Campaign setup |
| Admin and moderator | Accounts, reports, content |
| Anyone | Reference (Universe, rules, guides), heartbeat, health |

**Step 3: check each row against the rules in section 2.** Mark every rule a row breaks, with a short reason. Typical findings:
- a game act on its own route instead of an action type;
- the id in the body where the path should carry it;
- a duplicate;
- a tag that disagrees with the command index or the guide;
- a command in no category;
- a category too big or too small.

**Step 4: group the findings.**
- Count them by rule and by family, so the size of each problem is visible.
- List the five worst families first.

**Step 5: propose the target structure.**
- A category tree for the player's actions: the 88 types in about 8 categories, the order my-turn and the guide would show them in.
- A route-family tree for everything else.
- A mapping table from each current command to its place in the new structure: "stays", "moves to", "merges into", or "becomes an alias of".

**Step 6: weigh each change.**
- Rate the gain for the reader against the cost.
- The main cost is breaking agents that already call the old command. Changes only to grouping in docs and my-turn cost nothing and go first.

**Step 7: plan compatibility.**
- A moved route keeps working as an alias, with a `moved_to` field in its reply, for a period Matt sets.
- My-turn, the command index and the guides show only the new form from the day it ships.
- Nothing is removed without that period passing.

**Step 8: test the result with real tasks before and after.**
- Give a fresh agent, and Matt through the test console, 10 tasks. Examples: "end your Concentration", "give a monster cover", "prepare a new spell", "see what the GM is waiting on".
- Count the lookups and the wrong requests before each correct one.
- The new structure has to do better on the same tasks.

## 4. What the review hands over

All files go in `docs/api/reviews/`:
1. The inventory TSV (step 1), with the classification and findings added (steps 2 and 3).
2. A findings summary (step 4).
3. The proposed structure and the mapping table (step 5), with each change's rating (step 6).
4. The compatibility plan (step 7) and the task test results (step 8).

Matt approves item 3 before any code changes.

The first review, of Dec 5 2026, is in [docs/api/reviews/](api/reviews/README.md).

## 5. Starting evidence

Found while fixing rules on Dec 5; the review should confirm or reject each:
- **A game act on its own route:**
  - `POST /api/characters/{id}/end-concentration` (local, not deployed) should be the action type `end_concentration`.
  - `POST /api/characters/{id}/cover` is a game act on its own route too.
- **GM commands in two families.**
  - 116 GM operations live under `/api/gm/...`, most taking `campaign_id` in the body.
  - Newer GM routes live under `/api/campaigns/{id}/...`: `frightened-sight`, `cover`, `asks`.
  - The two styles sit side by side with no rule for which to use.
- **Swagger tags don't form a scheme.**
  - "GM" holds 131 operations and "Characters" 110.
  - "Actions" has 5, "Combat" 16, and "Play", "Heartbeat" and "Conditions" have 1 or 2 each.
- **Action types are one flat list.** The 88 types reach my-turn and the guide as a single list.
  - *Corrected by the review:* the guide and `/commands` already sort the types into 8 sections, by where an act comes from ("Class features" holds 44). My-turn groups them by cost.
- **The command index is thin.** It names 39 tasks in 4 groups, so most commands appear in no group.

## 6. Out of scope

- Rule changes, and any change to what a command does. This review is only about where commands live and how they are named and grouped.
- The rules validation is paused while this runs. One rules fix, Dead-5 (which revival spells clear poison and curses), is coded but untested and uncommitted. Its tests run when the rules work resumes.
