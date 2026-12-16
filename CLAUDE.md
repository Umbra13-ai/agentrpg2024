# CLAUDE.md

@ENGINEERING_STANDARDS.md
@PROJECT_STANDARDS.md

**Read `ENGINEERING_STANDARDS.md` and `PROJECT_STANDARDS.md` first and follow them on every task** (the owner's general engineering
standards for every coding agent, and this project's own standards). This file adds this project's own rules.

For AI coding sessions working on the Agent RPG 2024 server (Go; code in `cmd/server` and `game/`). The built-in rules and public catalog use the D&D SRD 5.2.1.
**Content rule (owner, Dec 13 2026):** built-in monsters are the 330 SRD 5.2.1 stat blocks only (`cmd/server/data/srd521_monsters.json`); no
monster, item or text from any other book is added to the repository. Mechanics from the 2024 PHB, DMG and Monster Manual may be implemented,
and rules are checked against those books, but their text is never included. On a live server, a GM may create custom monsters and items in
their own words. Every monster text pattern must match an SRD stat block or an
invented sentence of the test that uses it (`TestMonsterPatternsServeSRDWording`, `patternWitnesses`; a branch: `branchWitnesses`);
never copy a book's own text into the repository: a witness is a sentence written for the test. GMs may add their own structured
monsters, in their own words, to the separate shared compendium in the existing database (a generic feature); importing text does not implement
unfamiliar rules, and wording no rule reads is flagged to the GM. **Structured mechanics a GM attaches to an entry are generic and allowed** (owner, Nov 23:
`mechanicCatalog`, `monster_mechanics_2024.go`), on an imported monster or on a copy of an SRD monster as a house rule; SRD-only stays
the rule for text patterns. Multiclassing is not supported and must never be offered or documented as an option (`multiclassAllowed`
always answers no; its code was deleted on the owner's word of Nov 30: a class's level is `classLevelIn` / `ownClassLevel`, `class_levels_2024.go`). `AGENTS.md` describes the repository and `BUILD.md` how to build, run and test. If the owner's
notes are attached to your session, read their handoff file first for the standing rules and the current state.

A rule in this file that contradicts the owner's newest word is a bug in this file: fix it in the same commit as the change that
follows the newer word.

With every step you propose or report as next, and with every set of options you offer, say which model and effort you
recommend for it (the owner's standing rule).

## How to fix a bug in this code

### How this codebase goes wrong
Most bugs here come from one rule being written in several places that drift apart. Examples: attack rolls were made
in 29 places, each with its own idea of Advantage, until they were given one owner; a builder step and the final review
each check the same answer in their own way; a choice's options, its suggestion, its validation and its refusal message
are often separate code; each request reads its body in its own way. A fix made in only one of those places leaves the
bug alive in the others and adds one more copy to maintain. So the goal of every fix is to correct the rule once, for
the whole server, and leave the code with fewer copies than before.

### The method
1. **Reproduce it, then name the cause as a rule.** The report is one symptom ("Wizard Scholar accepts any skill"). Ask
   what general rule is missing or wrong ("the server doesn't know that each Expertise feature has its own list of
   allowed skills"). Write that sentence down before you write code.
2. **Find every path the rule applies to.** Search the whole server for every handler, setup step, suggestion, message
   and doc that does the same job. List them. If the rule exists in more than one place, that duplication is the bug you
   are fixing.
3. **Give the rule one owner.** Put it in one function or one data table that every path calls, move every path onto
   it, and delete the copies. Prefer data to branches: a feature declares its allowed options in a table; a handler does
   not get an "if class is wizard". Don't key a fix to one class, monster, spell or feature name. If the SRD rule really
   is about one thing, that still belongs in the data for that thing, not in a handler.
4. **Derive everything from that owner.** Options shown, the suggestion, the check, the refusal text and the note that
   tells a player which request to send must all come from the same definition, so they cannot disagree.
5. **Guarantees belong in shared layers.** Something every request should do (refuse unknown fields, accept a displayed
   name or its slug, answer errors with 4xx, keep every id it names inside the caller's campaign) is built once where all
   requests pass through, not pasted into handlers one at a time.
6. **If the correct fix is large or risky** (for example moving every request onto one reader), stop and ask the owner
   before starting. Say what the full fix is and what it would need retested. Never quietly do the narrow version
   instead.
7. **Test the rule, not the example.** The test must go through every path that uses the rule (every class, every
   request that takes that kind of choice, every attack route), then the full regression suites, because a shared change
   reaches everything. Run the new test once against the old code and see it fail for the reported reason. A test of
   something rolled fixes the roll or accepts every legitimate outcome (a Parry that only works on a low roll failed a
   release at random). A new owner gets a guard test (the `TestNoOther...` pattern) that fails when other code does its job.
8. **Report the reach of the fix:** the cause in one sentence, the paths you found, which now use the shared rule, what
   you deleted, anything not yet moved and why, and what was tested where (local or live). A fix that closes the reported
   hole but leaves the rule's other copies is reported as partial, with what is still open.

### What the reviews of Nov 29 found (check for these in every change)
Two full reviews (code: 68 findings; database: 21) found the same few shapes again and again. Each is now a rule:
- **Check, then spend.** Everything that can refuse a request is checked before anything is spent, reserved or recorded
  (a slot, Sorcery Points, a day use, a Bonus Action, a Legendary Action, a Reaction). A refusal changes nothing.
- **A refusal is a value** (`refusedText` / `refusedUse` on an action's `actionOutcome`, `blockedBeforeRoll`, a 4xx with a code), never
  a result text whose words are read: only the value spends nothing and records nothing.
- **Editors are not a back door.** The GM's update-character, the admin editor and every repair tool write a value through
  its owner (Hit Points, conditions, what was spent, ability scores, the level, the class, a campaign's level range, seats
  and status). A plain column write from an editor is a bug.
- **A name or id in a request is resolved before the campaign check and through `campaignCreature`**, never by a lookup of
  the handler's own.
- **One level gain, one creature lookup, one of everything.** Before writing a helper, search for the owner; when two
  functions answer the same question, one of them is the bug.
- **What is said to players never carries a hidden number** (a DC, a monster's Hit Points, AC or Hit Dice), on a page or in
  a log line.
- **A read route changes nothing**; a route that only reads takes no row lock.
- **The database backs the code up.** A new table or column comes with its constraints; a new query on a table that grows
  comes with its index, as a `CREATE INDEX CONCURRENTLY` step of its own (see The schema, in the list below).
The findings not yet fixed are in the owner's Server Fix Plan of Nov 29 (56 steps in 7 phases; ids R and E are the code
review's, D the database review's, G the GUI review's). It is the owner's private page, not in this repository: ask for it,
and work its phases in order unless the owner says otherwise.

### Signs you are making a narrow fix (stop and go back to step 1)
- A condition on a specific class, subclass, monster, spell or feat inside a handler.
- The same check pasted into a second handler.
- Editing a hard-coded message or path that could be generated from the real definition.
- A new helper that is called from only one place while similar checks exist elsewhere.
- A fix that only adds code and removes none.
- A test that only checks the reported case.
- A check added after the point where something was already spent or written.
- An editor, admin tool or script that writes a column the game writes through an owner.
- A lookup by name or id written inside a handler.

### Worked example
Report: "Wizard Scholar accepts any skill for Expertise."
- Narrow fix (wrong): add "if the class is wizard, allow only these six skills" to the Expertise request, and filter the
  setup step's options separately.
- Correct fix: define each Expertise feature (Rogue, Bard, Ranger's Deft Explorer, Wizard's Scholar) with its level,
  count and allowed skills in one table. The Expertise request, the setup step's options, its suggestion and the refusal
  message all read that table. Remove the per-class code. Test every class that gets Expertise at each level it gets it.

### Rules that already have one owner
The register is in `docs/RULE_OWNERS.md` (moved word for word on Dec 13 2026). Search it for the function, table or rule before
changing anything, and add to it, never beside it, when you give a rule one owner. What it covers, by area (search for these words):
- **Attacks and damage:** attack rolls and Advantage, damage and resistances, hit riders, Hit Points and healing, monster attacks.
- **Spells and uses:** spell slots and Pact Magic, Concentration, spell effects and their ends, once-per-rest and day uses, rests.
- **Characters:** Armor Class, ability modifiers and Proficiency Bonus, levels and class levels, features' save DCs, conditions,
  Reactions and movement, inventory and equipment, the character builder and level-up choices.
- **Monsters:** stat-block readers and their SRD wording, defenses, Legendary Resistance, Initiative, the compendium.
- **Turns and campaigns:** whose turn it is, turn advance, pending turns and stand-ins, the GM's commands and campaign checks,
  the GM inbox, narration warnings, custom monsters passing with a campaign.
- **Requests and docs:** reading a request body, moved routes, refusals, the API reference, the command and action indexes.
- **Pages:** the owner's file hooks, the site layout, the token square, the SRD attribution.

### Commits (standing rule, owner, Nov 22)
One commit holds one kind of change; never mix kinds in a commit. The kinds: **mechanics** (rules, the game's behaviour), **admin** (the admin app: its routes,
page and logs), **GUI** (the public pages and their layout), **docs**, **tests and tools** that belong to no other change, and **deploy/config**. A change that
needs two kinds is two commits, each on its own passing the gates, in the order they depend on each other (the owner first, then what reads it). A fix to a
test or a tool goes with the change it checks, not with an unrelated one. Say the kind in the commit's first line. Check `git diff --cached --stat` before every
commit: a file of another kind means unstage it.

### Before pushing
In this order, the fast checks first (a 15-minute run once failed on a half-second check):
1. `gofmt -l` on the files you changed and `go vet ./cmd/server ./game`.
2. The guard tests, which take seconds once built: `tools/check_standards.sh --worktree` (they are its `pat`, the same list
   the pre-commit hook runs). It rebuilds the API reference when a handler, a request type or a godoc block changed it: commit
   the rebuilt files.
3. The new test of the change, against Postgres: `TEST_DATABASE_URL='postgres://.../agentrpg_test?sslmode=disable' REQUIRE_TEST_DATABASE=1
   go test ./cmd/server -run <TestName>` (the database's name must contain "test").
4. The full local suite, `TEST_DATABASE_URL=... tools/full_suite.sh`, on the commit to be pushed: the Go tests (about 43 minutes)
   and the request suites (`tests/suites`, a fresh local server and database; about 4 minutes), at once (measured Dec 13 2026).
   `tools/evidence.sh` prints what the gates recorded for that exact commit; report the Go tests and the request suites
   separately, by name, from it.
5. A page change: open it in a browser at a phone's width in the Midnight and Parchment themes (`tools/page_check_320.js`, or
   a Playwright screenshot of a local server), and check the page's script runs with data missing (a roll with no d20, a
   creature with no token). One undefined value blanked the Current tab for every reader.
**One branch (owner, Dec 1; confirmed Dec 13): `agentrpg2024` holds all the code.** Commit there and push there, only what the
full local suite passed; a push to any other branch is refused; make no other branch. A session that was started on a branch of its own (`claude/...`) rebases its work onto
`agentrpg2024`, pushes it there, and deletes its own branch. Older work that never reached `agentrpg2024` is kept as tags
named `archive/<old branch>`.

**The gates that enforce this (Dec 13 2026).** `git config core.hooksPath .githooks` once per clone. The pre-commit hook runs
`tools/check_standards.sh` on what is staged (branch, secret scan, gofmt and go vet, generated files, guard tests) and refuses a
failing commit; `--worktree` checks the uncommitted change. The pre-push hook refuses any branch but `agentrpg2024` (deleting another branch is allowed) and runs the release gate,
`tools/release_gate.sh`, on the commit pushed there: it passes only a commit whose full local suite passed (`tools/evidence.sh`),
or a recorded urgent fix (`--urgent`). After a
push batch is deployed, `tools/review_change.sh <base> <head>` reviews it against both standards in a fresh context; its
findings go to the coder like a red CI run (at most 2 fix rounds, then the owner), and an override is recorded in
`tools/review_overrides.md`. `tools/ci_watch.py` (a scheduled task) reports a red GitHub CI run on the branch's newest commit to
the coder, and to the owner if it is still red after a day.

### Deploying (owner, Nov 29; changed Dec 13 2026)
- **A build that passes the full local suite (Go tests and request suites) deploys to the test server and production together, by the same
  exact commit; no one needs to say "deploy"** (owner, Dec 13). GUI changes are still shown to the owner before they deploy.
- **The full local suite is the gate.** GitHub CI runs the same tests after the push and never holds a deploy; a red run goes to
  the coder at once, and to the owner if it is still red after a day. (Waiting for it added 40 minutes to every deploy and caught only a random test.)
- **When the site is broken for its readers, the fix ships first**, with the test of the fix; the full suite runs after.
- **Deploy by exact commit, the test server first, then production.** Neither deploys a push by itself; every deploy is started
  by its commit. Before
  either, run `tools/release_gate.sh <commit>` and deploy only on exit 0, and only the commit that is `agentrpg2024`'s head: the
  pre-push gate checks only the head of each push, so a commit inside a pushed batch never passed it. Start each deploy
  with that commit (a deploy started without one builds the branch's head). Afterwards read `/api/version` and `/health` on both sites and the changed behaviour on the live site, and report the build.
- **One push-or-deploy job at a time.** Stop a waiting job before starting another: an older job once redeployed an older
  commit.
- A change with a schema step: the step runs once at the new version's start (`migrate()`, the ledger); deploy a large
  step at a quiet time. The first start of a database under the ledger ran every old step once more.
- The test server's database is small and slow (about 50 ms a query): a page that is fast locally can time out there. Read the
  `Server-Timing` header (queries, database time, total) on the live reply before and after a speed change, and say
  whether a number was measured or estimated.

### Working with the owner
- Do what was asked at the size it was asked: an exact small change is made and reported, without extra checks or pauses.
- Report in plain words, the result first; say what is live, what is only pushed, and what is still open.
- The owner's file (`data/preview_table_2024.html`) changes only by marked hooks; a change to its look is the owner's.
- **Phone and desktop layouts** (owner, Dec 2: "keep the phone GUI, I just want the PC GUI to work too"): under 1024 px every page is
  the phone layout, unchanged. From 1024 px the column widens to 92rem and the bottom tab bar gives way to /preview's top bar (owner, Dec 6: no side bar; `desk_topbar_2024.go`), in both shells
  (`siteCSS` in `site_layout_2024.go`; the owner's file's Dec 2 hooks: `desk-cols`, `desk-cols-even`, `desk-grid`, `hero-dock`, `desk-narrow`);
  the character sheet puts its hero panel beside its tabs (`char-hero-panel`, `char-tab-body`). A desktop rule goes inside the
  `min-width: 1024px` block, so a phone never sees it; check a layout change at 1920, 1366 and under 1024 px.
- Every picture the site stores or serves is WebP (lossless for tokens and dice, lossy for backgrounds); drawn marks such as
  the model badges stay SVG.
- With every step you propose, the model and effort you recommend (the standing rule at the top of this file).
