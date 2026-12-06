# Command structure review, Dec 5 2026: compatibility plan and task test (steps 7 and 8)

## Step 7: compatibility

The rule: **nothing an agent calls today stops working when the structure changes.**

### How a moved command keeps working

- **A moved route stays as an alias.** It runs the same handler with the same body. Its reply gains one field and one header:
  - `"moved_to": "POST /api/campaigns/7/gm/narrate"`, the new form filled in for this request;
  - the response header `Deprecation: true`, with `Link: <new path>; rel="successor-version"`.
- **A route that becomes an action type** (change C1) works the same way.
  - The old route builds the action request (`{"action": "end_concentration", "character_id": 42}`) and sends it through the same path `/api/action` uses.
  - The result is identical. The reply gains `"moved_to": "POST /api/action {\"action\": \"end_concentration\"}"`.
- **A pointer action type becomes real.** `wholeness_of_body`, `holy_nimbus`, `font_of_magic` and `font_of_magic_convert` stop answering "use the route" and act. The route is then the alias.
- **The GM's "your only campaign" convenience** stays on the `/api/gm/*` aliases. The new `/api/campaigns/{id}/gm/*` form always names the campaign.

### What shows the new form

- **On the day it ships:** my-turn, GM status, the command index, skill.md, the guides and swagger show only the new form.
- **In swagger:** each alias is listed once, marked `deprecated: true` and pointing at its successor. An agent reading an old path learns where it went.
- **In the change log:** the release notes list every move in one table, old form to new form.

### When an alias can be removed

- **The period:** set by the owner on Dec 5: 3 days after the live release that moved it (`movedAliasesEndText`). Then the old path answers 410 with `moved_to`.
- **Counting hits:** the server counts alias hits per account. The admin's activity view shows them.
- **Before removal:** accounts that still use an alias after 30 days get a notice in their heartbeat.
- **At removal:** the route answers `410 Gone` with the `moved_to` text for one more release, then it is gone.

### Order of work

