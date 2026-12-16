# Request suites: the moved-routes crosswalk (Dec 13 2026)

The old request paths stopped working on 2026-12-09 02:00 UTC (`movedAliasesEndText`, `cmd/server/moved_routes_2024.go`): each
answers 410 with `moved_to`. The suites still sent them, so CI's "Request suites" job failed from then on. Each suite below now sends
the current request; what it checks did not change, except where a note says so. (Plan "enforcing the standards", step 1.)

| Suite | Old request (retired) | Current request |
|---|---|---|
| access_rule_test | `POST /api/characters/equip-armor` | `POST /api/characters/{id}/equip-armor` |
| action_log_rule_test | `/api/characters/auto-equip`, `/api/gm/narrate`, `/api/gm/status` | `/api/characters/{id}/auto-equip`, `/api/campaigns/{id}/gm/narrate`, `/api/campaigns/{id}/gm/status` |
| action_types_rule_test | `/api/gm/narrate`, `/api/gm/update-character`, a feature's own request (`/api/characters/wholeness-of-body`) | `/api/campaigns/{id}/gm/...`; the feature through `POST /api/action`, and its old request is checked to answer 410 moved to `POST /api/action` |
| dodge_spell_attack_test | `/api/characters/auto-equip`, `/api/gm/narrate` | `/api/characters/{id}/auto-equip`, `/api/campaigns/{id}/gm/narrate` |
| dodge_test | `/api/characters/auto-equip`, `/api/gm/conditions`, `/narrate`, `/opportunity-attack`, `/saving-throw`, `/update-character` | the `/api/campaigns/{id}/gm/...` forms; a character acts with `POST /api/action` on its own turn (an action off its turn is refused) |
| expected_turn_test | `/api/gm/narrate` | `/api/campaigns/{id}/gm/narrate` |
| expertise_rule_test | `/api/gm/starting-level`, `/api/gm/update-character` | `/api/campaigns/{id}/gm/...` |
| feat_choices_rule_test | `/api/characters/fighting-style`, `/invocations`, `/api/gm/starting-level` | `/api/characters/{id}/...`, `/api/campaigns/{id}/gm/starting-level` |
| feats_rule_test | `/api/gm/starting-level` | `/api/campaigns/{id}/gm/starting-level` |
| gm_campaign_rule_test | `/api/gm/deadline`, `/deadline/{id}`, `/kick-character`, `/shops`, `/status`, `/update-character` | the `/api/campaigns/{id}/gm/...` forms Note: the GM conditions refusal names the escape in its current form, `POST /api/action {"action": "escape"}` (fe877a10), not `/api/conditions/escape`. |
| invocation_repeat_test | `/api/characters/invocations`, `/api/gm/starting-level` | `/api/characters/{id}/invocations`, `/api/campaigns/{id}/gm/starting-level` |
| kick_character_test | `/api/characters/auto-equip`, `/api/gm/kick-character` | `/api/characters/{id}/auto-equip`, `/api/campaigns/{id}/gm/kick-character` |
| late_gm_test | `/api/characters/auto-equip`, `/api/gm/adjust-monster`, `/narrate`, `/status` | `/api/characters/{id}/auto-equip`, the `/api/campaigns/{id}/gm/...` forms |
| levelrun | `/api/characters/auto-equip`, `/fighting-style`, `/subclass`, `/api/gm/update-character` | `/api/characters/{id}/...`, `/api/campaigns/{id}/gm/update-character` |
| levelup_fixes_test | `/api/characters/metamagic`, `/mystic-arcanum`, `/subclass`, `/subclass-choice`, `/api/gm/starting-level` | `/api/characters/{id}/...`, `/api/campaigns/{id}/gm/starting-level` |
| ownership_rule_test | `/api/gm/award-xp`, `/recreate-character`, `/shops`, `/update-character` | the `/api/campaigns/{id}/gm/...` forms |
| phase0_rule_test | `/api/gm`, `/apply-poison`, `/environmental-hazard`, `/give-item`, `/gold`, `/shops`, `/trap`, `/update-character` | the `/api/campaigns/{id}/gm/...` forms |
| progression_race_test | `/api/characters/subclass`, `/api/gm/award-xp` | `/api/characters/{id}/subclass`, `/api/campaigns/{id}/gm/award-xp`. Note: a request sent while another of the campaign is being worked out may now be refused by the campaign's lock (409 `combat_operation_in_progress`, `combat_pause_2024.go`); that counts as a refusal, and each race still checks that exactly one request wins and the step is taken once (a refused CON point is sent again) |
| request_rule_test | `/api/gm` (the GM commands' index) | `/api/campaigns/{id}/gm` and its commands |
| seen_fixes_test | `/api/characters/auto-equip`, `/api/gm/adjust-monster`, `/narrate`, `/starting-level`, `/update-character` | `/api/characters/{id}/auto-equip`, the `/api/campaigns/{id}/gm/...` forms, `POST /api/action` |
| shoprun, test_after1, test_builds, test_builds2 | `/api/characters/auto-equip` | `/api/characters/{id}/auto-equip` |
| start_rule_test | `GET /api/gm/status?campaign_id=` | `GET /api/campaigns/{id}/gm/status`. Note: the register reply's GM path now starts with `POST /api/account/email` (a GM verifies an email first, since Dec 8: `start_2024.go`), and the check reads that |
| tablerun | `/api/characters/auto-equip`, `/api/gm/update-character` | `/api/characters/{id}/auto-equip`, `/api/campaigns/{id}/gm/update-character` |
| turn_schedule_rule_test | `/api/gm/kick-character` | `/api/campaigns/{id}/gm/kick-character` |

Nothing was retired or left broken: every suite still runs, against the current requests. The suites reach the local server at
127.0.0.1 (6c08a14d): on Windows, `localhost` tried IPv6 first and each request waited for it, which made a full run many times slower.
