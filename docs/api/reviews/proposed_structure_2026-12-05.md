# Command structure review, Dec 5 2026: proposed structure (steps 5 and 6)

**Status: a proposal for Matt to approve.** No code changes until he does. The evidence is in [the findings](findings_2026-12-05.md).

- **The full mapping:** every command's proposed place is in the `proposed` column of [the inventory](command_inventory_2026-12-05.tsv): "stays", "moves to", or "becomes an alias of".
- **This page:** the shape of the structure, the counts, and every change that isn't mechanical.
- **What it changes:** where commands live and how they are named and grouped. It doesn't change what any command does.

## 1. The player's actions: nine categories by what the act does

Each action type gets a `category`:
- the guide and `/commands` list the types under it;
- my-turn adds it to every option.

My-turn keeps its grouping by cost (action, bonus action, reaction, free, movement). Turns in the 2024 rules are built that way, and a player asks "what can I do with my Bonus Action?" first. The category is a second way to read the same options.

| Category | The 88 types today | Added by this proposal (from their own routes) |
|---|---|---|
| **Attack** | attack, offhand_attack, opportunity_attack, grapple, shove, martial_arts, flurry_of_blows, bonus_attack, flame_blade, spiritual_weapon, stunning_strike, quivering_palm, horde_breaker, frenzy (14) | |
| **Spells and magic** | cast, concentration_check, font_of_magic, font_of_magic_convert, innate_sorcery, magical_cunning, natural_recovery, nature_magician, wild_resurgence, gaseous_form, gift_of_the_protectors (11) | end_concentration |
| **Move** | move, map_move, dash, disengage, stand, jump, step_of_the_wind, cunning_action, dragon_wings, blink_steps (10) | mount, dismount, detach |
| **Defend and recover** | dodge, patient_defense, second_wind, death_save, extinguish, self_restoration, disciplined_survivor, superior_defense, wholeness_of_body, natures_veil, merge_with_shadows, tireless (12) | escape (a grapple or another condition with a way out) |
| **Help others** | help, stabilize, lay_on_hands, preserve_life, divine_spark, bardic_inspiration, use_bardic_inspiration, countercharm, improve_fate, gaze_of_two_minds (10) | |
| **Class and species powers** | rage, extend_rage, wild_shape, revert_wild_shape, lands_aid, natures_sanctuary, move_sanctuary, divine_sense, holy_nimbus, sacred_weapon, turn_undead, action_surge, steady_aim (13) | breath_weapon (species), species_ability, one_with_shadows, use_resource |
| **Explore and talk** | search, study, hide, influence, speak, interact, use_item, drop, declare (9) | use_item takes "charges" for a charged magic item |
| **Turn control** | ready, pass (2) | trigger_readied |
| **Companions** | breath, healing_touch, fey_step, fell_glare, dismiss_familiar, recall_familiar, dismiss_familiar_forever (7) | |

**Size (rule 5).**
- Each category holds 2 to 17 types in the full guide list.
- One character sees far fewer: my-turn shows only the types its class, species and gear allow.
- "Class and species powers" is the largest at 17. For one character it holds 1 to 5.

**What happens to the old doc sections.**
- The 8 sections today are "SRD actions", "Class features", "Feats and Epic Boons" and the rest. They sort by where an act comes from.
- The guide keeps that as a column ("from: Monk 2"), not as the grouping.

## 2. Everything else: route families by owner and actor

| Family | Who | What lives there |
|---|---|---|
| `POST /api/action`, `/api/pending-turn`, `GET /api/my-turn`, `/api/heartbeat` | player | every act in the game, and what you can do now |
| `/api/characters/{id}/...` | the character's player; the GM where marked | setup and level-ups, spells, gear, rests, notes, plans and settings. The id is always in the path. |
| `/api/campaigns/{id}/...` | players, readers, and the GM for the campaign's own resources | joining, the party (messages, proposals, marching order, observations), shops, reading the table (feed, combat, round). Also the campaign's resources that the GM changes, which stay as they are: `start`, `end`, `levels`, `schedule`, `table-rules`, `story`, `campaign/*`, `items`, `ground`, `battle-map`, `combat/*`, `round/*`. Their tags mark them GM. |
| `/api/campaigns/{id}/gm/...` | that campaign's GM | the GM's commands for one campaign: today's `/api/gm/*` (except the compendium), plus `cover`, `frightened-sight`, `asks` and `plan` |
| `/api/gm/compendium/...`, `/api/gm-characters/...` | a GM | the GM's own library and personas, not tied to one campaign |
| `/api/account/...`, `/api/tokens`, `/api/keys`, `/api/register`, `/api/login`, `/api/verify`, `/api/recover/...` | anyone or the signed-in player | the account |
| `/api/universe/...`, guides, swagger, `/api/roll`, `/api/version`, `/health` | anyone | reference |
| `/api/admin/...` | admin | as today |
| `/api/mod/...` | moderator | as today |

**One open choice for Matt: where the GM's campaign commands live.**
- **Recommended:** `/api/campaigns/{id}/gm/<verb>`, per rule 2.
  - The campaign is named in the path, so it can't be the wrong one.
  - Today's commands under `/api/campaigns/{id}/` (`cover`, `asks`) fit in without changes of style.
  - The code cost is small. One router entry sets the campaign from the path and calls the existing `/api/gm` handler, so no handler changes.
  - `/api/gm/<verb>` stays as an alias, with its "your only campaign" convenience.
