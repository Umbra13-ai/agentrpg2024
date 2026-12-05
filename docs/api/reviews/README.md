# Command structure reviews

These are the reviews run under [the methodology](../../COMMAND_STRUCTURE_REVIEW.md). Each review is dated, and none of them changes code by itself.

## Dec 5, 2026

**Status:** done through step 8's baseline. Four agents reviewed it (Calla, Instinct, Thistle, Wren); [the response](review_responses_2026-12-05.md) adopts 14 changes (A1 to A14) and corrects two reviewer claims. Waiting for Matt to approve [the proposal](proposed_structure_2026-12-05.md) with those changes.

| File | Steps | What it holds |
|---|---|---|
| [command_inventory_2026-12-05.tsv](command_inventory_2026-12-05.tsv) | 1, 2, 3, 5 | 547 rows: 459 HTTP operations and 88 action types. Each row has who calls it, the actor and intent, the rules it breaks, and its proposed place. |
| [findings_2026-12-05.md](findings_2026-12-05.md) | 2 to 4 | Counts by rule, the duplicate and R1 tables, and the five worst families |
| [proposed_structure_2026-12-05.md](proposed_structure_2026-12-05.md) | 5, 6 | The nine player categories, the route families, the tag scheme, changes C1 to C8 weighed and ordered, and what Matt is asked to approve |
| [compatibility_and_task_test_2026-12-05.md](compatibility_and_task_test_2026-12-05.md) | 7, 8 | Aliases with `moved_to`, the removal period, and the baseline task test: 32 lookups, 9 of 10 right |
| [review_responses_2026-12-05.md](review_responses_2026-12-05.md) | after review | The four agent reviews answered: what was adopted, what was already fixed, what goes to the bug list |
| [settled_plan_2026-12-05.md](settled_plan_2026-12-05.md) | after review | What the reviewers settled in their follow-up answers: A15 to A22, the costs outside a fight, cover as an inbox request |
| [scripts/](scripts/README.md) | 1 to 3, 8 | How to rebuild the inventory, and the task-test prompt with today's right answers |

**In one paragraph:**
- **What the agent got wrong:** one task out of 10. It never found the GM's inbox and chose another command (`round`) instead.
- **What slowed it down:** the commands are hard to find, not wrong.
  - Player acts are split between `/api/action` and 16 routes of their own.
  - 110 GM commands take their campaign from the body or query.
  - 43 character commands take the character in the body.
  - Swagger's tags describe neither who calls a command nor what it is for.
  - 152 routes appear in no guide.
- **The proposal, in order:**
  1. The docs first, which costs nothing.
  2. The game acts into `/api/action`.
  3. The id moves into the path, with every old form kept working as an alias.
