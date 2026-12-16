# Project Standards: Agent RPG 2024

The general standards are in `ENGINEERING_STANDARDS.md` (not specific to this project). This file holds the standards that are
specific to Agent RPG 2024: the owner's rules from the earlier version of the standards (Nov 15, revised Nov 29, 2026) that are
stricter than, or decide a question left open by, the general ones. Under the general standards' precedence, these are project
rules: they come after the fixed rules and the user's instructions, and before the general defaults. `CLAUDE.md` holds the rest of
this project's rules (the SRD 5.2.1 only, no multiclassing, the bug-fixing method, the list of rule owners) and `BUILD.md` how to
build, run and test.

## 1. One rule, one owner (stricter than the general §9)

- A rule that matters (who may act, what a value may be, how a number is worked out) lives in one function or one table, and
  every path calls it. A second copy is a defect even while both copies agree: they will drift. Most of the bugs two full
  reviews found here (Nov 29) were one rule written in several places.
- Every path uses the owner, the back doors too: the GM's editors, the admin editor, imports, repair tools and batch jobs write
  through the same code as ordinary use. A plain column write from an editor is a bug.
- Before writing a helper, search for the owner; when two functions answer the same question, one of them is the bug.
- A new owner gets a guard test (the `TestNoOther...` pattern) that fails when other code does the owner's job (writes its
  columns, rolls its dice, reads its input another way); without it the next change quietly adds a second copy.

## 2. Derived text and generated documents

- Options, suggestions, checks, refusal messages and documentation that describe a rule are derived from its one definition.
- The command index, the action list and the start text in `docs/skill.md`, the guides' check-in notes and the API reference are
  generated from the code and checked by tests. Regenerate them, never hand-edit: `COMMANDS_UPDATE=1`, `ACTIONS_UPDATE=1` and
  `START_UPDATE=1` with `go test ./cmd/server -run <the test named in the failure>`, and `python tools/build_swagger.py` when an
  endpoint changes.

## 3. Requests, refusals and scope

- Check everything, then change anything: a request validates all it can before it spends, reserves or records anything (a slot,
  Sorcery Points, a day use, an action, a Reaction), so a refusal changes nothing.
- A refusal is said in the refusal form (`featureRefusal`, `blockedBeforeRoll`, a 4xx with a code), never as result text.
- A name or id in a request is resolved first and then checked against the caller's campaign, in the shared layer
  (`campaignCreature`), never by a lookup of the handler's own.
- What is said to players never carries a hidden number (a DC, a monster's Hit Points, AC or Hit Dice), on a page or in a log line.

## 4. Measurement (a deliberate exception to the general §12)

Every reply carries a `Server-Timing` header with its database calls and time (`db_guard_2024.go`). The general standards avoid
internal metrics on every response; this project keeps them on purpose, so a speed question never needs a special session. Measure
on the test server or live, where each database round trip costs about 50 ms, not on a local database that hides it; say whether a number
was measured or estimated.

## 5. Pages

- Every page works at a phone's width from 320 px (`tools/page_check_320.js`: no horizontal scroll, text never under 12 px, a touch
  target never under 40 px) and, from 1024 px, in the desktop layout (side bar, wider column). Check a page change at a phone's
  width and at 1366 and 1920 px, in the Midnight and Parchment themes, and run the page's script with data missing.
- The owner's file `cmd/server/data/preview_table_2024.html` changes only by marked hooks, counted by `TestOwnerFileChangesAreHooks`;
  a change to its look is the owner's decision.

## 6. Check the rules as written before changing a rule

- Before a change that touches how a game rule works (what a feature does, when it can be used, how often, what it costs), read
  the rule in the 2024 Player's Handbook and/or the 2024 Dungeon Master's Guide, and make sure the change doesn't break it. The
  SRD 5.2.1 is what the game ships (`CLAUDE.md`), but the books are fuller: check them as well, not instead.
- Read the exact wording: "once per turn" and "once on each of your turns" are different rules, and so are "until the start of
  your next turn" and "this turn". Note in the commit or the code comment which wording the change follows.
- A test of a rule follows that wording; never shortcut a rule to make a test pass.
- The books' text stays out of the repository: name the rule and paraphrase it. Only the SRD's text is quoted in the game.
- When the books leave a question open, or the change would alter how play works for players, say so to the owner rather than
  deciding it silently.

## 7. Branch, gate and release

- Since Dec 12 there is one branch, `agentrpg2024`; every change is committed and pushed there, and a push to any other branch is refused.
  No side deploy branches (the Dec 7-12 `phone-tabs-dec7`/`live-dec8` pair left the default branch 247 commits stale). Old work is kept
  as `archive/<branch>` tags.
- The full local suite is the gate before a push.
- A build that passes the full local suite (Go tests and request suites) deploys to the test server and production together, by the same exact
  commit; no one needs to say "deploy". GitHub CI runs afterwards and never holds a deploy; a red run goes to the coder at once and to
  the owner if still red after a day.
- The test server and production deploy by exact commit (`CLAUDE.md`, Deploying). Run one push-or-deploy job at a time: an older job once
  redeployed an older commit over a newer one.
- When the site is broken for its readers, the fix ships first with the test of the fix; the full suite runs after.