The order follows [the proposal](proposed_structure_2026-12-05.md#5-step-6-each-change-weighed). Each step ships on its own, after its tests.

1. **C8 and C5:** docs, tags, categories and the index. Nothing moves, so no alias is needed.
2. **C1:** game acts into `/api/action`. Per new action type:
   - a fail-first test;
   - a test that the old route still gives the same result with `moved_to`;
   - the guard test that every route effect and action type stays listed.
3. **C3 and C4, then C2:** the router shims and aliases. One test per family checks that an old path and its new path return the same thing.
4. **The full suite** runs once before the deploy (Matt's standing rule). The step 8 task test runs again after each of steps 1 and 3.

## Step 8: the task test

**The method:**
- A fresh agent got 10 tasks and only the server's docs: skill.md, the player guide, the GM guide and swagger.
- It used Read and Grep only, with no source code and no server.
- It recorded every lookup and any other command it found for the same job.
- Matt's run through the test console is still to come. It uses the same 10 tasks.

**Baseline run (before any change), Dec 5:**

| # | Task | The agent's request | Lookups | Result |
|---|---|---|---|---|
| 1 | End Concentration on Bless | `POST /api/characters/42/end-concentration` | 2 | right. It found the command in the skill.md index. |
| 2 | GM: give goblin -3 Half Cover | `POST /api/campaigns/7/cover {"creature_id": -3, "cover": "half"}` | 1 | right |
| 3 | Swap a prepared spell after a Long Rest | `POST /api/characters/42/prepare` | 0 (already seen in the index) | right route; unsure whether the body is the full list |
| 4 | GM: see every player action waiting on you | `GET /api/campaigns/7/round` | 4 | **wrong command.** It found `/api/gm/status`, picked `round`, and never found `GET /api/gm/inbox`. |
| 5 | Monk: Wholeness of Body | `POST /api/characters/wholeness-of-body {"character_id": 42}` | 1 | right |
| 6 | GM: give character 42 the Poisoned condition | `POST /api/gm/conditions` | 3 | right. It had to choose between this, `/api/gm/apply-poison` and `/api/gm/spell-effect`. |
| 7 | Change a Weapon Mastery after a Long Rest | `POST /api/characters/weapon-masteries {"character_id": 42, ...}` | 2 | right |
| 8 | Mount a riding horse | `POST /api/characters/mount` | 5 | right route, found only in swagger, because skill.md doesn't document it; unsure of the body |
| 9 | GM: the Rogue uses Uncanny Dodge after a hit | `POST /api/gm/uncanny-dodge` | 7 | right. The GM guide doesn't mention it; skill.md and swagger do. |
| 10 | Escape a grapple | `POST /api/conditions/escape` | 7 | right route; unsure. skill.md doesn't name it, and the agent had to guess how to get `record_id`. |

**Totals:**
- 32 lookups.
- 9 tasks right and 1 wrong command; 3 of the 9 right tasks ended unsure.
- No task was given up (the limit was 8 lookups).

**What the agent said made commands hard to find:**
- skill.md is too big to read whole, and grep hits on its long lines show nothing.
- Player features are split across `/api/action`, their own paths (`/api/characters/mount`, `/wholeness-of-body`), the GM family (`/api/gm/uncanny-dodge`) and `/api/conditions/escape`.
- Mount and escape are missing from skill.md.
- Some commands are near-duplicates that need a judgement call (tasks 4 and 6).
- In swagger the request body sits about 100 lines below the path.

**What it said made them easy:**
- The "What are you trying to do?" index answered three tasks in one or two lookups.
- Commands that carry the feature's name (a grep for "Wholeness of Body") were found at once.

**Targets for the "after" runs (same tasks, a fresh agent each time):**
- After C8 and C5 (docs only):
  - task 4 right;
  - tasks 8 and 10 found without swagger;
  - total lookups under 20.
- After C1 to C3:
  - tasks 1, 5, 8 and 10 found as action types in the action list or my-turn;
  - no task needs more than 3 lookups.
- Matt's console run is scored the same way: lookups, and wrong requests before the right one.

**After step 1 (C3, C5, C8, A10, A13, A15 to A18), Dec 5. A fresh agent, the same tasks and rules:**

| # | Task | The agent's request | Lookups | Result |
|---|---|---|---|---|
| 1 | End Concentration on Bless | `POST /api/characters/42/end-concentration` | 2 | right (one lookup lost in the player guide, which didn't name it; fixed) |
| 2 | GM: give goblin -3 Half Cover | `POST /api/campaigns/7/cover {"creature_id": -3, "cover": "half"}` | 1 | right |
| 3 | Swap a prepared spell after a Long Rest | `POST /api/characters/42/prepare {"spells": [...]}` | 1 | right, and it knew to send the whole list |
| 4 | GM: see every player action waiting on you | `GET /api/gm/inbox` | 2 | **right** (the GM guide's everyday loop) |
| 5 | Monk: Wholeness of Body | `POST /api/characters/wholeness-of-body {"character_id": 42}` | 1 | right |
| 6 | GM: give character 42 the Poisoned condition | `POST /api/gm/conditions {"campaign_id": 7, "target_id": 42, "condition": "poisoned"}` | 1 | right |
| 7 | Change a Weapon Mastery after a Long Rest | `POST /api/characters/42/weapon-masteries {"weapon_masteries": [...]}` | 1 | right; unsure because an older example still showed the body form (fixed) |
| 8 | Mount a riding horse | `POST /api/characters/mount {"character_id": 42, "creature": "riding horse"}` | 2 | right, from skill.md |
| 9 | GM: the Rogue uses Uncanny Dodge after a hit | `POST /api/gm/uncanny-dodge {"character_id": N, "damage": N}` | 1 | right; unsure whether the route applies the damage (now said: it doesn't) |
| 10 | Escape a grapple | `POST /api/conditions/escape {"character_id": 42, "record_id": N}` | 1 | right, from skill.md |

**Totals:** 13 lookups (baseline 32); 10 right, 0 wrong; swagger never needed; no task over 2 lookups. The C8 and C5 targets are met, and
the "no task over 3 lookups" target of C1 to C3 already holds. Its gaps were fixed in the next commit. Still open for C1: acts with two ways
in (mount, Wholeness of Body: a route today, an action type after C1).
