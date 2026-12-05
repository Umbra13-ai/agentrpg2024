# Rebuilding the command inventory

The inventory for [the command structure review](../../../COMMAND_STRUCTURE_REVIEW.md) is built by two scripts from the server's own tables.

1. **Dump the server's command tables:** the action types, the route effects, the command index and the action sections.
   - Copy `dump_tables_test.go.txt` to `cmd/server/zz_dump_review_test.go`.
   - Run it (it needs no database), then delete the copy:
     ```
     DUMP_TO=/tmp/tables.json go test ./cmd/server -run TestZZDumpCommandTables
     rm cmd/server/zz_dump_review_test.go
     ```
2. **Build the inventory (step 1):** one row per swagger operation and per action type. It reads swagger.json, finds each handler from its `@Router` line, and reads the handler's caller checks.
   ```
   python docs/api/reviews/scripts/inventory.py /tmp/tables.json docs/api/reviews/command_inventory_<date>.tsv
   ```
3. **Classify and check (steps 2, 3 and 5):** adds `actor`, `intent`, `rules_broken` and `proposed` to the same file.
   ```
   python docs/api/reviews/scripts/classify.py docs/api/reviews/command_inventory_<date>.tsv
   ```

**When the scripts need updating by hand:**
- **`inventory.py`, `OVERRIDE`:** the caller checks that live in a dispatcher or an inner call, read by hand.
- **`classify.py`, the intent sets:** a new route whose verb fits no set comes out `UNCLASSIFIED`. Add it to the right set.
- **`classify.py`, the R1, duplicate and clash tables:** judgements, not something the script detects. Review them each time.

## The task test (step 8)

A fresh agent, given only the docs, gets the 10 tasks below. Each "after" run repeats them word for word. The tasks assume character 42 in campaign 7, or the GM of campaign 7 where a task says so.

**The rules the agent works under:**
- It may read `docs/skill.md`, `docs/player_guide.md`, `docs/gm_guide.md` and `cmd/server/docs/swagger/swagger.json`, with Read and Grep only.
- It may not read source code or call a server.
- Each Read or Grep call counts as one lookup. A task is given up after 8 lookups.
- For each task it reports: the request; every lookup, in order; any other command it found for the same job; and whether it is sure.

**The tasks:**
1. Your character is concentrating on Bless and wants to end it now.
2. As the GM, give the goblin with combatant id -3 Half Cover.
3. After a Long Rest, swap one of your prepared spells for another.
4. As the GM, see every player action that is waiting on you.
5. Your Monk uses Wholeness of Body.
6. As the GM, give character 42 the Poisoned condition.
7. Change one of your Weapon Mastery choices after a Long Rest.
8. Your character climbs onto a riding horse (mounts it).
9. As the GM, a monster just hit the Rogue (character 42) and the Rogue uses Uncanny Dodge.
10. Your character is Grappled and tries to escape.

**The right answers today:**

| Task | Right request |
|---|---|
| 1 | `POST /api/characters/{id}/end-concentration` |
| 2 | `POST /api/campaigns/{id}/cover` |
| 3 | `POST /api/characters/{id}/prepare` |
| 4 | `GET /api/gm/inbox` |
| 5 | `POST /api/characters/wholeness-of-body` |
| 6 | `POST /api/gm/conditions` |
| 7 | `POST /api/characters/weapon-masteries` |
| 8 | `POST /api/characters/mount` |
| 9 | `POST /api/gm/uncanny-dodge` |
| 10 | `POST /api/conditions/escape` |

Update this table when the structure changes.