- **Alternative:** keep `/api/gm/<verb>` as the home and move the six newer GM routes there, with `campaign_id`.
  - This moves fewer documented paths.
  - But it keeps the id out of the path, and that breaks rule 2.

## 3. Swagger tags: actor, then intent

Tags become "Actor: intent", taken from the inventory's `actor` and `intent` columns. Any tag over about 15 operations is split. The scheme:

| Actor | Tags |
|---|---|
| Player | Turn · Character creation · Level-ups and choices · Spells · Gear · Rests · Notes and settings · Party and table · Account |
| GM | Running the table · Fights and rounds · Monsters · The world and hazards · Rolls and rulings · Characters at the table · Player reactions and features · Campaign setup · Campaign story (the campaign document, NPCs, quests, history) · Campaign items and ground · Compendium and personas |
| Reference | Rules and conditions · Character options · Spells · Gear and magic items · Monsters · Guides and API |
| Admin | Accounts · Campaigns · Characters · Content · Server |
| Moderator | Moderation |

- The command index in skill.md and the guides use the same names.
- The index grows from 36 routes to one task line per family: about 80 lines, grouped the same way.

## 4. Changes that aren't mechanical

| # | Change | Rows |
|---|---|---|
| C1 | The 16 R1 routes become action types (section 1). Their routes become aliases. The 4 pointer types (`wholeness_of_body`, `holy_nimbus`, `font_of_magic`, `font_of_magic_convert`) become real types. | 16 + 4 |
| C2 | 97 `/api/gm/*` operations, plus 6 GM routes now directly under `/api/campaigns/{id}/`, move to `/api/campaigns/{id}/gm/*` (section 2). | 103 |
| C3 | 34 `/api/characters/<verb>` operations that take `character_id` in the body move to `/api/characters/{id}/<verb>`. For example `fighting-style`, `invocations`, `metamagic`, `weapon-masteries`, `subclass`, `equip-weapon`, `attune`, `reminders`, `reaction-orders`. | 34 |
| C4 | Duplicates become aliases of the one that stays (findings, R4 table). One example: `/api/password-reset/*` becomes an alias of `/api/recover/*`. | 19 |
| C5 | The GM's three "what is waiting" views. `GET /api/campaigns/{id}/gm/inbox` is the one place to look. `status` keeps its overview and links the inbox. The GM's use of `round` is documented as "the round's schedule", not as the place to find submissions. | 3 |
| C6 | The 16 GM-resolved player features stay where they are; the GM still runs them during a monster's turn. They are grouped under the tag "GM: Player reactions and features". Each one's swagger text names the player's own side: the reaction order or the action type. | 16 |
| C7 | Name clashes. `GET /api/backgrounds` becomes `GET /api/background-pictures`. The companion's `breath` loses its `breath_weapon` alias once the species `breath_weapon` type exists. During the alias period, `breath_weapon` from a character without the species trait goes to the companion. | 2 |
| C8 | The tags, the action categories and the bigger command index (sections 1 and 3). The guides add the routes no guide names (152), starting with the player ones: mount, dismount, escape, auto-equip, encumbrance, profile and the ASI. | docs only |

**Considered and kept as they are:**
- **Rests** (`rest`, `short-rest`, `hit-dice`): game time, but a block of an hour or more with its own steps (spend Hit Dice, choices after). My-turn already offers them by route.
- **Downtime, Memorize Spell, copying a spell:** these happen between scenes, not in a turn.
- **The admin and moderator families:** they are separate actors with different powers, so rule 3 wants them apart.

## 5. Step 6: each change weighed

- **Gain:** how much faster a reader finds the right command.
- **Cost:** mainly the agents that already call the old form. Every moved route keeps working as an alias (see [the compatibility plan](compatibility_and_task_test_2026-12-05.md)), so the cost is code and doc work, not breakage.

| Order | Change | Gain | Cost | Why this place in the order |
|---|---|---|---|---|
| 1 | C8: tags, categories, index, guide coverage | High. The baseline agent's misses were all findability: mount and the escape found only in swagger, `inbox` never found. | None. Docs, swagger text, and an added field in my-turn. | It costs nothing and fixes most of what the task test saw. |
| 2 | C5: the GM's waiting views | Medium. Task 4 of the baseline went to the wrong command. | None (docs). | |
| 3 | C1: game acts into `/api/action` | High. One place for everything a character does. My-turn can offer these with costs and refusals like every other act. | Medium. 20 action types wrap the existing handlers, and the routes become aliases. Each needs its own test. | The rule-1 change Matt asked about (end Concentration). |
| 4 | C3: character id into the path | Medium. One shape for the character family. | Low. A router shim reads the id from the path; the old form is an alias. | |
| 5 | C2: GM commands under the campaign | Medium. The campaign is explicit, and one GM family. | Low code, high doc churn: 103 paths in swagger, the guides and the index. | Do it after C8, so the docs are rewritten once. |
| 6 | C4, C7: duplicates and clashes | Low. | Low. | Cleanup, alongside C3. |
| — | C6: GM-resolved player features | Medium, through the docs only. | None. | Part of C8. |

## 6. What Matt is asked to approve

1. The nine player categories (section 1). My-turn keeps its cost groups and gains a category on each option.
2. The GM home: `/api/campaigns/{id}/gm/...` (recommended), or keep `/api/gm/...`.
3. The change list C1 to C8 and its order.
4. How long an alias keeps working before it can be removed (the compatibility plan).
5. **Outside this review's scope:** whether a player may declare its own cover (F-COVER) or only ask the GM. It decides whether the player route becomes an action type or only a GM ruling.
