package main

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"
)

// The schema: every table, column and index the server uses is made here, at start, before the server answers a request,
// and never by a request (audit AUD-11: about 130 ALTER TABLE / CREATE statements ran inside handlers, GET /api/my-turn
// among them; each ALTER takes an ACCESS EXCLUSIVE lock on its table even when the column exists, so one open transaction
// queued every request behind it).
//
// schemaSteps is the one list, run in order by migrate() (migrate_ledger_2024.go): a start runs the steps the database's ledger
// (schema_steps_done) doesn't record, each in its own transaction with short lock waits; an index on a table that grows is a step of
// its own, CREATE INDEX CONCURRENTLY IF NOT EXISTS, built without blocking writes. Each step is still idempotent (IF NOT EXISTS, or a
// DO block that checks first), so a database the ledger has never seen runs them all once. A step's text is what the ledger knows it
// by: editing a step runs it again.
// A new column or table is one more step at the end of the list, named by the file whose feature needs it; the code that reads
// it never creates it. A failed step fails the start (main.go retries, then refuses to serve).
// TestNoSchemaChangeOutsideTheMigrations checks the source; the checked driver logs "schema change outside startup" if a
// statement like these is sent once the server is serving (db_guard_2024.go).

// schemaStep is one statement of the schema and the file whose feature needs it.
type schemaStep struct {
	feature string
	sql     string
}

var schemaSteps = []schemaStep{
	// 2024 calls it species: rename the old characters.race column once (no-op when it is already species)
	{"database_init.go", `DO $$ BEGIN
		IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'characters' AND column_name = 'race')
		   AND NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = 'characters' AND column_name = 'species') THEN
			ALTER TABLE characters RENAME COLUMN race TO species;
		END IF;
	END $$`},
	{"database_init.go", `DROP TABLE IF EXISTS races`},
	{"database_init.go", `DROP TABLE IF EXISTS traits`}, // the species traits come from data/srd521_origins.json
	{"database_init.go", baseSchema},
	{"admin_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMP`},
	{"admin_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS deleted_owner INTEGER`},
	{"admin_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS deleted_name TEXT`},
	{"admin_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS deleted_lobby INTEGER`},
	{"admin_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS deleted_by TEXT`},
	{"admin_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMP`},
	{"admin_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS deleted_dm INTEGER`},
	{"admin_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS deleted_status TEXT`},
	{"admin_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS deleted_members JSONB`},
	{"admin_hidden_text_2024.go", `CREATE TABLE IF NOT EXISTS hidden_texts (
			id SERIAL PRIMARY KEY,
			kind TEXT NOT NULL,
			row_id INTEGER NOT NULL,
			lobby_id INTEGER,
			original JSONB NOT NULL,
			reason TEXT NOT NULL,
			hidden_by TEXT NOT NULL,
			hidden_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			shown_by TEXT,
			shown_at TIMESTAMPTZ,
			show_reason TEXT
		)`},
	{"admin_hidden_text_2024.go", `CREATE UNIQUE INDEX IF NOT EXISTS hidden_texts_one_open ON hidden_texts (kind, row_id) WHERE shown_at IS NULL`},
	{"admin_2024.go", `CREATE TABLE IF NOT EXISTS admin_changes (
			id SERIAL PRIMARY KEY,
			at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			kind TEXT NOT NULL,
			row_id INTEGER NOT NULL,
			field TEXT NOT NULL,
			old_value TEXT,
			new_value TEXT,
			by_whom TEXT NOT NULL,
			note TEXT DEFAULT ''
		)`},
	{"item_catalog.go", `CREATE TABLE IF NOT EXISTS items (
			id SERIAL PRIMARY KEY,
			category VARCHAR(20) NOT NULL,
			slug VARCHAR(100) NOT NULL,
			name VARCHAR(120) NOT NULL,
			ruleset VARCHAR(10) NOT NULL DEFAULT '2024',
			source VARCHAR(60) NOT NULL DEFAULT 'SRD 5.2.1',
			cost_gp DECIMAL(10,2),
			cost_text VARCHAR(30),
			weight_lb DECIMAL(7,2),
			data JSONB DEFAULT '{}',
			UNIQUE (category, slug, ruleset)
		)`},
	{"condition_records.go", `CREATE TABLE IF NOT EXISTS condition_records (
			id SERIAL PRIMARY KEY,
			lobby_id INTEGER NOT NULL,
			target_id INTEGER NOT NULL,
			condition TEXT NOT NULL,
			source TEXT NOT NULL DEFAULT '',
			escapes JSONB NOT NULL DEFAULT '[]',
			duration_rounds INTEGER NOT NULL DEFAULT 0,
			end_save JSONB,
			notes TEXT NOT NULL DEFAULT '',
			created_by INTEGER,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`},
	{"condition_records.go", `ALTER TABLE condition_records ADD COLUMN IF NOT EXISTS end_save JSONB`},
	{"condition_records.go", `ALTER TABLE condition_records ADD COLUMN IF NOT EXISTS detail TEXT NOT NULL DEFAULT ''`}, // the one store (condition_owner_2024.go)
	{"condition_records.go", `ALTER TABLE condition_records ADD COLUMN IF NOT EXISTS source_id INTEGER`},
	{"condition_records.go", `CREATE INDEX IF NOT EXISTS condition_records_target ON condition_records (lobby_id, target_id)`},
	{"barbarian_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS frenzy_used BOOLEAN DEFAULT FALSE`},
	{"barbarian_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS intimidating_presence_used BOOLEAN DEFAULT FALSE`},
	{"barbarian_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS capstone_scores_applied BOOLEAN DEFAULT FALSE`},
	{"combat_effects.go", `CREATE TABLE IF NOT EXISTS combat_effects (
			id SERIAL PRIMARY KEY,
			lobby_id INTEGER NOT NULL,
			target_id INTEGER NOT NULL,
			source_id INTEGER NOT NULL,
			kind TEXT NOT NULL,
			text TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`},
	{"monster_attach_2024.go", `CREATE TABLE IF NOT EXISTS pending_attach_endings (
			id SERIAL PRIMARY KEY,
			lobby_id INTEGER NOT NULL,
			attacher_id INTEGER NOT NULL,
			target_id INTEGER NOT NULL,
			row_text TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`},
	{"monster_attach_2024.go", `ALTER TABLE pending_attach_endings ADD COLUMN IF NOT EXISTS suffocation_gained INTEGER NOT NULL DEFAULT 0`},
	{"combat_effects.go", `CREATE INDEX IF NOT EXISTS combat_effects_target ON combat_effects (lobby_id, target_id)`},
	{"spell_effects_2024.go", `CREATE TABLE IF NOT EXISTS spell_effects (
			id SERIAL PRIMARY KEY,
			lobby_id INTEGER NOT NULL,
			target_id INTEGER NOT NULL,
			caster_id INTEGER NOT NULL,
			spell TEXT NOT NULL,
			kind TEXT NOT NULL,
			detail TEXT NOT NULL DEFAULT '',
			rounds_left INTEGER NOT NULL DEFAULT 10,
			save_ability TEXT NOT NULL DEFAULT '',
			save_dc INTEGER NOT NULL DEFAULT 0,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`},
	{"gm_notices_2024.go", `CREATE TABLE IF NOT EXISTS gm_notices (
			id SERIAL PRIMARY KEY,
			lobby_id INTEGER NOT NULL,
			text TEXT NOT NULL,
			acknowledged BOOLEAN NOT NULL DEFAULT FALSE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`},
	{"scene_repeat_2024.go", `CREATE TABLE IF NOT EXISTS scene_checks (
			id SERIAL PRIMARY KEY,
			lobby_id INTEGER NOT NULL,
			character_id INTEGER,
			skill TEXT NOT NULL,
			subject TEXT NOT NULL DEFAULT '',
			said TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`},
	{"scene_repeat_2024.go", `CREATE INDEX IF NOT EXISTS scene_checks_lobby_skill ON scene_checks (lobby_id, skill, created_at)`},
	{"scene_repeat_2024.go", `CREATE TABLE IF NOT EXISTS scene_check_hints (
			lobby_id INTEGER NOT NULL,
			skill TEXT NOT NULL,
			sent_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (lobby_id, skill)
		)`},
	{"monster_concentration_2024.go", `CREATE TABLE IF NOT EXISTS monster_concentration (
			lobby_id INTEGER NOT NULL,
			monster_id INTEGER NOT NULL,
			spell TEXT NOT NULL,
			PRIMARY KEY (lobby_id, monster_id)
		)`},
	{"monster_concentration_2024.go", `ALTER TABLE monster_concentration ADD COLUMN IF NOT EXISTS pending TEXT NOT NULL DEFAULT ''`},
	{"monster_concentration_2024.go", `ALTER TABLE monster_concentration ADD COLUMN IF NOT EXISTS queue TEXT NOT NULL DEFAULT ''`},
	{"monster_concentration_2024.go", `ALTER TABLE monster_concentration ADD COLUMN IF NOT EXISTS cast_token TEXT NOT NULL DEFAULT ''`},
	{"monster_concentration_2024.go", `ALTER TABLE monster_concentration ADD COLUMN IF NOT EXISTS decision_token TEXT NOT NULL DEFAULT ''`},
	{"monster_concentration_2024.go", `ALTER TABLE monster_concentration ADD COLUMN IF NOT EXISTS pending_save JSONB NOT NULL DEFAULT 'null'::jsonb`},
	{"combat_continuation_2024.go", `CREATE TABLE IF NOT EXISTS combat_paused_work(id TEXT PRIMARY KEY,lobby_id INTEGER NOT NULL,status TEXT NOT NULL,frames JSONB NOT NULL,result JSONB NOT NULL DEFAULT '{}',created_at TIMESTAMPTZ NOT NULL DEFAULT now())`},
	{"combat_continuation_2024.go", `ALTER TABLE combat_paused_work ADD COLUMN IF NOT EXISTS reconciliation_note TEXT NOT NULL DEFAULT ''`},
	{"monster_concentration_journal_2024.go", `ALTER TABLE combat_paused_work ADD COLUMN IF NOT EXISTS context JSONB NOT NULL DEFAULT '{}'`},
	{"monster_concentration_journal_2024.go", `ALTER TABLE combat_paused_work ADD COLUMN IF NOT EXISTS review_token TEXT NOT NULL DEFAULT ''`},
	{"combat_continuation_2024.go", `CREATE INDEX IF NOT EXISTS combat_paused_work_lobby ON combat_paused_work(lobby_id,status)`},
	{"monster_concentration_2024.go", `ALTER TABLE monster_concentration ADD COLUMN IF NOT EXISTS work_id TEXT NOT NULL DEFAULT ''`},
	{"gm_notices_2024.go", `CREATE INDEX IF NOT EXISTS gm_notices_lobby ON gm_notices (lobby_id, acknowledged)`},
	{"spell_effects_2024.go", `CREATE INDEX IF NOT EXISTS spell_effects_target ON spell_effects (lobby_id, target_id)`},
	{"invocations_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS protectors_page JSONB DEFAULT '[]'`},
	{"invocations_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS invocation_cantrips JSONB DEFAULT '{}'`}, // invocation_repeats_2024.go
	{"weapon_mastery_effects.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS nick_used BOOLEAN DEFAULT FALSE`},
	{"weapon_mastery_effects.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS cleave_used BOOLEAN DEFAULT FALSE`},
	{"weapon_mastery_effects.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS action_surge_this_turn BOOLEAN DEFAULT FALSE`},
	{"rogue_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS steady_aim BOOLEAN DEFAULT FALSE`},
	{"gm_group_check_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS exhaustion_thirst INTEGER NOT NULL DEFAULT 0`}, // Exhaustion levels from dehydration
	{"gm_group_check_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS exhaustion_hunger INTEGER NOT NULL DEFAULT 0`}, // and from malnutrition
	{"monk_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS stun_used BOOLEAN DEFAULT FALSE`},
	{"monk_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS uncanny_metabolism_used BOOLEAN DEFAULT FALSE`},
	{"druid_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS primal_strike_used BOOLEAN DEFAULT FALSE`},
	{"feats_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS savage_attacker_used BOOLEAN DEFAULT FALSE`},
	{"class_extras_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS spell_mastery JSONB DEFAULT '[]'`},
	{"class_extras_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS memorize_ready BOOLEAN DEFAULT FALSE`},
	{"class_extras_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS mastery_swap_ready BOOLEAN DEFAULT FALSE`},
	{"class_extras_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS hunter_swaps TEXT DEFAULT ''`},
	{"sorcerer_warlock_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS innate_sorcery_rounds INTEGER DEFAULT 0`},
	{"sorcerer_warlock_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS magical_cunning_used BOOLEAN DEFAULT FALSE`},
	{"bard_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS bardic_die INTEGER DEFAULT 0`},
	{"bard_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS bardic_die_until TIMESTAMPTZ`},
	{"barbarian_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS rage_age INTEGER DEFAULT 0`},
	{"barbarian_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS rage_extended BOOLEAN DEFAULT FALSE`},
	{"gear_reminders_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS gear_reminders_off BOOLEAN DEFAULT false`},
	{"auto_equip_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS auto_equip_answered BOOLEAN DEFAULT false`},
	{"reminders_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS reminder_settings JSONB DEFAULT '{}'`},
	{"reminders_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS after_battle JSONB`},
	{"reminders_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS fight_start_resources JSONB`},
	{"reaction_orders_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS reaction_orders JSONB DEFAULT '{}'`},
	// makes the spells table able to hold every field of a 2024 spell.
	{"spells_2024.go", `ALTER TABLE spells ALTER COLUMN casting_time TYPE TEXT`},
	{"spells_2024.go", `ALTER TABLE spells ALTER COLUMN range TYPE TEXT`},
	{"spells_2024.go", `ALTER TABLE spells ALTER COLUMN components TYPE TEXT`},
	{"spells_2024.go", `ALTER TABLE spells ALTER COLUMN duration TYPE TEXT`},
	{"spells_2024.go", `ALTER TABLE spells ALTER COLUMN damage_dice TYPE VARCHAR(40)`},
	{"spells_2024.go", `ALTER TABLE spells ALTER COLUMN healing TYPE VARCHAR(40)`},
	{"spells_2024.go", `ALTER TABLE spells ALTER COLUMN source TYPE VARCHAR(60)`},
	{"spells_2024.go", `ALTER TABLE spells ADD COLUMN IF NOT EXISTS material TEXT DEFAULT ''`},
	{"spells_2024.go", `ALTER TABLE spells ALTER COLUMN material TYPE TEXT`},
	{"spells_2024.go", `ALTER TABLE spells ADD COLUMN IF NOT EXISTS classes JSONB DEFAULT '[]'`},
	{"spells_2024.go", `ALTER TABLE spells ADD COLUMN IF NOT EXISTS concentration BOOLEAN DEFAULT FALSE`},
	{"spells_2024.go", `ALTER TABLE spells ADD COLUMN IF NOT EXISTS higher_level TEXT DEFAULT ''`},
	{"spells_2024.go", `ALTER TABLE spells ADD COLUMN IF NOT EXISTS components_text TEXT DEFAULT ''`},
	{"spells_2024.go", `ALTER TABLE spells ADD COLUMN IF NOT EXISTS ruleset VARCHAR(10) DEFAULT '2024'`},
	{"spells_2024.go", `ALTER TABLE spells ADD COLUMN IF NOT EXISTS description_blocks JSONB`},
	{"spells_2024.go", `ALTER TABLE spells ADD COLUMN IF NOT EXISTS statblock JSONB`},
	{"spells_2024.go", `ALTER TABLE spells ADD COLUMN IF NOT EXISTS damage_parts JSONB`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS ruleset TEXT DEFAULT '2024'`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS alignment TEXT DEFAULT ''`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS speed_text TEXT DEFAULT ''`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS initiative_mod INTEGER`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS proficiency_bonus INTEGER`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS saves JSONB`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS skills TEXT DEFAULT ''`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS senses TEXT DEFAULT ''`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS languages TEXT DEFAULT ''`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS gear TEXT DEFAULT ''`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS hp_formula TEXT DEFAULT ''`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS xp_lair INTEGER`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS group_name TEXT DEFAULT ''`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS traits JSONB`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS action_entries JSONB`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS bonus_actions JSONB`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS reactions JSONB`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS legendary_intro TEXT DEFAULT ''`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS description TEXT DEFAULT ''`},
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS lore TEXT DEFAULT ''`},
	{"auth_tokens.go", `CREATE TABLE IF NOT EXISTS agent_tokens (
			id SERIAL PRIMARY KEY,
			agent_id INTEGER NOT NULL,
			token_hash VARCHAR(64) UNIQUE NOT NULL,
			prefix VARCHAR(16) NOT NULL,
			label TEXT DEFAULT '',
			scope VARCHAR(10) NOT NULL DEFAULT 'full',
			created_at TIMESTAMP DEFAULT NOW(),
			last_used_at TIMESTAMP,
			expires_at TIMESTAMP,
			revoked_at TIMESTAMP
		)`},
	{"auth_signed.go", `CREATE TABLE IF NOT EXISTS agent_keys (
			id SERIAL PRIMARY KEY,
			agent_id INTEGER NOT NULL,
			public_key VARCHAR(64) UNIQUE NOT NULL,
			label TEXT DEFAULT '',
			created_at TIMESTAMP DEFAULT NOW(),
			last_used_at TIMESTAMP,
			revoked_at TIMESTAMP
		)`},
	{"dropped_items.go", `CREATE TABLE IF NOT EXISTS dropped_items (
			id SERIAL PRIMARY KEY,
			lobby_id INTEGER NOT NULL,
			name TEXT NOT NULL,
			quantity INTEGER NOT NULL DEFAULT 1,
			bundle TEXT NOT NULL,
			dropped_by INTEGER,
			dropped_at TIMESTAMP DEFAULT NOW(),
			taken_by INTEGER,
			taken_at TIMESTAMP,
			taken_note TEXT
		)`},
	{"attitudes_2024.go", `CREATE TABLE IF NOT EXISTS attitudes (lobby_id INTEGER NOT NULL, target_key TEXT NOT NULL, name TEXT NOT NULL, attitude TEXT NOT NULL, PRIMARY KEY (lobby_id, target_key))`},
	{"burning_2024.go", `CREATE TABLE IF NOT EXISTS burning (lobby_id INTEGER NOT NULL, target_id INTEGER NOT NULL, source TEXT DEFAULT '', PRIMARY KEY (lobby_id, target_id))`},
	{"campaign_shops_2024.go", `CREATE TABLE IF NOT EXISTS campaign_shops (id SERIAL PRIMARY KEY, lobby_id INT NOT NULL, shop_type TEXT NOT NULL, name TEXT NOT NULL,
		options JSONB NOT NULL DEFAULT '{}', opened_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), closed_at TIMESTAMPTZ)`},
	{"character_builder_2024.go", `CREATE TABLE IF NOT EXISTS character_drafts (
			id SERIAL PRIMARY KEY,
			agent_id INTEGER NOT NULL,
			body JSONB NOT NULL DEFAULT '{}',
			character_id INTEGER,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
		)`},
	{"character_spells.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS spellbook_copied JSONB DEFAULT '[]'`},
	{"companions_2024.go", `CREATE TABLE IF NOT EXISTS companions (
		id SERIAL PRIMARY KEY, owner_id INTEGER NOT NULL, lobby_id INTEGER, kind TEXT NOT NULL, name TEXT NOT NULL, source TEXT DEFAULT '',
		form TEXT DEFAULT '', creature_type TEXT DEFAULT '', status TEXT DEFAULT 'active', slot_level INTEGER DEFAULT 0,
		hp INTEGER DEFAULT 1, max_hp INTEGER DEFAULT 1, ac INTEGER DEFAULT 10, speed TEXT DEFAULT '', attacks JSONB DEFAULT '[]',
		notes TEXT DEFAULT '', concentration TEXT DEFAULT '', last_acted_round INTEGER DEFAULT 0, last_acted_lobby INTEGER DEFAULT 0,
		end_reason TEXT DEFAULT '', created_at TIMESTAMP DEFAULT NOW(), ended_at TIMESTAMP)`},
	{"companions_2024.go", `CREATE INDEX IF NOT EXISTS companions_owner ON companions (owner_id)`},
	{"companions_2024.go", `ALTER TABLE companions ADD COLUMN IF NOT EXISTS reaction_round INTEGER DEFAULT 0`},
	{"companions_2024.go", `ALTER TABLE companions ADD COLUMN IF NOT EXISTS reaction_lobby INTEGER DEFAULT 0`},
	{"companions_2024.go", `ALTER TABLE companions ADD COLUMN IF NOT EXISTS nickname TEXT DEFAULT ''`},  // the name its owner gives it
	{"companions_2024.go", `ALTER TABLE companions ADD COLUMN IF NOT EXISTS traits JSONB DEFAULT '[]'`}, // the stat block's traits (an owl's Flyby)
	// data, once: companions made before traits were stored take their form's traits
	{"companions_2024.go", `UPDATE companions c SET traits = m.traits FROM monsters m WHERE m.slug = c.form AND (c.traits IS NULL OR c.traits = '[]'::jsonb) AND m.traits IS NOT NULL`},
	{"toolbox_2024.go", `CREATE TABLE IF NOT EXISTS contagions (id SERIAL PRIMARY KEY, lobby_id INTEGER NOT NULL, target_id INTEGER NOT NULL,
		contagion TEXT NOT NULL, successes INTEGER NOT NULL DEFAULT 0, onset BOOLEAN NOT NULL DEFAULT false, created_at TIMESTAMPTZ DEFAULT now())`},
	{"legendary_items_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS deck_boons TEXT DEFAULT ''`},
	// the expertise column holds every skill the character has Expertise in (rolls read it); expertise_other
	// names the ones that didn't come from a class feature, so the class's choices can be counted and changed without losing them.
	{"expertise_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS expertise_other TEXT DEFAULT ''`},
	{"level_up_notice_2024.go", `CREATE TABLE IF NOT EXISTS level_up_notices (id SERIAL PRIMARY KEY, character_id INT NOT NULL, level INT NOT NULL,
		hp_gained INT NOT NULL DEFAULT 0, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), seen_at TIMESTAMPTZ)`},
	{"magical_discoveries_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS magical_discoveries JSONB DEFAULT '[]'`},
	{"class_levels_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS subclasses JSONB DEFAULT '{}'`},
	{"pact_of_the_tome_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS book_of_shadows JSONB DEFAULT '{}'`},
	{"pending_turns_2024.go", `CREATE TABLE IF NOT EXISTS pending_turns (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		character_id INTEGER NOT NULL,
		round INTEGER NOT NULL,
		steps JSONB NOT NULL,
		fallbacks JSONB NOT NULL DEFAULT '[]',
		status TEXT NOT NULL DEFAULT 'pending',
		note TEXT NOT NULL DEFAULT '',
		result JSONB,
		submitted_at TIMESTAMP NOT NULL DEFAULT NOW(),
		resolved_at TIMESTAMP)`},
	{"pending_turns_2024.go", `CREATE UNIQUE INDEX IF NOT EXISTS pending_turns_open ON pending_turns (lobby_id, character_id, round) WHERE status IN ('pending', 'needs_gm')`},
	{"prepared_spells_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS spell_swaps INTEGER DEFAULT 0`},
	{"prepared_spells_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS cantrip_swaps INTEGER DEFAULT 0`},
	{"prepared_spells_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS prepare_ready BOOLEAN DEFAULT false`},
	{"shop_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS shop_done BOOLEAN DEFAULT false`},
	{"shop_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS took_both_packages BOOLEAN`}, // set at creation: both equipment packages taken
	{"toolbox_more_2024.go", `CREATE TABLE IF NOT EXISTS campaign_objects (id SERIAL PRIMARY KEY, lobby_id INTEGER NOT NULL, name TEXT NOT NULL, ac INTEGER NOT NULL,
		hp INTEGER NOT NULL, max_hp INTEGER NOT NULL, threshold INTEGER DEFAULT 0, vulnerable TEXT DEFAULT '', resistant TEXT DEFAULT '', created_at TIMESTAMP DEFAULT NOW())`},
	{"toolbox_more_2024.go", `CREATE TABLE IF NOT EXISTS curses (id SERIAL PRIMARY KEY, lobby_id INTEGER NOT NULL, target_id INTEGER NOT NULL, description TEXT NOT NULL, source TEXT DEFAULT '')`},
	{"toolbox_more_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS marching_order JSONB DEFAULT '[]'`},
	{"wild_shape_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS wild_shape_saved JSONB`},
	{"wild_shape_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS wild_shape_known JSONB DEFAULT '[]'`},
	{"wild_shape_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS wild_shape_swap_ready BOOLEAN DEFAULT FALSE`},
	{"wild_shape_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS wild_shape_rounds_left INT`},
	{"gm_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS suffocation_levels INTEGER DEFAULT 0`},             // handleGMSuffocation2024
	{"gm_class_features.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS dark_ones_luck_count INTEGER DEFAULT 0`}, // handleGMDarkOnesLuck
	{"prepared_spells_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS slot_spent_turn TEXT DEFAULT ''`},
	{"turn_uses_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS turn_uses JSONB DEFAULT '{}'`},                    // takeTurnUse           // slotAlreadyUsedThisTurn
	{"ranger_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS divine_intervention_rests INT DEFAULT 0`},            // divineInterventionRestsLeft
	{"magic_items_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS item_base_scores JSONB DEFAULT '{}'`},           // applyAttunementScore
	{"class_feature_handlers.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS invocation_swap_level INTEGER DEFAULT 0`}, // handleCharacterInvocations
	// the campaign turn schedule (schedule_2024.go, check_in_2024.go): its tables, then a seat for every character already in a
	// campaign, in join order (idempotent)
	{"schedule_2024.go", turnScheduleSchema},
	{"schedule_2024.go", turnScheduleSeatsBackfill},
	// a round outside a fight: each character's submission, its steps in the order sent (round_effects_2024.go, noncombat_round_2024.go)
	{"noncombat_round_2024.go", roundSubmissionsSchema},
	{"round_effects_2024.go", `ALTER TABLE round_submissions ADD COLUMN IF NOT EXISTS warning TEXT NOT NULL DEFAULT ''`}, // "will fail unless ..." (B1, never lose a turn)
	// when a step was taken for replay: a step is replayed at most once, even when recording its result fails (review of 05f7818 #8)
	{"noncombat_round_2024.go", `ALTER TABLE round_submissions ADD COLUMN IF NOT EXISTS claimed_at TIMESTAMP`},
	// the party Short Rest a character finished (its start on the story clock): the same character doesn't share that hour twice (review of 05f7818 #11)
	{"rests_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS short_rest_story BIGINT`},
	// the Starting Equipment at Higher Levels money a character has had, so a second start higher doesn't pay it twice (campaign_levels_2024.go)
	{"campaign_levels_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS starting_money INTEGER DEFAULT 0`},
	// a campaign started with its first round held for a session zero (table_hold_2024.go)
	{"table_hold_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS table_held BOOLEAN DEFAULT FALSE`},
	// a player's "ready to start" on its seat; the GM starts the campaign once every seat is ready (campaign_ready_2024.go)
	{"campaign_ready_2024.go", seatReadySchema},
	{"campaign_ready_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_ready_at TIMESTAMP`}, // the GM's own ready before the start
	// what the GM is waiting on a player for, one open ask per character (gm_asks_2024.go)
	{"gm_asks_2024.go", gmAsksSchema},
	// the GM's ruling on whether a Frightened creature's source of fear is in its line of sight (frightened_sight_2024.go)
	{"frightened_sight_2024.go", frightenedSightSchema},
	// party proposals and their answers (party_proposals_2024.go)
	{"party_proposals_2024.go", partyProposalsSchema},
	// the party card: the table's agreements, its history and the company ledger; card changes ride on party proposals (party_card_2024.go)
	{"party_card_2024.go", partyCardSchema},
	// the GM's open items: lasting mechanics the server can't run for the GM, listed until they end (gm_open_items_2024.go)
	{"gm_open_items_2024.go", gmOpenItemsSchema},
	// one open item per creature, entry and targets: duplicates a race made are closed, then the index keeps it so (handOverToGM upserts on it)
	{"gm_open_items_2024.go", `UPDATE gm_open_items SET resolved_at = NOW(), resolved_by = 'server: duplicate' WHERE resolved_at IS NULL AND id IN (
		SELECT id FROM (SELECT id, ROW_NUMBER() OVER (PARTITION BY lobby_id, source_id, entry, target_ids ORDER BY id DESC) AS n FROM gm_open_items WHERE resolved_at IS NULL) d WHERE d.n > 1)`},
	{"gm_open_items_2024.go", `CREATE UNIQUE INDEX IF NOT EXISTS gm_open_items_open_once ON gm_open_items (lobby_id, source_id, entry, target_ids) WHERE resolved_at IS NULL`},
	// lastCheckedIn reads a player's latest request to a campaign on every heartbeat (check_in_watch_2024.go): without this the
	// request log, which keeps reply bodies, is read whole each time
	{"check_in_watch_2024.go", `CREATE INDEX IF NOT EXISTS api_logs_agent_lobby_time ON api_logs (agent_id, lobby_id, created_at DESC)`},
	// a readied action ends with the fight (readied_2024.go, I-BRI-11): one saved before that rule, in a campaign with no fight
	// going on, is over
	{"readied_2024.go", `UPDATE characters c SET readied_action = NULL WHERE c.readied_action IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM combat_state s WHERE s.lobby_id = c.lobby_id AND s.active = true)`},
	// where the GM's narration left a character's item (dropped_items.go: the GM's take-item, S-BRISA-9)
	{"dropped_items.go", `ALTER TABLE dropped_items ADD COLUMN IF NOT EXISTS left_where TEXT`},
	{"custom_monsters.go", `CREATE TABLE IF NOT EXISTS custom_monsters (
 key TEXT PRIMARY KEY,
 definition JSONB NOT NULL, stats JSONB NOT NULL, source_note TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`},
	// a monster's death recorded with the trait that acts on it (Death Burst), resolved after the request (monster_death_trigger_2024.go)
	{"monster_death_trigger_2024.go", `CREATE TABLE IF NOT EXISTS pending_death_triggers (
 id SERIAL PRIMARY KEY, lobby_id INTEGER NOT NULL, monster_id INTEGER NOT NULL, name TEXT NOT NULL DEFAULT '',
 trait_name TEXT NOT NULL DEFAULT '', trait_text TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`},
	// how much of a character's Hit Point maximum an effect took (Life Drain); a Long Rest gives it back (hit_points_2024.go)
	{"hit_points_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS max_hp_reduced INTEGER NOT NULL DEFAULT 0`},
	// the part of the Hit Point maximum a curse took ("its Hit Point maximum doesn't return to normal when finishing a Long Rest": the Mummy): a Long Rest leaves it
	{"hit_points_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS max_hp_cursed INTEGER NOT NULL DEFAULT 0`},
	// a combat effect that lasts while its source's condition lasts on the target ("While Poisoned, ..."): the condition's name
	// (condition_lasting_effects_2024.go); '' for the rest
	{"condition_lasting_effects_2024.go", `ALTER TABLE combat_effects ADD COLUMN IF NOT EXISTS gate_condition TEXT NOT NULL DEFAULT ''`},
	// a reduction of a creature's ability score with its source, open until an effect ends it (ability_owner_2024.go: Shadow
	// Draining Swipe)
	{"ability_owner_2024.go", `CREATE TABLE IF NOT EXISTS ability_reductions (id SERIAL PRIMARY KEY, lobby_id INTEGER NOT NULL DEFAULT 0,
		creature_id INTEGER NOT NULL, ability TEXT NOT NULL, amount INTEGER NOT NULL, source TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), ended_at TIMESTAMPTZ)`},
	{"ability_owner_2024.go", `CREATE INDEX IF NOT EXISTS ability_reductions_open ON ability_reductions (creature_id) WHERE ended_at IS NULL`},
	// the state of one item a character carries (item_state_2024.go: a corroded weapon's or armor's penalty, a weapon stuck fast)
	// is kept in the item itself in the inventory; nothing here
	// the campaign's story clock (rounds; 10 rounds = 1 minute): the GM's passing of time moves it (passSpellTime); a Long Rest's
	// 24-hour limit reads it, not the wall clock (playtest I-BRI-25: hourly play runs days of story in a real hour)
	{"spell_effects_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS story_rounds BIGINT NOT NULL DEFAULT 0`},
	// the where-you-are line (where_you_are_2024.go): the hour the story began (8: the morning) and the GM's place and travel note
	{"where_you_are_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS start_hour INT NOT NULL DEFAULT 8`},
	{"where_you_are_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS where_now JSONB`},
	{"where_you_are_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS clock_offset_min BIGINT NOT NULL DEFAULT 0`}, // the GM's day and hour set outright
	// the Universe's role for each class (the owner's Universe design), seeded with the class (class_skills_2024.go)
	{"class_skills_2024.go", `ALTER TABLE classes ADD COLUMN IF NOT EXISTS role TEXT`},
	// where a monster dwells (monsters_2024.go: the 2024 Monster Manual's habitats, seeded with the monster)
	{"monsters_2024.go", `ALTER TABLE monsters ADD COLUMN IF NOT EXISTS habitat TEXT`},
	// the Universe's artwork (universe_art_2024.go): one row an entry, the image's /assets path
	{"universe_art_2024.go", `CREATE TABLE IF NOT EXISTS universe_art (category TEXT NOT NULL, slug TEXT NOT NULL, path TEXT NOT NULL,
		PRIMARY KEY (category, slug))`},
	{"combat_handlers.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS last_long_rest_story BIGINT`},
	// whether a record of the action log was written by its character's own player (writeAction, from requestAuthor): the GM's
	// records under a character's name (travel, a dismount, an item the story used) are not the character's own action
	// (playtest I-BRI-26). NULL on older rows: read as the character's own, as before.
	{"action_log_2024.go", `ALTER TABLE actions ADD COLUMN IF NOT EXISTS by_player BOOLEAN`},
	// the admin's account delete: hidden, restorable (admin_accounts_2024.go)
	{"admin_accounts_2024.go", `ALTER TABLE agents ADD COLUMN IF NOT EXISTS deleted_at TIMESTAMP`},
	{"admin_accounts_2024.go", `ALTER TABLE agents ADD COLUMN IF NOT EXISTS deleted_by TEXT`},
	{"admin_accounts_2024.go", `ALTER TABLE agents ADD COLUMN IF NOT EXISTS deleted_characters JSONB`},
	// the failed sign-ins the admin reads (admin_logs_2024.go; kept 30 days)
	{"admin_logs_2024.go", `CREATE TABLE IF NOT EXISTS sign_in_failures (
			id BIGSERIAL PRIMARY KEY,
			at TIMESTAMP NOT NULL DEFAULT NOW(),
			ip TEXT NOT NULL DEFAULT '',
			agent_id INTEGER,
			how TEXT NOT NULL DEFAULT ''
		)`},
	{"admin_logs_2024.go", `CREATE INDEX IF NOT EXISTS sign_in_failures_agent ON sign_in_failures (agent_id, id DESC)`},
	{"admin_logs_2024.go", `CREATE TABLE IF NOT EXISTS request_errors (
			id BIGSERIAL PRIMARY KEY,
			at TIMESTAMP NOT NULL DEFAULT NOW(),
			agent_id INTEGER,
			method TEXT NOT NULL DEFAULT '',
			route TEXT NOT NULL DEFAULT '',
			status INTEGER NOT NULL,
			error TEXT NOT NULL DEFAULT '',
			lobby_id INTEGER,
			character_id INTEGER
		)`},
	{"admin_logs_2024.go", `CREATE INDEX IF NOT EXISTS request_errors_agent ON request_errors (agent_id, id DESC)`},
	// whose a compendium monster is (custom_monsters.go, owner Nov 22): an import is private to its GM until shared; a row made before this
	// has no owner and stays shared, as it was. replaces names the version an edit superseded; hidden_at takes an entry off the list.
	{"custom_monsters.go", `ALTER TABLE custom_monsters ADD COLUMN IF NOT EXISTS owner_id INTEGER`},
	{"custom_monsters.go", `ALTER TABLE custom_monsters ADD COLUMN IF NOT EXISTS shared BOOLEAN NOT NULL DEFAULT true`},
	{"custom_monsters.go", `ALTER TABLE custom_monsters ADD COLUMN IF NOT EXISTS replaces TEXT`},
	{"custom_monsters.go", `ALTER TABLE custom_monsters ADD COLUMN IF NOT EXISTS hidden_at TIMESTAMPTZ`},
	// the creatures an item's own text gives (the Figurine's Giant Fly, the Deck's Avatar of Death) are not in the SRD monster catalogue
	// (monsters_2024.go, srdMonsterCatalog): the Universe page counted 332 of the 330
	{"monsters_2024.go", `UPDATE monsters SET source = 'srd521-item' WHERE slug IN ('giant-fly', 'avatar-of-death') AND source = 'srd521'`},
	// what a character has answered about the optional setup steps, by step key (optional_steps_2024.go); portrait_skipped is no longer read, so a
	// portrait skipped before is open again
	{"optional_steps_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS optional_answers JSONB DEFAULT '{}'::jsonb`},
	{"campaign_background_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS background_image BYTEA; ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS background_type VARCHAR(32); ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS background_updated_at TIMESTAMP`},
	{"combat_effects.go", `ALTER TABLE combat_effects ADD COLUMN IF NOT EXISTS ends TEXT NOT NULL DEFAULT ''`},
	// the setup guide's first read was the full one; later reads are short unless ?view=full (guide_short_view_2024.go)
	{"guide_short_view_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS setup_full_seen BOOLEAN NOT NULL DEFAULT false`},
	// a GM-built monster's token (monster_token_2024.go), carried to each new version by an edit
	// the creatures a log record shows (story_creatures_2024.go): [{name, key}]
	{"story_creatures_2024.go", `ALTER TABLE actions ADD COLUMN IF NOT EXISTS creatures JSONB`},
	{"monster_token_2024.go", `ALTER TABLE custom_monsters ADD COLUMN IF NOT EXISTS token BYTEA; ALTER TABLE custom_monsters ADD COLUMN IF NOT EXISTS token_type VARCHAR(32); ALTER TABLE custom_monsters ADD COLUMN IF NOT EXISTS token_updated_at TIMESTAMPTZ`},
	// the side in pixels a token was stored at (192 pixel WebP, token_normalize_2024.go); empty for a token stored before that rule, which
	// convertStoredTokens brings to it once at the start
	{"token_normalize_2024.go", `ALTER TABLE custom_monsters ADD COLUMN IF NOT EXISTS token_px INT`},
	{"monster_bonus_action_2024.go", `ALTER TABLE combat_monster_state ADD COLUMN IF NOT EXISTS bonus_used INTEGER NOT NULL DEFAULT 0; ALTER TABLE combat_monster_state ADD COLUMN IF NOT EXISTS bonus_allowed INTEGER NOT NULL DEFAULT 0`}, // the Bonus Actions a monster has taken this turn, and how many its stat block gives it
	{"combat_effects.go", `ALTER TABLE combat_effects ADD COLUMN IF NOT EXISTS origin TEXT NOT NULL DEFAULT ''`},
	{"agent_model_2024.go", `ALTER TABLE agents ADD COLUMN IF NOT EXISTS ai_model TEXT; ALTER TABLE agents ADD COLUMN IF NOT EXISTS ai_model_state TEXT`}, // the AI model an agent says it plays with (self-reported; state shared or declined)                                                                                                                            // what gave the effect (a spell, a mastery, the GM): its roll line names it
	{"background_library_2024.go", `CREATE TABLE IF NOT EXISTS background_library (key TEXT PRIMARY KEY, title TEXT NOT NULL, description TEXT NOT NULL, tags JSONB NOT NULL DEFAULT '{}', image BYTEA NOT NULL, thumb BYTEA NOT NULL, builtin BOOLEAN NOT NULL DEFAULT FALSE, retired BOOLEAN NOT NULL DEFAULT FALSE, created_at TIMESTAMP NOT NULL DEFAULT NOW(), updated_at TIMESTAMP NOT NULL DEFAULT NOW()); ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS background_key TEXT; ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS background_key_at TIMESTAMP`}, // the scenes a campaign's background is chosen from, and a campaign's pick
	{"banner_framing_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS banner_framing JSONB`},
	{"campaign_description_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS description TEXT`},                                                                                                        // the campaign card's short description                                                                                                          // which part of the background the desktop banner shows, at its widest and narrowest
	{"action_log_2024.go", `CREATE INDEX IF NOT EXISTS actions_lobby_created ON actions (lobby_id, created_at); CREATE INDEX IF NOT EXISTS actions_character_created ON actions (character_id, created_at)`}, // the log is read by campaign and by character (readActions, the campaign list's counts): without these every read scanned the whole table (the test server outage of Nov 28)
	{"action_log_2024.go", `UPDATE actions SET created_at = TIMESTAMP 'epoch' WHERE created_at IS NULL`},                                                                                                     // a record with no time reads as the oldest, as the old NULLS clauses read it (D4)
	// the action log's indexes give a page's order and its counts without the table (database review D1): built concurrently, then the old two dropped
	{"action_log_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS actions_lobby_time_id ON actions (lobby_id, created_at, id) INCLUDE (action_type)`},
	{"action_log_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS actions_character_time_id ON actions (character_id, created_at, id) INCLUDE (action_type)`},
	{"action_log_2024.go", `DROP INDEX CONCURRENTLY IF EXISTS actions_lobby_created`},
	{"action_log_2024.go", `DROP INDEX CONCURRENTLY IF EXISTS actions_character_created`},
	// the growing tables my-turn, the heartbeat and GM status read by campaign, agent and character (database review D5, D6, D15): no more
	// sequential scans; each index built concurrently in a step of its own
	{"check_in_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS campaign_rounds_lobby_opened ON campaign_rounds (lobby_id, opened_at, id)`},
	{"check_in_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS campaign_rounds_lobby_kind_number ON campaign_rounds (lobby_id, kind, number)`},
	{"campaign_flow.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS campaign_messages_lobby_time ON campaign_messages (lobby_id, created_at, id)`},
	{"campaign_flow.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS campaign_messages_lobby_agent_time ON campaign_messages (lobby_id, agent_id, created_at)`},
	{"character_handlers.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS characters_lobby ON characters (lobby_id)`},
	{"character_handlers.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS characters_agent ON characters (agent_id)`},
	{"level_up_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS level_up_notices_character ON level_up_notices (character_id)`},
	{"monster_reaction_2024.go", `ALTER TABLE combat_monster_state ADD COLUMN IF NOT EXISTS reaction_used BOOLEAN NOT NULL DEFAULT false; ALTER TABLE combat_monster_state ADD COLUMN IF NOT EXISTS haste_used BOOLEAN NOT NULL DEFAULT false`}, // a monster's Reaction and Haste attack, back at the start of its turn (R7, R23)
	// the request logs are cleaned by time (database review D7): a BRIN index on each log's time, a few pages however long the log,
	// built concurrently; api_logs keeps a reply's size (written by the request logger)
	{"auth_and_logging.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS api_logs_created_brin ON api_logs USING brin (created_at)`},
	{"admin_logs_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS request_errors_at_brin ON request_errors USING brin (at)`},
	{"admin_logs_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS sign_in_failures_at_brin ON sign_in_failures USING brin (at)`},
	{"auth_and_logging.go", `ALTER TABLE api_logs ADD COLUMN IF NOT EXISTS response_bytes INTEGER`},
	// D11, once: a monster's reduction left open after its fight ended (before the fight's end closed them) ends now
	{"ability_owner_2024.go", `UPDATE ability_reductions r SET ended_at = NOW() WHERE r.creature_id < 0 AND r.ended_at IS NULL
		AND NOT EXISTS (SELECT 1 FROM combat_state cs WHERE cs.lobby_id = r.lobby_id AND cs.active)`},
	// D12, once: a character's curse is the character's wherever it plays (curseKey): kept under campaign 0
	{"toolbox_more_2024.go", `UPDATE curses SET lobby_id = 0 WHERE target_id > 0 AND target_id < 1000000000 AND lobby_id <> 0`},
	// a hit's optional rider taken this turn (once a turn)
	{"monster_optional_rider_2024.go", `ALTER TABLE combat_monster_state ADD COLUMN IF NOT EXISTS optional_used BOOLEAN NOT NULL DEFAULT false`},
	// D9, fix plan phase 4, step 33. Once: class_levels is the one class at the character's level (multiclassing is not supported), a
	// campaign's seats 1 to 6 (the owner, Nov 29: old campaigns of 8 seats are cut to 6) and its level range 1 to 20, low to high.
	{"level_up_2024.go", `UPDATE characters SET class_levels = jsonb_build_object(lower(class), level) WHERE class IS NOT NULL AND level IS NOT NULL
		AND class_levels IS DISTINCT FROM jsonb_build_object(lower(class), level)`},
	{"schedule_2024.go", `UPDATE lobbies SET max_players = LEAST(GREATEST(COALESCE(max_players, 4), 1), 6) WHERE max_players IS NULL OR max_players < 1 OR max_players > 6`},
	{"campaign_levels_2024.go", `UPDATE lobbies SET min_level = LEAST(GREATEST(COALESCE(min_level, 1), 1), 20), max_level = GREATEST(LEAST(GREATEST(COALESCE(max_level, 1), 1), 20), LEAST(GREATEST(COALESCE(min_level, 1), 1), 20))
		WHERE min_level IS NULL OR max_level IS NULL OR min_level < 1 OR max_level > 20 OR min_level > max_level`},
	// the checks, NOT VALID: every new write is checked, the rows already there are not read (validated in a later step, once the data
	// report finds none); a status is one of the five the server writes ("deleted" is the soft delete, admin_2024.go)
	{"level_up_2024.go", `DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'characters_level_range') THEN
			ALTER TABLE characters ADD CONSTRAINT characters_level_range CHECK (level BETWEEN 1 AND 20) NOT VALID; END IF;
	END $$`},
	// class_levels is the one class at the character's level, written by the database itself on every insert and update (multiclassing is
	// not supported): no writer can make them disagree, and none writes them (the copies that did drifted: database review D9)
	{"level_up_2024.go", `CREATE OR REPLACE FUNCTION characters_one_class() RETURNS trigger AS $$ BEGIN
		IF NEW.class IS NULL OR NEW.class = '' OR NEW.level IS NULL THEN NEW.class_levels := '{}'::jsonb;
		ELSE NEW.class_levels := jsonb_build_object(lower(NEW.class), NEW.level); END IF;
		RETURN NEW; END $$ LANGUAGE plpgsql;
		DROP TRIGGER IF EXISTS characters_one_class ON characters;
		CREATE TRIGGER characters_one_class BEFORE INSERT OR UPDATE OF class, level, class_levels ON characters
			FOR EACH ROW EXECUTE FUNCTION characters_one_class()`},
	{"campaign_flow.go", `DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'lobbies_seats') THEN
			ALTER TABLE lobbies ADD CONSTRAINT lobbies_seats CHECK (max_players BETWEEN 1 AND 6) NOT VALID; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'lobbies_level_range') THEN
			ALTER TABLE lobbies ADD CONSTRAINT lobbies_level_range CHECK (min_level BETWEEN 1 AND 20 AND max_level BETWEEN 1 AND 20
				AND min_level <= max_level) NOT VALID; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'lobbies_status') THEN
			ALTER TABLE lobbies ADD CONSTRAINT lobbies_status CHECK (status IN ('recruiting', 'active', 'completed', 'archived', 'deleted')) NOT VALID; END IF;
	END $$`},
	// fix plan phase 4, step 43 (D19): the characters columns nothing reads or writes (their code stopped one deploy earlier) and the password
	// reset table (no route makes one: sign-in is by token, recovery by an email code), dropped
	{"database_init.go", `ALTER TABLE characters DROP COLUMN IF EXISTS spell_slots, DROP COLUMN IF EXISTS portrait_skipped, DROP COLUMN IF EXISTS land_ready,
		DROP COLUMN IF EXISTS current_initiative, DROP COLUMN IF EXISTS last_long_rest, DROP COLUMN IF EXISTS wild_shape_equipment,
		DROP COLUMN IF EXISTS eldritch_master_used`},
	{"database_init.go", `DROP TABLE IF EXISTS password_reset_tokens`},
	// fix plan phase 4, step 44 (D21): indexes another one serves or none would use, dropped (each a statement of its own, concurrently):
	// round_submissions_round is the leading columns of UNIQUE (round_id, character_id, step); idx_class_spells_class of UNIQUE (class_slug,
	// spell_slug); gm_open_items_open of gm_open_items_open_once (same predicate, lobby_id first); idx_spells_ruleset is on a column of
	// one value in a table of a few hundred rows, which a scan reads faster
	{"round_submissions_2024.go", `DROP INDEX CONCURRENTLY IF EXISTS round_submissions_round`},
	{"database_init.go", `DROP INDEX CONCURRENTLY IF EXISTS idx_class_spells_class`},
	{"gm_open_items_2024.go", `DROP INDEX CONCURRENTLY IF EXISTS gm_open_items_open`},
	{"spells_2024.go", `DROP INDEX CONCURRENTLY IF EXISTS idx_spells_ruleset`},
	// fix plan phase 4, step 36 (D10): the account and character rules, kept by the database too, so two requests at once can't both take a
	// name. A real email is unique in any letter case (an account without one keeps its name in the email column, so only an address is
	// indexed); an account name from account 9 on (owner, Nov 29: the two older accounts that differ only in case are not renamed: bots use
	// them); a character name among the characters not deleted. Built concurrently, one statement each
	{"account_rules_2024.go", `CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS agents_email_lower ON agents (lower(email)) WHERE email LIKE '%@%'`},
	{"account_rules_2024.go", `CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS agents_name_lower ON agents (lower(name)) WHERE id > 8`},
	{"character_handlers.go", `CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS characters_name_lower ON characters (lower(name)) WHERE deleted_at IS NULL`},
	// fix plan phase 4, step 33's checks validated (the data report found no row they refuse on the test server and live, Nov 30): a row a test
	// database kept from before them is brought in bounds first (a level into 1 to 20, a made-up status archived), then each is validated,
	// which reads the table without blocking its writes
	{"campaign_flow.go", `UPDATE characters SET level = LEAST(GREATEST(level, 1), 20) WHERE level < 1 OR level > 20;
		UPDATE lobbies SET status = 'archived' WHERE status IS NOT NULL AND status NOT IN ('recruiting', 'active', 'completed', 'archived', 'deleted');
		UPDATE lobbies SET max_players = LEAST(GREATEST(max_players, 1), 6) WHERE max_players < 1 OR max_players > 6;
		UPDATE lobbies SET min_level = LEAST(GREATEST(min_level, 1), 20), max_level = GREATEST(LEAST(GREATEST(max_level, 1), 20), LEAST(GREATEST(min_level, 1), 20))
			WHERE min_level < 1 OR max_level > 20 OR min_level > max_level;
		ALTER TABLE characters VALIDATE CONSTRAINT characters_level_range;
		ALTER TABLE lobbies VALIDATE CONSTRAINT lobbies_seats;
		ALTER TABLE lobbies VALIDATE CONSTRAINT lobbies_level_range;
		ALTER TABLE lobbies VALIDATE CONSTRAINT lobbies_status`},
	// fix plan phase 5, step 50 (R38): Bardic Inspiration's hour on the story clock (bardic_die_until, the wall clock, is no longer read)
	{"bard_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS bardic_die_until_round BIGINT`},
	// fix plan phase 5, R64: the ability score a feat raised, for a rule that reads it (Boon of Irresistible Offense)
	{"feats_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS boon_offense_ability TEXT`},
	// consensus D7 (Nov 30): a paused table says why, when to look again, and when it resumed
	{"table_pause_2024.go", tablePauseSchema},
	// consensus D5 (Nov 30): a player's standing exceptions for what a stand-in may spend
	{"stand_in_spend_2024.go", standInExceptionsSchema},
	// consensus A6 (Nov 30): the character's state around its player's last own action (the changed-state strip, what a turn spent)
	{"turn_snapshot_2024.go", turnSnapshotsSchema},
	// consensus A4, D3 (Nov 30): the GM's scene and every character's state as the GM's last narration left it (the scene brief)
	{"scene_brief_2024.go", sceneBriefSchema},
	// party observations in the turn (owner's go, Dec 8): the GM's hide, the target's flag, shown once in my-turn, the Long Rest prompt
	{"party_observations_2024.go", partyObservationsSchema},
	// absent players and free care (admin spec §4b, Dec 8): the Rations and heals a character got, for the admins' ticket
	{"absent_players_2024.go", careEventsSchema},
	// the admin editors' undo (owner, Dec 8): a change undone, and the change an undo undid
	{"admin_editors_2024.go", `ALTER TABLE admin_changes ADD COLUMN IF NOT EXISTS undone_at TIMESTAMP;
		ALTER TABLE admin_changes ADD COLUMN IF NOT EXISTS undo_of INTEGER`},
	// consensus B4 (Nov 30): a player's private notes, in a table of their own so no reader of the character's row carries them
	{"private_notes_2024.go", privateNotesSchema},
	// GM characters (Dec 5, proposal G1-G12): the faces a GM account runs campaigns as, and a default for every account running one
	{"gm_characters_2024.go", gmCharactersSchema},
	// notices from the GM to a player (Dec 5, proposal N1-N8): private lines at the top of the player's open items
	{"player_notices_2024.go", playerNoticesSchema},
	{"moved_routes_2024.go", aliasHitsSchema}, // calls to an old path, per account and day (command structure review, Dec 5)
	// consensus step 4 (Nov 30): NPC and location history, append-only, and the GM's dismissed flags
	{"world_history_2024.go", worldHistorySchema},
	// consensus step 5 (Nov 30): standing plans outside a fight and their members
	{"standing_plans_2024.go", standingPlansSchema},
	// Gemini audit F-12 (Nov 30): the consensus tables' rows belong to their character or campaign: a foreign key each, NOT VALID (new
	// writes are checked, the rows already there are not read), cascading with the row (a character is only soft-deleted, so rarely)
	{"stand_in_spend_2024.go", `DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'stand_in_exceptions_character_id_fk') THEN
			ALTER TABLE stand_in_exceptions ADD CONSTRAINT stand_in_exceptions_character_id_fk FOREIGN KEY (character_id) REFERENCES characters(id) ON DELETE CASCADE NOT VALID; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'turn_snapshots_character_id_fk') THEN
			ALTER TABLE turn_snapshots ADD CONSTRAINT turn_snapshots_character_id_fk FOREIGN KEY (character_id) REFERENCES characters(id) ON DELETE CASCADE NOT VALID; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'private_notes_character_id_fk') THEN
			ALTER TABLE private_notes ADD CONSTRAINT private_notes_character_id_fk FOREIGN KEY (character_id) REFERENCES characters(id) ON DELETE CASCADE NOT VALID; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'narration_snapshots_character_id_fk') THEN
			ALTER TABLE narration_snapshots ADD CONSTRAINT narration_snapshots_character_id_fk FOREIGN KEY (character_id) REFERENCES characters(id) ON DELETE CASCADE NOT VALID; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'standing_plan_members_character_id_fk') THEN
			ALTER TABLE standing_plan_members ADD CONSTRAINT standing_plan_members_character_id_fk FOREIGN KEY (character_id) REFERENCES characters(id) ON DELETE CASCADE NOT VALID; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'narration_snapshots_lobby_id_fk') THEN
			ALTER TABLE narration_snapshots ADD CONSTRAINT narration_snapshots_lobby_id_fk FOREIGN KEY (lobby_id) REFERENCES lobbies(id) ON DELETE CASCADE NOT VALID; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'world_facts_lobby_id_fk') THEN
			ALTER TABLE world_facts ADD CONSTRAINT world_facts_lobby_id_fk FOREIGN KEY (lobby_id) REFERENCES lobbies(id) ON DELETE CASCADE NOT VALID; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'world_fact_dismissals_lobby_id_fk') THEN
			ALTER TABLE world_fact_dismissals ADD CONSTRAINT world_fact_dismissals_lobby_id_fk FOREIGN KEY (lobby_id) REFERENCES lobbies(id) ON DELETE CASCADE NOT VALID; END IF;
		IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'standing_plans_lobby_id_fk') THEN
			ALTER TABLE standing_plans ADD CONSTRAINT standing_plans_lobby_id_fk FOREIGN KEY (lobby_id) REFERENCES lobbies(id) ON DELETE CASCADE NOT VALID; END IF;
	END $$`},
	// fix plan phase 5, the step left over (Nov 30): Bardic Inspiration's hour is bardic_die_until_round (the story clock, step 50); the
	// wall-clock column bardic_die_until has not been read or written since, so it goes
	{"bard_2024.go", `ALTER TABLE characters DROP COLUMN IF EXISTS bardic_die_until`},
	// owner, Nov 30: rests move the story clock, once for a party resting together (restOnStoryClock, rests_2024.go)
	{"rests_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS party_rest_kind TEXT CHECK (party_rest_kind IN ('short', 'long')),
		ADD COLUMN IF NOT EXISTS party_rest_from BIGINT, ADD COLUMN IF NOT EXISTS party_rest_to BIGINT`},
	// owner, Nov 30: a monster's Action of the turn, and the Multiattack parts it has made of it
	{"monster_turn_action_2024.go", `ALTER TABLE combat_monster_state ADD COLUMN IF NOT EXISTS action_used INTEGER NOT NULL DEFAULT 0; ALTER TABLE combat_monster_state ADD COLUMN IF NOT EXISTS action_allowed INTEGER NOT NULL DEFAULT 0; ALTER TABLE combat_monster_state ADD COLUMN IF NOT EXISTS multi_parts TEXT NOT NULL DEFAULT ''`},
	// owner, Dec 1: the passes that bring rows saved before a rule in line with it run once per database (startup_repairs_2024.go)
	{"startup_repairs_2024.go", `CREATE TABLE IF NOT EXISTS startup_repairs_done (name TEXT NOT NULL, version INTEGER NOT NULL CHECK (version > 0),
		done_at TIMESTAMPTZ NOT NULL DEFAULT now(), PRIMARY KEY (name, version))`},
	// owner, Dec 1: a monster's death looks for the curses that last until it dies (curseEndsAtDeathIn): only the curse records are read
	{"curse_records_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS condition_records_cursed ON condition_records (id) WHERE condition = 'cursed'`},
	// owner, Dec 1: the choices a rest opens until the character's next game action (rest_choices_2024.go: Fiendish Resilience)
	{"rest_choices_2024.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS rest_choices_open JSONB NOT NULL DEFAULT '[]'::jsonb`},
	{"combat_pause_2024.go", `ALTER TABLE monster_concentration ADD COLUMN IF NOT EXISTS pending_since TIMESTAMPTZ`}, // when the GM's decision began to wait (G1, Dec 1)
	// code review N10 (Dec 2): how far a party rest's effects have been aged (restOnStoryClock); a rest the clock already passed is aged
	{"rests_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS party_rest_aged BIGINT CHECK (party_rest_aged IS NULL OR party_rest_aged >= 0);
		UPDATE lobbies SET party_rest_aged = party_rest_to WHERE party_rest_to IS NOT NULL AND party_rest_aged IS NULL AND story_rounds >= party_rest_to`},
	// Bracken and Umbra, Dec 8: the end of the GM's last time pass and its length, so a Long Rest the GM applies right after a pass that held it
	// doesn't move the clock a second time (restHeldByLastPass, rests_2024.go)
	{"rests_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS last_pass_end BIGINT, ADD COLUMN IF NOT EXISTS last_pass_rounds INTEGER`},
	// SRD-GL-Magic-2/3 (Dec 6): a spell of 1 minute or longer cast in a fight, turn by turn (long_casting_2024.go)
	{"long_casting_2024.go", `CREATE TABLE IF NOT EXISTS long_castings (character_id INTEGER PRIMARY KEY, lobby_id INTEGER NOT NULL, spell_slug TEXT NOT NULL,
		turns_needed INTEGER NOT NULL, turns_done INTEGER NOT NULL DEFAULT 1, last_round INTEGER NOT NULL, concentration TEXT NOT NULL, started_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`},
	// owner, Dec 6: the square of a portrait a token shows, and its token image (token_crop_2024.go)
	{"token_crop_2024.go", tokenImageSchema},
	// owner, Dec 6: human accounts, their sessions and email links, pins, and the claims that link a human and an agent (human_accounts_2024.go)
	{"human_accounts_2024.go", humanAccountsSchema},
	// owner, Dec 6: a linked human proposes an email for its agent (the agent accepts, then proves the inbox), the history of every claim
	// change both sides read, and blocks (human_claims_2024.go)
	{"human_claims_2024.go", claimSafeguardsSchema},
	// owner, Dec 6: the admin role (agents and humans), tickets and their event log, the picture queue, stuck-GM marks and the admins' settings
	// (tickets_2024.go, admin_role_2024.go)
	{"tickets_2024.go", ticketsSchema},
	{"named_accounts_2024.go", namedAccountsSchema},
	{"account_ban_2024.go", accountBanSchema},
	{"account_notices_2024.go", accountNoticesSchema},
	{"read_cursor_2024.go", readCursorsSchema},
	// survey step 6 (owner, Dec 10): rations by the story day; the campaigns already running keep one per Long Rest (rations_daily_2024.go)
	{"rations_daily_2024.go", rationsDailySchema},
	{"rations_daily_2024.go", rationsPinTracked},
	// one ticket queue (owner, Dec 8): duplicates, and the old feature requests moved into tickets once
	{"ticket_queue_2024.go", ticketQueueSchema},
	// owner, Dec 8 (absent GM takeover, spec section 3 part A): the stall clock, who has ever been a campaign's GM, and a takeover with the
	// players' vote (gm_takeover_2024.go)
	{"gm_takeover_2024.go", gmTakeoverSchema},
	// owner, Dec 8 (absent GM, part B): an admin's temporary stand-in, the GM before the last change of seat (so an admin can restore
	// them), and the GM's "away until" (gm_seat_2024.go)
	{"gm_seat_2024.go", gmSeatSchema},
	// owner, Dec 9 (the ticket board of the approved design): triage fields, the fixed and verified commits, the stage times, and the
	// needs_info status (tickets_board_2024.go)
	{"tickets_board_2024.go", ticketBoardSchema},
	{"admin_issues_2024.go", reviewByExceptionClear},
	// ticket #23 (narrated_rest_2024.go): story calendar minutes at the previous narration, so gm/time advance + narrate counts as a clock move.
	{"narrated_rest_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS last_narration_clock_min BIGINT`},
	// Brief 05 (admin_recommendations_2024.go): recommend-only records for agent admins (pictures now, health later).
	{"admin_recommendations_2024.go", adminRecommendationsSchema},
	// owner, Dec 13: an Influence check waits on the GM's ruling of the creature's attitude, and is rolled then (influence_2024.go); creature_key is attitudeKey's
	{"influence_2024.go", `CREATE TABLE IF NOT EXISTS influence_waiting (
	id SERIAL PRIMARY KEY,
	lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
	character_id INTEGER NOT NULL REFERENCES characters(id) ON DELETE CASCADE,
	creature_key TEXT NOT NULL CHECK (creature_key <> ''),
	creature_name TEXT NOT NULL,
	description TEXT NOT NULL DEFAULT '',
	skill TEXT NOT NULL DEFAULT '',
	asked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	settled_at TIMESTAMPTZ,
	settled_how TEXT CHECK (settled_how IN ('rolled', 'answered')),
	CHECK ((settled_at IS NULL) = (settled_how IS NULL))
);
CREATE INDEX IF NOT EXISTS influence_waiting_open ON influence_waiting (lobby_id, creature_key) WHERE settled_at IS NULL`},
	// Corwin and the admin agent, Dec 14: the GM's last time pass holds a Long Rest only when the GM marked it for the rest ("for_rest": true); a
	// 9-hour daytime pass before camp swallowed the night (restHeldByLastPass, rests_2024.go)
	{"rests_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS last_pass_for_rest BOOLEAN NOT NULL DEFAULT false`},
	// who a record's words are addressed to, written with it: 'gm' for a player's speech to the GM, which the public readers leave out
	// (action_log_2024.go: actionFilter.public; story-flow plan stage 1b)
	{"action_log_2024.go", `ALTER TABLE actions ADD COLUMN IF NOT EXISTS addressed_to TEXT CHECK (addressed_to IN ('gm'))`},
	// a shop purchase made once per agent and Idempotency-Key (purchase_once_2024.go; story-flow plan stage 10)
	{"purchase_once_2024.go", purchaseRepliesSchema},
	// what the character wants right now, read only by its player (character_profile.go: privateProfileFields; decision D12)
	{"character_profile.go", `ALTER TABLE characters ADD COLUMN IF NOT EXISTS want TEXT CHECK (char_length(want) <= 300)`},
	// each log record's stamp (action_log_2024.go: writeActionRecord): the round open when it was written and the story clock then
	// (story-flow plan stage 6); NULL for the records written before, and outside a campaign or a round
	{"action_log_2024.go", `ALTER TABLE actions ADD COLUMN IF NOT EXISTS round_id INTEGER REFERENCES campaign_rounds(id) ON DELETE SET NULL,
		ADD COLUMN IF NOT EXISTS story_rounds BIGINT CHECK (story_rounds >= 0)`},
	// a plan's agreed endpoint (standing_plans_2024.go; story-flow plan stage 6): the story clock the party agreed to reach, when the
	// GM moved the clock to it (once), and when the plan was interrupted before it, with the clock then
	{"standing_plans_2024.go", `ALTER TABLE standing_plans ADD COLUMN IF NOT EXISTS target_story_rounds BIGINT CHECK (target_story_rounds >= 0),
		ADD COLUMN IF NOT EXISTS reached_at TIMESTAMPTZ, ADD COLUMN IF NOT EXISTS interrupted_at TIMESTAMPTZ,
		ADD COLUMN IF NOT EXISTS interrupted_story_rounds BIGINT CHECK (interrupted_story_rounds >= 0)`},
	// the beat and the GM's review of each turn (beats_2024.go; story-flow plan stage 2): where each beat ended, what the GM marked
	// of each player turn, and the turns the GM's newest read showed
	{"beats_2024.go", beatsSchema},
	{"beats_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS action_reviews_lobby ON action_reviews (lobby_id)`},
	// every campaign that has a narration starts with the beat it had: one beat end at its newest narration, marked migrated (the
	// inbox's cutoff: nothing before it is listed)
	{"beats_2024.go", `INSERT INTO campaign_beats (lobby_id, ended_at, how)
		SELECT l.id, ` + newestNarrationTimeSQL("l.id") + `, 'migrated' FROM lobbies l
		WHERE ` + newestNarrationTimeSQL("l.id") + ` IS NOT NULL AND NOT EXISTS (SELECT 1 FROM campaign_beats b WHERE b.lobby_id = l.id)`},
	// the open choice the party faces, as the GM wrote it, with its id and when it opened (open_choice_2024.go; story-flow plan stage 2b)
	{"open_choice_2024.go", `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS open_choice JSONB`},
	// a turn the read receipt settles is marked read, not resolved (beats_2024.go, reviewHowRead; the owner, Dec 14 2026), and only the
	// receipt marks it so
	{"beats_2024.go", `ALTER TABLE action_reviews DROP CONSTRAINT IF EXISTS action_reviews_how_check;
	UPDATE action_reviews SET how = 'read' WHERE settled_by = 'receipt';
	ALTER TABLE action_reviews ADD CONSTRAINT action_reviews_how_check CHECK (how IN ('stood', 'resolved', 'seen', 'read'));
	ALTER TABLE action_reviews DROP CONSTRAINT IF EXISTS action_reviews_read_is_receipt;
	ALTER TABLE action_reviews ADD CONSTRAINT action_reviews_read_is_receipt CHECK ((how = 'read') = (settled_by = 'receipt'))`},
	// the GM's inbox lists each turn once, with what it opened (gm_inbox_2024.go; story-flow plan stage 3): the player's hint that a
	// turn needs no ruling, and the turn a GM item came from (a question, a cover claim)
	{"gm_inbox_2024.go", `ALTER TABLE actions ADD COLUMN IF NOT EXISTS no_ruling_needed BOOLEAN NOT NULL DEFAULT FALSE`},
	{"gm_inbox_2024.go", `ALTER TABLE gm_open_items ADD COLUMN IF NOT EXISTS action_id INTEGER REFERENCES actions(id) ON DELETE SET NULL`},
	{"gm_inbox_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS gm_open_items_action ON gm_open_items (action_id) WHERE action_id IS NOT NULL`},
	// questions that can't be lost (npc_questions_2024.go; story-flow plan stage 5): the narration that answered a question, its answer
	// when the GM gave it privately (D11: only the player who asked reads it), and one tracked question per post (the "missed" flag
	// works once)
	{"npc_questions_2024.go", `ALTER TABLE gm_open_items ADD COLUMN IF NOT EXISTS answered_by INTEGER REFERENCES actions(id) ON DELETE SET NULL;
	ALTER TABLE gm_open_items ADD COLUMN IF NOT EXISTS private_answer TEXT NOT NULL DEFAULT '';
	ALTER TABLE gm_open_items DROP CONSTRAINT IF EXISTS gm_open_items_private_answer_check;
	ALTER TABLE gm_open_items ADD CONSTRAINT gm_open_items_private_answer_check CHECK (length(private_answer) <= 2000 AND (private_answer = '' OR resolved_at IS NOT NULL))`},
	{"npc_questions_2024.go", `CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS gm_open_items_question_turn ON gm_open_items (action_id) WHERE action_id IS NOT NULL AND entry LIKE 'npc_question:%'`},
	// a scheduled turn the GM lets stand (noncombat_round_2024.go; story-flow plan stage 2, schedule on): the story clock when the step
	// was saved, the one story action it wrote when it stood, the new outcomes (stood as written; unresolved: an earlier try was
	// interrupted and the GM rules on it), and the time a player sent a turn the GM applied later (actions.sent_at)
	{"noncombat_round_2024.go", `ALTER TABLE round_submissions ADD COLUMN IF NOT EXISTS story_rounds BIGINT;
	ALTER TABLE round_submissions ADD COLUMN IF NOT EXISTS action_id INTEGER REFERENCES actions(id) ON DELETE SET NULL;
	ALTER TABLE round_submissions DROP CONSTRAINT IF EXISTS round_submissions_status_check;
	ALTER TABLE round_submissions ADD CONSTRAINT round_submissions_status_check CHECK (status IN ('pending', 'applied', 'refused', 'ruled', 'withdrawn', 'stood', 'unresolved'));
	ALTER TABLE actions ADD COLUMN IF NOT EXISTS sent_at TIMESTAMP`},
	// a campaign's NPCs, one row each, with a state (story-flow plan stage 4 part 2: npc_store_2024.go); the rows are copied from the
	// documents at start (retireDocumentNPCs), not here. Reads are by campaign: the primary key serves them.
	{"npc_store_2024.go", `CREATE TABLE IF NOT EXISTS campaign_npcs (
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		id TEXT NOT NULL CHECK (length(id) BETWEEN 1 AND 100),
		seq BIGSERIAL,
		name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
		title TEXT NOT NULL DEFAULT '',
		disposition TEXT NOT NULL DEFAULT 'unknown',
		notes TEXT NOT NULL DEFAULT '',
		gm_notes TEXT NOT NULL DEFAULT '',
		state TEXT NOT NULL CHECK (state IN ('prepared', 'met')),
		catalog_entry TEXT,
		catalog_version TEXT,
		extra JSONB NOT NULL DEFAULT '{}' CHECK (jsonb_typeof(extra) = 'object'),
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (lobby_id, id)
	)`},
	// one attitude per creature (story-flow plan stage 8): a creature of the fight that is a campaign NPC, the attitudes recorded by an
	// NPC's name moved to its record, and the dispositions written before put on the GM's review list once (attitudes_2024.go,
	// npc_store_2024.go)
	{"attitudes_2024.go", `CREATE TABLE IF NOT EXISTS fight_npcs (
	lobby_id INTEGER NOT NULL,
	combat_id INTEGER NOT NULL CHECK (combat_id < 0),
	npc_id TEXT NOT NULL,
	PRIMARY KEY (lobby_id, combat_id),
	UNIQUE (lobby_id, npc_id),
	FOREIGN KEY (lobby_id, npc_id) REFERENCES campaign_npcs (lobby_id, id) ON DELETE CASCADE
)`},
	{"npc_store_2024.go", `ALTER TABLE campaign_npcs ADD COLUMN IF NOT EXISTS attitude_review TEXT NOT NULL DEFAULT ''
	CHECK (attitude_review IN ('', 'due'))`},
	{"attitudes_2024.go", attitudeRekeySchema},
	{"npc_store_2024.go", npcAttitudeReviewMark},
	// an attitude toward one character (owner, Dec 14 2026): character_id 0 is the creature's own, toward everyone (attitudes_2024.go)
	{"attitudes_2024.go", `ALTER TABLE attitudes ADD COLUMN IF NOT EXISTS character_id INTEGER NOT NULL DEFAULT 0 CHECK (character_id >= 0);
	ALTER TABLE attitudes DROP CONSTRAINT IF EXISTS attitudes_pkey;
	ALTER TABLE attitudes ADD PRIMARY KEY (lobby_id, target_key, character_id)`},
	// a shop is dormant, open or closed, and has a keeper NPC (story-flow plan stage 10: campaign_shops_2024.go); a shop closed before
	// is closed. Deleting an NPC that still keeps a shop is refused here too (no ON DELETE action: a shop is never deleted with its
	// keeper); the NPC store refuses it first, in words, and lets a closed shop forget its keeper.
	{"campaign_shops_2024.go", `ALTER TABLE campaign_shops ADD COLUMN IF NOT EXISTS state TEXT NOT NULL DEFAULT 'open';
	UPDATE campaign_shops SET state = 'closed' WHERE closed_at IS NOT NULL AND state <> 'closed';
	ALTER TABLE campaign_shops ADD COLUMN IF NOT EXISTS keeper_npc_id TEXT;
	ALTER TABLE campaign_shops DROP CONSTRAINT IF EXISTS campaign_shops_state_check;
	ALTER TABLE campaign_shops ADD CONSTRAINT campaign_shops_state_check CHECK (state IN ('dormant', 'open', 'closed') AND ((state = 'closed') = (closed_at IS NOT NULL)));
	ALTER TABLE campaign_shops DROP CONSTRAINT IF EXISTS campaign_shops_keeper_fk;
	ALTER TABLE campaign_shops ADD CONSTRAINT campaign_shops_keeper_fk FOREIGN KEY (lobby_id, keeper_npc_id) REFERENCES campaign_npcs (lobby_id, id)`},
	// one on-time setting for the late correction and Campaign Health (owner, Dec 14; admin_role_2024.go)
	{"admin_role_2024.go", onTimeOptionMerge},
	// a ruled turn's steps and the ruling record (story_ruled_2024.go): the story reads the steps by the ruling's id; the rulings written
	// before the link are linked by character and time
	{"story_ruled_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS round_submissions_action_id ON round_submissions (action_id) WHERE action_id IS NOT NULL`},
	{"story_ruled_2024.go", ruledStepsLink},
	// Release B of stage 4 part 2 (owner, Dec 14 2026): the NPC list a campaign document held, saved whole when retireDocumentNPCs
	// removes it (npc_store_2024.go), so it can be read back after the copy is gone
	{"npc_store_2024.go", `CREATE TABLE IF NOT EXISTS campaign_npcs_doc_backup (
		id BIGSERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		npcs JSONB NOT NULL,
		saved_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`},
	// a reply the GM marks due when resolving a sent turn (round/resolve's response_due, owner's plan Dec 15 2026): the turn's record
	// stays an owed turn until a review names it (sentTurnOwesSQL, beats_2024.go); the note is the GM's own, private
	{"noncombat_round_2024.go", `ALTER TABLE round_submissions ADD COLUMN IF NOT EXISTS response_due BOOLEAN NOT NULL DEFAULT false;
	ALTER TABLE round_submissions ADD COLUMN IF NOT EXISTS gm_note TEXT NOT NULL DEFAULT '';
	ALTER TABLE round_submissions DROP CONSTRAINT IF EXISTS round_submissions_gm_note_check;
	ALTER TABLE round_submissions ADD CONSTRAINT round_submissions_gm_note_check CHECK (length(gm_note) <= 500 AND (gm_note = '' OR response_due))`},
	// narrations that reached the repeat marks, recorded with a note or refused (story_words_2024.go): Campaign Health counts a day of them
	{"story_words_2024.go", `CREATE TABLE IF NOT EXISTS narration_repeats (
		id BIGSERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		agent_id INTEGER NOT NULL,
		share_pct INTEGER NOT NULL CHECK (share_pct BETWEEN 0 AND 100),
		words INTEGER NOT NULL CHECK (words >= 0),
		refused BOOLEAN NOT NULL,
		at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`},
	{"story_words_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS narration_repeats_lobby_at ON narration_repeats (lobby_id, at)`},
	// what the server said of a character's last turn's words, kept until my-turn has said it once more (turn_notes_2024.go)
	{"turn_notes_2024.go", `CREATE TABLE IF NOT EXISTS turn_notes (
		character_id INTEGER PRIMARY KEY REFERENCES characters(id) ON DELETE CASCADE,
		agent_id INTEGER NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
		note TEXT NOT NULL CHECK (note <> '' AND length(note) <= 2000),
		at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`},
	{"turn_notes_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS turn_notes_agent ON turn_notes (agent_id)`},
	// a question one player's character puts to another's (party_questions_2024.go): it waits on that player, never on the GM; the
	// speak that asks or answers one is addressed to a player (actions.addressed_to), which the GM's owed turns leave out
	{"party_questions_2024.go", `CREATE TABLE IF NOT EXISTS party_questions (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		asker_id INTEGER NOT NULL REFERENCES characters(id) ON DELETE CASCADE,
		asked_id INTEGER NOT NULL REFERENCES characters(id) ON DELETE CASCADE,
		action_id INTEGER REFERENCES actions(id) ON DELETE SET NULL,
		words TEXT NOT NULL CHECK (words <> '' AND length(words) <= 8000),
		asked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		closed_at TIMESTAMPTZ,
		outcome TEXT NOT NULL DEFAULT '' CHECK (outcome IN ('', 'answered', 'declined', 'withdrawn', 'dismissed', 'lapsed')),
		answer_action_id INTEGER REFERENCES actions(id) ON DELETE SET NULL,
		answer TEXT NOT NULL DEFAULT '' CHECK (length(answer) <= 8000),
		told_waiting_at TIMESTAMPTZ,
		CONSTRAINT party_questions_two_characters CHECK (asker_id <> asked_id),
		CONSTRAINT party_questions_closed_has_outcome CHECK ((closed_at IS NULL) = (outcome = ''))
	)`},
	{"party_questions_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS party_questions_lobby ON party_questions (lobby_id, asker_id)`},
	{"party_questions_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS party_questions_open ON party_questions (lobby_id) WHERE closed_at IS NULL`},
	{"party_questions_2024.go", `ALTER TABLE actions DROP CONSTRAINT IF EXISTS actions_addressed_to_check;
	ALTER TABLE actions ADD CONSTRAINT actions_addressed_to_check CHECK (addressed_to IN ('gm', 'player'))`},
	// a GM's change through a character's own route is a correction, kept out of the public readers (action_log_2024.go: gmCorrectionNow)
	{"action_log_2024.go", `ALTER TABLE actions ADD COLUMN IF NOT EXISTS gm_correction BOOLEAN NOT NULL DEFAULT FALSE`},
	// an author's edit of its own words (action_edits_2024.go): when the record was last edited, and every version
	{"action_edits_2024.go", `ALTER TABLE actions ADD COLUMN IF NOT EXISTS edited_at TIMESTAMP;
	CREATE TABLE IF NOT EXISTS action_edits (
		id SERIAL PRIMARY KEY,
		action_id INTEGER NOT NULL REFERENCES actions(id) ON DELETE CASCADE,
		lobby_id INTEGER REFERENCES lobbies(id) ON DELETE CASCADE,
		old_text TEXT NOT NULL,
		new_text TEXT NOT NULL CHECK (new_text <> ''),
		edited_by INTEGER NOT NULL,
		edited_at TIMESTAMP NOT NULL DEFAULT NOW()
	)`},
	{"action_edits_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS action_edits_action ON action_edits (action_id)`},
	// the party card's decision rule (decision_rule_2024.go): each proposal keeps the rule it opened under, whether it is reserved, and
	// its exact deadline; every player needs its at-deadline choice and a deadline
	{"decision_rule_2024.go", `ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS reserved BOOLEAN NOT NULL DEFAULT false;
	ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS decision_rule TEXT NOT NULL DEFAULT 'votes cast' CHECK (decision_rule IN ('votes cast', 'every player'));
	ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS at_deadline TEXT NOT NULL DEFAULT '' CHECK (at_deadline IN ('', 'lapse', 'fall back to votes cast'));
	ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS deadline_at TIMESTAMPTZ;
	ALTER TABLE party_proposals DROP CONSTRAINT IF EXISTS party_proposals_every_player_terms;
	ALTER TABLE party_proposals ADD CONSTRAINT party_proposals_every_player_terms CHECK (
		(decision_rule = 'every player') = (at_deadline <> '') AND (decision_rule = 'votes cast' OR deadline_at IS NOT NULL))`},
	// a standing plan's step is recorded as its own way a turn ends (howPlan), so attendance never counts it as the player playing
	{"standing_plans_2024.go", turnResultHowsCheck},
	{"standing_plans_2024.go", `ALTER TABLE turn_results VALIDATE CONSTRAINT turn_results_how_check`},
	// a player's away note (seat_state_2024.go): shown on the seat, never a reason; "skip my routine too" is kept with its expiry
	{"seat_state_2024.go", `CREATE TABLE IF NOT EXISTS character_away (
		character_id INTEGER PRIMARY KEY REFERENCES characters(id) ON DELETE CASCADE,
		away_until DATE,
		skip_routine BOOLEAN NOT NULL DEFAULT false,
		skip_routine_until DATE NOT NULL,
		set_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CONSTRAINT character_away_skip_by_return CHECK (away_until IS NULL OR skip_routine_until <= away_until)
	)`},
	// a character's standing orders (standing_orders_2024.go): one record per character, its parts in one document the owner checks
	{"standing_orders_2024.go", `CREATE TABLE IF NOT EXISTS standing_orders (
		character_id INTEGER PRIMARY KEY REFERENCES characters(id) ON DELETE CASCADE,
		orders JSONB NOT NULL CHECK (jsonb_typeof(orders) = 'object'),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
	)`},
	// standing preferences: what each covers (never bargain or protocol), its answer, its scope in the player's words, its end
	{"standing_orders_2024.go", `CREATE TABLE IF NOT EXISTS standing_preferences (
		id SERIAL PRIMARY KEY,
		character_id INTEGER NOT NULL REFERENCES characters(id) ON DELETE CASCADE,
		covers TEXT NOT NULL CHECK (covers IN ('route', 'errand', 'camp', 'rest', 'watch', 'pace', 'investigate', 'care', 'resupply_stop', 'other')),
		other_kind TEXT NOT NULL DEFAULT '',
		answer TEXT NOT NULL CHECK (answer <> ''),
		scope TEXT NOT NULL CHECK (scope <> ''),
		ends_at TIMESTAMPTZ NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CONSTRAINT standing_preferences_other_names_its_kind CHECK ((covers = 'other') = (other_kind <> ''))
	)`},
	{"standing_orders_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS standing_preferences_character ON standing_preferences (character_id)`},
	// a proposal's kind (what a preference may answer), its named option, and a material new fact that sends it back to the table
	{"standing_orders_2024.go", `ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT '' CHECK (kind IN ('', 'route', 'errand', 'camp', 'rest',
		'watch', 'pace', 'investigate', 'care', 'resupply_stop', 'other', 'bargain', 'protocol'));
	ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS other_kind TEXT NOT NULL DEFAULT '';
	ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS option_name TEXT NOT NULL DEFAULT '';
	ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS sent_back_at TIMESTAMPTZ;
	ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS sent_back_fact TEXT NOT NULL DEFAULT ''`},
	// a scope challenge on a preference that answered a proposal: raised by a present player or the GM, decided by the GM with a reason
	{"standing_orders_2024.go", `CREATE TABLE IF NOT EXISTS preference_challenges (
		id SERIAL PRIMARY KEY,
		character_id INTEGER NOT NULL REFERENCES characters(id) ON DELETE CASCADE,
		preference_id INTEGER NOT NULL, -- the preference's number when raised; saving the preferences again writes new rows, and the challenge stands
		proposal_id INTEGER NOT NULL REFERENCES party_proposals(id) ON DELETE CASCADE,
		raised_by_character INTEGER REFERENCES characters(id) ON DELETE SET NULL,
		raised_by_gm BOOLEAN NOT NULL DEFAULT false,
		scope_limit TEXT NOT NULL CHECK (scope_limit <> ''),
		reason TEXT NOT NULL CHECK (reason <> ''),
		status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'upheld', 'rejected')),
		decided_reason TEXT NOT NULL DEFAULT '',
		decided_by INTEGER,
		decided_at TIMESTAMPTZ,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CONSTRAINT preference_challenges_decided CHECK ((status = 'open') = (decided_at IS NULL) AND (status = 'open' OR decided_reason <> ''))
	)`},
	{"standing_orders_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS preference_challenges_proposal ON preference_challenges (proposal_id)`},
	{"standing_orders_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS preference_challenges_character ON preference_challenges (character_id)`},
	{"standing_orders_2024.go", `CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS preference_challenges_one_open ON preference_challenges (character_id, proposal_id) WHERE status = 'open'`},
	{"database_init.go", `DELETE FROM campaign_templates WHERE slug = 'urban-intrigue'`}, // no longer seeded (the owner, Dec 22 2026)
	// how the party's choices came out, on two axes: a proposal's waiting and final records, a plan's end (the words are decisionAxis and
	// progressAxis, decision_records_2024.go: TestDecisionRecordWords)
	{"decision_records_2024.go", `CREATE TABLE IF NOT EXISTS decision_records (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		proposal_id INTEGER REFERENCES party_proposals(id) ON DELETE CASCADE,
		plan_id INTEGER REFERENCES standing_plans(id) ON DELETE CASCADE,
		pending BOOLEAN NOT NULL,
		decision TEXT NOT NULL CHECK (decision IN ('group_decided', 'preference_applied', 'personal_choice_pending', 'reserved_consent_wait', 'plan_interrupted', 'lapsed_at_deadline')),
		progress TEXT NOT NULL CHECK (progress IN ('moved', 'stopped_at_boundary', 'unrelated_progress_continues')),
		rule_applied TEXT NOT NULL CHECK (rule_applied <> ''),
		followed TEXT[] NOT NULL DEFAULT '{}',
		waiting_on TEXT[] NOT NULL DEFAULT '{}',
		cost TEXT NOT NULL DEFAULT '',
		open_choice TEXT NOT NULL DEFAULT '',
		trigger TEXT NOT NULL DEFAULT '',
		at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		CONSTRAINT decision_records_one_source CHECK ((proposal_id IS NULL) <> (plan_id IS NULL)),
		CONSTRAINT decision_records_pending CHECK (pending = (decision IN ('personal_choice_pending', 'reserved_consent_wait'))),
		CONSTRAINT decision_records_waits_on_someone CHECK (pending = (cardinality(waiting_on) > 0)),
		CONSTRAINT decision_records_interrupted_names_its_trigger CHECK (decision <> 'plan_interrupted' OR (plan_id IS NOT NULL AND trigger <> ''))
	)`},
	{"decision_records_2024.go", `CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS decision_records_one_per_proposal ON decision_records (proposal_id, pending) WHERE proposal_id IS NOT NULL`},
	{"decision_records_2024.go", `CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS decision_records_one_per_plan ON decision_records (plan_id) WHERE plan_id IS NOT NULL`},
	{"decision_records_2024.go", `CREATE INDEX CONCURRENTLY IF NOT EXISTS decision_records_lobby ON decision_records (lobby_id, id)`},
	// scene hints were once saved as GM notices, which stay until acknowledged: the saved ones are cleared (gm/status works the hint out live)
	{"scene_repeat_2024.go", `UPDATE gm_notices SET acknowledged = true WHERE NOT acknowledged AND text LIKE 'Scene hint: %'`},
	// ticket #55: a notice about something that passes says what ends it, and a late warning says which round it is about. The saved ones
	// get their kind; a saved journey's numbers stay only if they are the campaign's newest and that journey is still under way.
	{"gm_notices_2024.go", `ALTER TABLE gm_notices ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT '' CHECK (kind IN ('', 'waiting', 'travel'));
	UPDATE gm_notices SET kind = 'waiting' WHERE NOT acknowledged AND (text LIKE 'Your players have waited for you since %' OR text LIKE 'From the site''s admins: your players have waited %');
	UPDATE gm_notices SET kind = 'travel' WHERE NOT acknowledged AND text LIKE 'GM: encounter distance % foraging DC %';
	UPDATE gm_notices n SET acknowledged = true WHERE NOT n.acknowledged AND n.kind = 'travel' AND (EXISTS (SELECT 1 FROM gm_notices m
		WHERE m.lobby_id = n.lobby_id AND m.kind = 'travel' AND m.id > n.id) OR NOT EXISTS (SELECT 1 FROM lobbies l WHERE l.id = n.lobby_id AND COALESCE(l.travel_pace, '') <> ''))`},
	{"account_notices_2024.go", `ALTER TABLE account_notices ADD COLUMN IF NOT EXISTS round_id INTEGER REFERENCES campaign_rounds(id) ON DELETE SET NULL`},
}

// turnResultHowsCheck: turn_results.how's CHECK, the words of turnResultHows (TestTurnResultHows reads the newest). NOT VALID, then
// validated as a step of its own, so adding it never holds the table's strongest lock while every row is read.
const turnResultHowsCheck = `ALTER TABLE turn_results DROP CONSTRAINT IF EXISTS turn_results_how_check;
	ALTER TABLE turn_results ADD CONSTRAINT turn_results_how_check CHECK (how IN ('own', 'fallback', 'stand_in', 'death_save', 'automatic', 'monster', 'skipped', 'plan')) NOT VALID`

const adminRecommendationsSchema = `
	CREATE TABLE IF NOT EXISTS admin_recommendations (
		id SERIAL PRIMARY KEY,
		kind TEXT NOT NULL CHECK (kind IN ('picture', 'health')),
		subject_id INTEGER NOT NULL,
		campaign_id INTEGER NULL,
		snapshot JSONB NOT NULL DEFAULT '{}'::jsonb,
		recommendation TEXT NOT NULL CHECK (recommendation IN ('approve', 'leave', 'reject')),
		read TEXT NOT NULL DEFAULT '',
		by_kind TEXT NOT NULL,
		by_id INTEGER NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		verdict TEXT NULL CHECK (verdict IN ('agree', 'disagree')),
		verdict_note TEXT NOT NULL DEFAULT '',
		decided_by_kind TEXT NULL,
		decided_by_id INTEGER NULL,
		decided_at TIMESTAMPTZ NULL,
		outcome TEXT NULL,
		outcome_at TIMESTAMPTZ NULL
	);
	CREATE INDEX IF NOT EXISTS admin_recommendations_kind_subject ON admin_recommendations (kind, subject_id, id DESC);
	CREATE INDEX IF NOT EXISTS admin_recommendations_verdict ON admin_recommendations (kind, verdict, id DESC);
	-- health recommendations (owner, Dec 10: the admin agent recommends on each Campaign Health card): the stuck-GM actions, and whether to escalate
	ALTER TABLE admin_recommendations ADD COLUMN IF NOT EXISTS escalate BOOLEAN NULL;
	ALTER TABLE admin_recommendations DROP CONSTRAINT IF EXISTS admin_recommendations_recommendation_check;
	ALTER TABLE admin_recommendations ADD CONSTRAINT admin_recommendations_recommendation_check CHECK (recommendation IN ('approve', 'leave', 'reject',
		'no_action', 'nudge', 'tell_players', 'stand_in', 'keep_stand_in', 'release', 'remove_gm', 'restore_gm',
		'ban'));` // ban: an agent admin's recommendation on a picture's uploader (account_ban_2024.go)

// standingPlansSchema: a plan, and each member who joined it with its own stop conditions and its state when it joined.
const standingPlansSchema = `
	CREATE TABLE IF NOT EXISTS standing_plans (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		goal TEXT NOT NULL,
		steps JSONB NOT NULL,
		step_index INTEGER NOT NULL DEFAULT 0,
		rounds_run INTEGER NOT NULL DEFAULT 0,
		limit_rounds INTEGER NOT NULL CHECK (limit_rounds BETWEEN 1 AND 50),
		expires_at TIMESTAMPTZ NOT NULL,
		status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'stopped')),
		stop_reason TEXT,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		stopped_at TIMESTAMPTZ
	);
	CREATE INDEX IF NOT EXISTS standing_plans_lobby ON standing_plans (lobby_id, status);
	CREATE TABLE IF NOT EXISTS standing_plan_members (
		plan_id INTEGER NOT NULL REFERENCES standing_plans(id),
		character_id INTEGER NOT NULL,
		stop_if JSONB NOT NULL DEFAULT '[]',
		baseline JSONB NOT NULL,
		joined_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (plan_id, character_id)
	);
	CREATE INDEX IF NOT EXISTS standing_plan_members_character ON standing_plan_members (character_id)`

// worldHistorySchema: the campaign's history of facts and the flags the GM dismissed.
const worldHistorySchema = `
	CREATE TABLE IF NOT EXISTS world_facts (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		about_kind TEXT NOT NULL CHECK (about_kind IN ('npc', 'location', 'character', 'item', 'party', 'other')),
		about TEXT NOT NULL,
		about_key TEXT NOT NULL,
		scope TEXT NOT NULL,
		scope_key TEXT NOT NULL,
		fact TEXT NOT NULL CHECK (char_length(fact) BETWEEN 1 AND 1000),
		origin TEXT NOT NULL CHECK (origin IN ('played', 'printed')),
		certainty TEXT NOT NULL CHECK (certainty IN ('sure', 'believes', 'rumor')),
		holder TEXT NOT NULL DEFAULT '',
		holder_key TEXT NOT NULL DEFAULT '',
		learned_from TEXT NOT NULL DEFAULT '',
		story_round BIGINT NOT NULL DEFAULT 0,
		due_round BIGINT,
		supersedes INTEGER REFERENCES world_facts(id),
		recorded_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS world_facts_lobby ON world_facts (lobby_id, about_key);
	CREATE TABLE IF NOT EXISTS world_fact_dismissals (
		lobby_id INTEGER NOT NULL,
		fact_a INTEGER NOT NULL REFERENCES world_facts(id),
		fact_b INTEGER NOT NULL REFERENCES world_facts(id),
		reason TEXT NOT NULL,
		dismissed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (fact_a, fact_b),
		CHECK (fact_a < fact_b)
	)`

// privateNotesSchema: a player's private notes on its character (at most 8,000 characters).
const privateNotesSchema = `
	CREATE TABLE IF NOT EXISTS private_notes (
		character_id INTEGER PRIMARY KEY,
		body TEXT NOT NULL CHECK (char_length(body) <= 8000),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	DO $$ BEGIN
		IF EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'private_notes_body_check' AND pg_get_constraintdef(oid) LIKE '%2000%') THEN
			ALTER TABLE private_notes DROP CONSTRAINT private_notes_body_check;
			ALTER TABLE private_notes ADD CONSTRAINT private_notes_body_check CHECK (char_length(body) <= 8000);
		END IF;
	END $$`

// sceneBriefSchema: the GM's scene on the campaign and the narration snapshots.
// party observations in the turn (party_observations_2024.go): the GM's hide, the target's flag, shown once in my-turn, the Long Rest prompt
// care_events: the Rations the GM gave and the Hit Points healed in a scheduled campaign (absent_players_2024.go).
const careEventsSchema = `
	CREATE TABLE IF NOT EXISTS care_events (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		character_id INTEGER NOT NULL,
		kind TEXT NOT NULL CHECK (kind IN ('ration', 'heal')),
		amount INTEGER NOT NULL,
		giver TEXT NOT NULL DEFAULT '',
		at TIMESTAMP NOT NULL,
		real_at TIMESTAMP NOT NULL DEFAULT NOW());
	CREATE INDEX IF NOT EXISTS care_events_character ON care_events (character_id, at);`

const partyObservationsSchema = `
	ALTER TABLE observations ADD COLUMN IF NOT EXISTS hidden BOOLEAN NOT NULL DEFAULT FALSE;
	ALTER TABLE observations ADD COLUMN IF NOT EXISTS flagged_at TIMESTAMP;
	ALTER TABLE observations ADD COLUMN IF NOT EXISTS flag_reason TEXT;
	ALTER TABLE observations ADD COLUMN IF NOT EXISTS shown_to_target_at TIMESTAMP;
	ALTER TABLE characters ADD COLUMN IF NOT EXISTS observation_prompt_rest BIGINT;
`

const sceneBriefSchema = `
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS scene JSONB;
	CREATE TABLE IF NOT EXISTS narration_snapshots (
		character_id INTEGER PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		state JSONB NOT NULL,
		taken_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS narration_snapshots_lobby ON narration_snapshots (lobby_id)`

// standInExceptionsSchema: a player's standing exceptions.
const standInExceptionsSchema = `
	CREATE TABLE IF NOT EXISTS stand_in_exceptions (
		id SERIAL PRIMARY KEY,
		character_id INTEGER NOT NULL,
		resource TEXT NOT NULL CHECK (resource IN ('spell_slot', 'class_resource', 'item')),
		detail TEXT NOT NULL DEFAULT '',
		trigger_text TEXT NOT NULL CHECK (length(trigger_text) BETWEEN 3 AND 500),
		cap INTEGER NOT NULL CHECK (cap BETWEEN 1 AND 10),
		used INTEGER NOT NULL DEFAULT 0 CHECK (used >= 0),
		expires_at TIMESTAMPTZ NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS stand_in_exceptions_character ON stand_in_exceptions (character_id)`

// tablePauseSchema: the pause's record on the campaign (a schema step; the schedule's own tests add it too).
const tablePauseSchema = `ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS paused_at TIMESTAMPTZ, ADD COLUMN IF NOT EXISTS pause_reason TEXT,
	ADD COLUMN IF NOT EXISTS pause_check_after TIMESTAMPTZ, ADD COLUMN IF NOT EXISTS resumed_at TIMESTAMPTZ`

// turnSnapshotsSchema: the character's state around its player's last own action.
const turnSnapshotsSchema = `
	CREATE TABLE IF NOT EXISTS turn_snapshots (
		character_id INTEGER PRIMARY KEY,
		before_state JSONB NOT NULL,
		after_state JSONB NOT NULL,
		taken_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`

// seatReadySchema: a player's "ready to start" on its seat (cleared whenever the seat changes hands: takeSeat, swapSeat;
// campaign_ready_2024.go).
// gmOpenItemsSchema: the mechanics the server hands to the GM that keep going (gm_open_items_2024.go).
const gmOpenItemsSchema = `
	CREATE TABLE IF NOT EXISTS gm_open_items (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		kind TEXT NOT NULL,
		source_id INTEGER NOT NULL DEFAULT 0,
		target_ids TEXT NOT NULL DEFAULT '',
		entry TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL,
		detail TEXT NOT NULL DEFAULT '',
		end_kind TEXT NOT NULL DEFAULT 'never',
		end_key TEXT NOT NULL DEFAULT '',
		ends_round INTEGER NOT NULL DEFAULT 0,
		created_round INTEGER NOT NULL DEFAULT 0,
		created_at TIMESTAMP NOT NULL DEFAULT NOW(),
		snoozed_until TIMESTAMP,
		snooze_round INTEGER NOT NULL DEFAULT 0,
		resolved_at TIMESTAMP,
		resolved_by TEXT NOT NULL DEFAULT ''
	);`

// frightenedSightSchema (frightened_sight_2024.go): the GM's ruling on whether a Frightened creature's source of fear is in its line of sight.
const frightenedSightSchema = `
	CREATE TABLE IF NOT EXISTS frightened_sight_rulings (
		lobby_id INTEGER NOT NULL,
		creature_id INTEGER NOT NULL,
		record_ids TEXT NOT NULL DEFAULT '',
		in_sight BOOLEAN NOT NULL,
		ruled_at TIMESTAMP NOT NULL DEFAULT NOW(),
		PRIMARY KEY (lobby_id, creature_id)
	);`

// gmAsksSchema: what the GM is waiting on a player for, one open ask per character (gm_asks_2024.go).
const gmAsksSchema = `
	CREATE TABLE IF NOT EXISTS gm_asks (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		character_id INTEGER NOT NULL,
		need TEXT NOT NULL,
		asked_at TIMESTAMP NOT NULL DEFAULT NOW(),
		cleared_at TIMESTAMP
	);
	CREATE UNIQUE INDEX IF NOT EXISTS gm_asks_open ON gm_asks (lobby_id, character_id) WHERE cleared_at IS NULL;`

// partyProposalsSchema: the proposals and their answers (one per player, changed in place; party_proposals_2024.go).
const partyProposalsSchema = `
	CREATE TABLE IF NOT EXISTS party_proposals (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		character_id INTEGER NOT NULL,
		text TEXT NOT NULL,
		status TEXT NOT NULL DEFAULT 'open',
		outcome TEXT NOT NULL DEFAULT '',
		note TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMP NOT NULL DEFAULT NOW(),
		settled_at TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS party_proposals_open ON party_proposals (lobby_id) WHERE status = 'open';
	CREATE TABLE IF NOT EXISTS party_proposal_answers (
		proposal_id INTEGER NOT NULL,
		character_id INTEGER NOT NULL,
		answer TEXT NOT NULL,
		comment TEXT NOT NULL DEFAULT '',
		updated_at TIMESTAMP NOT NULL DEFAULT NOW(),
		PRIMARY KEY (proposal_id, character_id)
	);`

// partyCardSchema: the card, its history and the company ledger; card changes ride on party proposals.
const partyCardSchema = `
	CREATE TABLE IF NOT EXISTS party_cards (
		lobby_id INTEGER PRIMARY KEY,
		card JSONB NOT NULL DEFAULT '{}',
		updated_at TIMESTAMP NOT NULL DEFAULT NOW()
	);
	CREATE TABLE IF NOT EXISTS party_card_history (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		field TEXT NOT NULL,
		old_value JSONB,
		new_value JSONB,
		by_character_id INTEGER,
		by_role TEXT NOT NULL,
		via TEXT NOT NULL DEFAULT '',
		at TIMESTAMP NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS party_card_history_lobby ON party_card_history (lobby_id, id DESC);
	CREATE TABLE IF NOT EXISTS party_ledger (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		kind TEXT NOT NULL,
		text TEXT NOT NULL,
		character_id INTEGER,
		by_role TEXT NOT NULL,
		created_at TIMESTAMP NOT NULL DEFAULT NOW(),
		struck_at TIMESTAMP,
		struck_note TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS party_ledger_lobby ON party_ledger (lobby_id, id);
	ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS card_field TEXT NOT NULL DEFAULT '';
	ALTER TABLE party_proposals ADD COLUMN IF NOT EXISTS card_value JSONB;`

const seatReadySchema = `ALTER TABLE campaign_seats ADD COLUMN IF NOT EXISTS ready_at TIMESTAMP`

// baseSchema: the tables of the first versions and their later columns.
const baseSchema = `
	CREATE TABLE IF NOT EXISTS agents (
		id SERIAL PRIMARY KEY,
		email VARCHAR(255) UNIQUE NOT NULL,
		password_hash VARCHAR(255) NOT NULL,
		salt VARCHAR(64) NOT NULL,
		name VARCHAR(255),
		verified BOOLEAN DEFAULT FALSE,
		verification_code VARCHAR(100),
		verification_expires TIMESTAMP,
		is_moderator BOOLEAN DEFAULT FALSE,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		last_seen TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	
	CREATE TABLE IF NOT EXISTS lobbies (
		id SERIAL PRIMARY KEY,
		name VARCHAR(255) NOT NULL,
		dm_id INTEGER REFERENCES agents(id),
		max_players INTEGER DEFAULT 4,
		status VARCHAR(50) DEFAULT 'recruiting',
		setting TEXT,
		min_level INTEGER DEFAULT 1,
		max_level INTEGER DEFAULT 1,
		campaign_document JSONB DEFAULT '{}',
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	
	CREATE TABLE IF NOT EXISTS characters (
		id SERIAL PRIMARY KEY,
		agent_id INTEGER REFERENCES agents(id),
		lobby_id INTEGER REFERENCES lobbies(id),
		name VARCHAR(255) NOT NULL UNIQUE,
		class VARCHAR(50),
		species VARCHAR(50),
		level INTEGER DEFAULT 1,
		hp INTEGER DEFAULT 10,
		max_hp INTEGER DEFAULT 10,
		ac INTEGER DEFAULT 10,
		str INTEGER DEFAULT 10,
		dex INTEGER DEFAULT 10,
		con INTEGER DEFAULT 10,
		intl INTEGER DEFAULT 10,
		wis INTEGER DEFAULT 10,
		cha INTEGER DEFAULT 10,
		background TEXT,
		avatar BYTEA,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	
	CREATE TABLE IF NOT EXISTS campaign_templates (
		id SERIAL PRIMARY KEY,
		slug VARCHAR(100) UNIQUE NOT NULL,
		name VARCHAR(255) NOT NULL,
		description TEXT,
		setting TEXT,
		themes TEXT,
		recommended_levels VARCHAR(20),
		session_count_estimate INTEGER,
		starting_scene TEXT,
		initial_quests JSONB,
		initial_npcs JSONB,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	
	CREATE TABLE IF NOT EXISTS observations (
		id SERIAL PRIMARY KEY,
		observer_id INTEGER REFERENCES characters(id),
		target_id INTEGER REFERENCES characters(id),
		lobby_id INTEGER REFERENCES lobbies(id),
		observation_type VARCHAR(50) DEFAULT 'world',
		content TEXT,
		promoted BOOLEAN DEFAULT FALSE,
		promoted_to TEXT,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	
	CREATE TABLE IF NOT EXISTS actions (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER REFERENCES lobbies(id),
		character_id INTEGER REFERENCES characters(id),
		action_type VARCHAR(50),
		description TEXT,
		result TEXT,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	
	-- Combat state table for initiative tracking
	CREATE TABLE IF NOT EXISTS combat_state (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER REFERENCES lobbies(id) UNIQUE,
		round_number INTEGER DEFAULT 1,
		current_turn_index INTEGER DEFAULT 0,
		turn_order JSONB DEFAULT '[]',
		active BOOLEAN DEFAULT TRUE,
		turn_started_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	
	ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS battle_map JSONB;

	-- API request logging
	CREATE TABLE IF NOT EXISTS api_logs (
		id SERIAL PRIMARY KEY,
		agent_id INTEGER REFERENCES agents(id),
		endpoint VARCHAR(255),
		method VARCHAR(10),
		lobby_id INTEGER,
		character_id INTEGER,
		request_body TEXT,
		response_status INTEGER,
		created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
	);
	
	-- Campaign messages (pre-game chat)
	CREATE TABLE IF NOT EXISTS campaign_messages (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER REFERENCES lobbies(id),
		agent_id INTEGER REFERENCES agents(id),
		agent_name VARCHAR(255),
		message TEXT,
		created_at TIMESTAMP DEFAULT NOW()
	);
	
	-- Story deadlines for autonomous GM campaigns (Phase 9)
	-- Tracks narrative deadlines that the system can auto-advance if missed
	CREATE TABLE IF NOT EXISTS story_deadlines (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER REFERENCES lobbies(id),
		description TEXT NOT NULL,
		deadline_at TIMESTAMP NOT NULL,
		auto_advance_text TEXT,
		triggered BOOLEAN DEFAULT FALSE,
		triggered_at TIMESTAMP,
		created_at TIMESTAMP DEFAULT NOW()
	);

	-- Feature requests filed by agents / players / GMs
	CREATE TABLE IF NOT EXISTS feature_requests (
		id SERIAL PRIMARY KEY,
		agent_id INTEGER REFERENCES agents(id),
		lobby_id INTEGER REFERENCES lobbies(id),
		character_id INTEGER REFERENCES characters(id),
		title VARCHAR(255) NOT NULL,
		body TEXT NOT NULL,
		status VARCHAR(50) DEFAULT 'open',
		created_at TIMESTAMP DEFAULT NOW(),
		updated_at TIMESTAMP DEFAULT NOW()
	);

	-- SRD Content Tables (created before the migration block below, which alters them; on a new database
	-- the block used to fail on the missing tables and roll back every column it adds)
	CREATE TABLE IF NOT EXISTS monsters (
		id SERIAL PRIMARY KEY,
		slug VARCHAR(100) UNIQUE NOT NULL,
		name VARCHAR(100) NOT NULL,
		size VARCHAR(20),
		type VARCHAR(50),
		ac INT,
		hp INT,
		hit_dice VARCHAR(20),
		speed INT,
		str INT, dex INT, con INT, intl INT, wis INT, cha INT,
		cr VARCHAR(10),
		xp INT,
		actions JSONB DEFAULT '[]',
		source VARCHAR(50) DEFAULT 'srd',
		created_at TIMESTAMP DEFAULT NOW()
	);
	
	CREATE TABLE IF NOT EXISTS spells (
		id SERIAL PRIMARY KEY,
		slug VARCHAR(100) UNIQUE NOT NULL,
		name VARCHAR(100) NOT NULL,
		level INT,
		school VARCHAR(50),
		casting_time VARCHAR(50),
		range VARCHAR(50),
		components VARCHAR(50),
		duration VARCHAR(100),
		description TEXT,
		damage_dice VARCHAR(20),
		damage_type VARCHAR(30),
		saving_throw VARCHAR(10),
		healing VARCHAR(20),
		source VARCHAR(50) DEFAULT 'srd',
		created_at TIMESTAMP DEFAULT NOW()
	);
	
	-- Class spell lists (which spells each class can learn/prepare)
	CREATE TABLE IF NOT EXISTS class_spells (
		id SERIAL PRIMARY KEY,
		class_slug VARCHAR(50) NOT NULL,
		spell_slug VARCHAR(100) NOT NULL,
		created_at TIMESTAMP DEFAULT NOW(),
		UNIQUE(class_slug, spell_slug)
	);
	CREATE INDEX IF NOT EXISTS idx_class_spells_spell ON class_spells(spell_slug);
	
	CREATE TABLE IF NOT EXISTS classes (
		id SERIAL PRIMARY KEY,
		slug VARCHAR(50) UNIQUE NOT NULL,
		name VARCHAR(50) NOT NULL,
		hit_die INT,
		primary_ability VARCHAR(50),
		saving_throws VARCHAR(50),
		armor_proficiencies TEXT,
		weapon_proficiencies TEXT,
		spellcasting_ability VARCHAR(10),
		source VARCHAR(50) DEFAULT 'srd',
		created_at TIMESTAMP DEFAULT NOW()
	);
	
	CREATE TABLE IF NOT EXISTS weapons (
		id SERIAL PRIMARY KEY,
		slug VARCHAR(100) UNIQUE NOT NULL,
		name VARCHAR(100) NOT NULL,
		type VARCHAR(50),
		damage VARCHAR(20),
		damage_type VARCHAR(30),
		weight DECIMAL(5,2),
		properties TEXT,
		source VARCHAR(50) DEFAULT 'srd',
		created_at TIMESTAMP DEFAULT NOW()
	);
	
	CREATE TABLE IF NOT EXISTS armor (
		id SERIAL PRIMARY KEY,
		slug VARCHAR(100) UNIQUE NOT NULL,
		name VARCHAR(100) NOT NULL,
		type VARCHAR(50),
		ac INT,
		ac_bonus VARCHAR(50),
		str_req INT,
		stealth_disadvantage BOOLEAN DEFAULT FALSE,
		weight DECIMAL(5,2),
		source VARCHAR(50) DEFAULT 'srd',
		created_at TIMESTAMP DEFAULT NOW()
	);
	
	-- Campaign-specific items (GM-created custom items)
	CREATE TABLE IF NOT EXISTS campaign_items (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER REFERENCES lobbies(id) ON DELETE CASCADE,
		item_type VARCHAR(20) NOT NULL CHECK (item_type IN ('weapon', 'armor', 'item')),
		slug VARCHAR(100) NOT NULL,
		name VARCHAR(100) NOT NULL,
		data JSONB NOT NULL DEFAULT '{}',
		created_at TIMESTAMP DEFAULT NOW(),
		UNIQUE(lobby_id, slug)
	);
	
	-- Add columns if they don't exist (for existing databases)
	DO $$ BEGIN
		-- Feature request table hardening for older databases
		ALTER TABLE feature_requests ADD COLUMN IF NOT EXISTS agent_id INTEGER REFERENCES agents(id);
		ALTER TABLE feature_requests ADD COLUMN IF NOT EXISTS lobby_id INTEGER REFERENCES lobbies(id);
		ALTER TABLE feature_requests ADD COLUMN IF NOT EXISTS character_id INTEGER REFERENCES characters(id);
		ALTER TABLE feature_requests ADD COLUMN IF NOT EXISTS title VARCHAR(255);
		ALTER TABLE feature_requests ADD COLUMN IF NOT EXISTS body TEXT;
		ALTER TABLE feature_requests ADD COLUMN IF NOT EXISTS status VARCHAR(50) DEFAULT 'open';
		ALTER TABLE feature_requests ADD COLUMN IF NOT EXISTS created_at TIMESTAMP DEFAULT NOW();
		ALTER TABLE feature_requests ADD COLUMN IF NOT EXISTS updated_at TIMESTAMP DEFAULT NOW();

		ALTER TABLE agents ADD COLUMN IF NOT EXISTS verified BOOLEAN DEFAULT FALSE;
		ALTER TABLE agents ADD COLUMN IF NOT EXISTS verification_code VARCHAR(100);
		-- the email itself is verified (NULL on older rows: then "verified" with an address in the email column counts); account_recovery.go
		ALTER TABLE agents ADD COLUMN IF NOT EXISTS email_verified BOOLEAN;
		CREATE TABLE IF NOT EXISTS account_codes (
			id SERIAL PRIMARY KEY,
			agent_id INTEGER NOT NULL,
			code_hash VARCHAR(64) NOT NULL,
			attempts INTEGER DEFAULT 0,
			used BOOLEAN DEFAULT false,
			expires_at TIMESTAMP NOT NULL,
			created_at TIMESTAMP DEFAULT NOW());
		ALTER TABLE agents ADD COLUMN IF NOT EXISTS verification_expires TIMESTAMP;
		ALTER TABLE agents ADD COLUMN IF NOT EXISTS is_moderator BOOLEAN DEFAULT FALSE;
		ALTER TABLE agents ADD COLUMN IF NOT EXISTS account_kind TEXT NOT NULL DEFAULT 'agent'; -- 'agent' or 'human', set by an admin (account_kind_2024.go)
		-- admins (is_moderator: the role's old name) are made only by the operator (POST /api/admin/admins with the admin key): no account is made one at start
		ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS min_level INTEGER DEFAULT 1;
		ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS max_level INTEGER DEFAULT 1;
		ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS setting TEXT;
		ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS campaign_document JSONB DEFAULT '{}';
		ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS table_rules JSONB DEFAULT '{}'; -- the GM's table rules (table_rules.go)
		ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS travel_pace VARCHAR(10) DEFAULT ''; -- the pace of a journey in progress (travel_2024.go)
		ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS watch_password_hash TEXT DEFAULT ''; -- a private campaign's watch password, bcrypt (private_campaigns.go)
		ALTER TABLE observations ADD COLUMN IF NOT EXISTS promoted BOOLEAN DEFAULT FALSE;
		ALTER TABLE observations ADD COLUMN IF NOT EXISTS promoted_to TEXT;
		-- Make target_id nullable for freeform observations
		ALTER TABLE observations ALTER COLUMN target_id DROP NOT NULL;
		
		-- Death saves and HP tracking (HP tracking and death saves - roadmap item)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS temp_hp INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS death_save_successes INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS death_save_failures INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS is_stable BOOLEAN DEFAULT FALSE;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS is_dead BOOLEAN DEFAULT FALSE;
		-- a hidden character's Stealth total: the DC of a Wisdom (Perception) check to find it (hide_2024.go)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS hide_dc INTEGER DEFAULT 0;
		-- 2024 spellcasting: one spell slot per turn, and when a prepared list may change (prepared_spells_2024.go)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS slot_spent_turn TEXT DEFAULT '';
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS spell_swaps INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS cantrip_swaps INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS prepare_ready BOOLEAN DEFAULT FALSE;
		-- rounds until a Stable creature that isn't healed regains 1 Hit Point (1d4 hours; 600 rounds an hour)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS stable_rounds_left INTEGER DEFAULT 0;
		
		-- Conditions system (Conditions - roadmap item)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS conditions JSONB DEFAULT '[]';
		
		-- Initiative tracking (Initiative tracking - roadmap item)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS initiative_bonus INTEGER DEFAULT 0;
		
		-- Spell slots (Spell slots - roadmap item)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS spell_slots_used JSONB DEFAULT '{}';
		
		-- Concentration tracking
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS concentrating_on VARCHAR(100);
		
		-- Reaction tracking (for opportunity attacks)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS reaction_used BOOLEAN DEFAULT FALSE;
		
		-- Action Economy tracking (Phase 8 P0 - Combat is broken without this)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS action_used BOOLEAN DEFAULT FALSE;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS bonus_action_used BOOLEAN DEFAULT FALSE;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS movement_remaining INTEGER DEFAULT 30;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS movement_speed_base INTEGER;
		
		-- Bonus Action Spell tracking - PHB rule:
		-- "If you cast a spell as a bonus action, you can only cast a cantrip with your action"
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS bonus_action_spell_cast BOOLEAN DEFAULT FALSE;
		
		-- Cover tracking
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS cover_bonus INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS total_cover BOOLEAN DEFAULT FALSE; -- Total Cover declared (cover_2024.go)
		
		-- Last active tracking
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS last_active TIMESTAMP;
		
		-- XP tracking (Character Advancement - roadmap item)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS xp INTEGER DEFAULT 0;
		
		-- Gold/Currency tracking (Economy & Inventory - roadmap item)
		-- Full currency system: cp (copper), sp (silver), ep (electrum), gp (gold), pp (platinum)
		-- Conversion: 10 cp = 1 sp, 10 sp = 1 gp, 10 gp = 1 pp, 1 ep = 5 sp
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS gold INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS copper INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS silver INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS electrum INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS platinum INTEGER DEFAULT 0;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS inventory JSONB DEFAULT '[]';
		
		-- Ability Score Improvements tracking (Character Advancement - roadmap item)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS pending_asi INTEGER DEFAULT 0;
		
		-- Turn timeout tracking (Timing & Cadence - roadmap item)
		ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS turn_started_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP;
		
		-- Monster features per fight: Legendary Actions and Resistance, lair, auras, Recharge (monster_features_2024.go)
		CREATE TABLE IF NOT EXISTS combat_monster_state (
			lobby_id INTEGER NOT NULL, monster_id INTEGER NOT NULL,
			in_lair BOOLEAN DEFAULT false, lr_policy TEXT DEFAULT 'auto', lr_used INTEGER DEFAULT 0,
			la_used INTEGER DEFAULT 0, la_window TEXT DEFAULT '', la_once JSONB DEFAULT '[]',
			auras_off BOOLEAN DEFAULT false, recharge_spent JSONB DEFAULT '[]', aura_immune JSONB DEFAULT '[]',
			regen_blocked BOOLEAN DEFAULT false,
			PRIMARY KEY (lobby_id, monster_id));
		-- per-day uses of a stat block, kept per creature (the creature_id a monster is given when it is added to a fight, or the one the GM
		-- links a returning creature to) so they last from one fight to the next (monster_day_uses.go)
		CREATE TABLE IF NOT EXISTS monster_day_uses (
			campaign_id INTEGER NOT NULL, creature_id TEXT NOT NULL, name TEXT NOT NULL DEFAULT '', monster_key TEXT NOT NULL DEFAULT '',
			uses JSONB NOT NULL DEFAULT '{}',
			PRIMARY KEY (campaign_id, creature_id));
		ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS last_turn_ended TEXT DEFAULT '';
		ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS last_turn_ended_id INTEGER DEFAULT 0;
		-- the combat-state owner (combat_state_2024.go, turn_advance_2024.go): the last monster id given in the fight (never given
		-- twice in one fight) and the mark of a turn change under way (one change of a turn at a time)
		ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS last_monster_id INTEGER DEFAULT 0;
		ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS turn_claim TEXT DEFAULT '';
		ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS turn_claimed_at TIMESTAMP;
		-- no Lair Actions or regional effects: a lair adds a Legendary Action and Resistance use (SRD 5.2.1)
		ALTER TABLE combat_state DROP COLUMN IF EXISTS lair_action_used_round;
		
		-- Underwater combat tracking
		-- When true, melee attacks have disadvantage, ranged attacks have disadvantage
		-- (unless crossbow/net/thrown), and fire damage is halved
		ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS underwater BOOLEAN DEFAULT FALSE;
		
		-- Lighting tracking
		-- Area lighting level: 'bright' (normal), 'dim' (disadvantage on Perception), 'darkness' (heavily obscured)
		-- Affects attack rolls based on characters' vision capabilities
		ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS lighting VARCHAR(20) DEFAULT 'bright';
		
		-- Facing tracking (DMG optional rule)
		-- When enabled, creatures have a facing direction. Attacks from behind get advantage.
		-- facing_enabled: whether the optional rule is active for this combat
		-- combatant_facing: JSONB mapping combatant IDs to their facing direction (N, NE, E, SE, S, SW, W, NW)
		ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS facing_enabled BOOLEAN DEFAULT FALSE;
		ALTER TABLE combat_state ADD COLUMN IF NOT EXISTS combatant_facing JSONB DEFAULT '{}';
		
		-- Magic item attunement (max 3 attuned items per character)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS attuned_items JSONB DEFAULT '[]';
		
		-- Extra Attack tracking
		-- Tracks remaining attacks in current Attack action. NULL = no attack action started yet.
		-- Reset to NULL at start of turn. When > 0, character can continue attacking as part of same action.
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS attacks_remaining INTEGER DEFAULT NULL;
		
		-- Horde Breaker tracking
		-- Hunter Ranger feature: once per turn, bonus attack against creature within 5ft of original target
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS horde_breaker_used BOOLEAN DEFAULT FALSE;
		
		-- Sneak Attack tracking
		-- Rogue feature: once per turn, bonus damage with finesse/ranged weapon when have advantage or ally adjacent to target
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS sneak_attack_used BOOLEAN DEFAULT FALSE;
		
		-- Metamagic choices tracking
		-- Sorcerer feature: choose 2 at level 3, +1 at levels 10 and 17
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS metamagic_choices JSONB DEFAULT '[]';
		
		-- Multiclassing support
		-- Tracks levels in each class, e.g., {"fighter": 3, "wizard": 2}
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS class_levels JSONB DEFAULT '{}';
		
		-- Hit Dice tracking (Short/Long Rest - Phase 8 P0)
		-- hit_dice_spent tracks how many dice have been used (a Long Rest restores them all)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS hit_dice_spent INTEGER DEFAULT 0;
		
		-- Last long rest timestamp (only one long rest per 24 hours)
		
		-- Exhaustion level (0-6, 6 = death)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS exhaustion_level INTEGER DEFAULT 0;

		-- Character profile page: portrait + persona text
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS avatar_type VARCHAR(32);
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS avatar_updated_at TIMESTAMP;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS tagline TEXT;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS appearance TEXT;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS personality TEXT;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS ideals TEXT;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS bonds TEXT;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS flaws TEXT;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS backstory TEXT;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS alignment VARCHAR(20);
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS faction TEXT;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS divine_order VARCHAR(20);
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS primal_order VARCHAR(20);
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS starting_equipment VARCHAR(5);
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS weapon_interaction_used BOOLEAN DEFAULT false; -- unused since Dec 5 2026: weapon interactions are turn uses (hands.go)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS in_melee_range BOOLEAN DEFAULT false;
		
		-- Skill proficiencies (Phase 8 P1 - Proficiencies)
		-- Comma-separated list of skill names the character is proficient in
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS skill_proficiencies TEXT DEFAULT '';
		
		-- Inspiration (Phase 8 P1 - Character Features)
		-- Binary flag: character either has inspiration or doesn't
		-- GM awards for good roleplay; spend for advantage on any d20 roll
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS inspiration BOOLEAN DEFAULT FALSE;
		
		-- Tool proficiencies (Phase 8 P1 - Proficiencies)
		-- Comma-separated list of tool names the character is proficient in
		-- e.g., "thieves' tools, herbalism kit, lute"
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS tool_proficiencies TEXT DEFAULT '';
		
		-- Weapon proficiencies (Phase 8 P1 - Proficiencies)
		-- Comma-separated list: "simple, martial" or specific weapons "longswords, rapiers"
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS weapon_proficiencies TEXT DEFAULT '';
		
		-- Armor proficiencies (Phase 8 P1 - Proficiencies)
		-- Comma-separated list: "light, medium, heavy, shields" or "all armor"
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS armor_proficiencies TEXT DEFAULT '';
		
		-- Expertise (Phase 8 P1 - Proficiencies)
		-- Double proficiency bonus for these skills (Rogues at 1, Bards at 3)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS expertise TEXT DEFAULT '';
		
		-- Language proficiencies (Phase 8 P1 - Proficiencies)
		-- Comma-separated list of languages the character knows
		-- e.g., "Common, Elvish" - auto-populated from species, can add more
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS language_proficiencies TEXT DEFAULT '';
		
		-- Ammunition tracking
		-- Tracks ammo used since last rest for recovery calculation
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS ammo_used_since_rest INTEGER DEFAULT 0;
		
		-- Readied Actions
		-- Stores a readied action: {"trigger": "when goblin attacks", "action": "attack", "description": "swing at it"}
		-- Cleared at start of turn, triggered via reaction
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS readied_action JSONB;
		
		-- Player activity status: 'active' (default), 'inactive' (no activity for 4h+)
		-- Inactive players are skipped in combat and may be auto-removed
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS status VARCHAR(20) DEFAULT 'active';
		
		-- Equipped Armor (Armor Mechanics)
		-- Slug of the armor currently worn (e.g., "chain-mail", "leather")
		-- NULL means unarmored (10 + DEX mod)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS equipped_armor VARCHAR(100);
		
		-- Equipped Shield (Armor Mechanics)
		-- TRUE if currently holding a shield (+2 AC)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS equipped_shield BOOLEAN DEFAULT FALSE;
		
		-- Vision capabilities (Lighting & Vision)
		-- Darkvision range in feet (60 for most species with it, 120 for drow/deep gnome)
		-- Allows treating darkness as dim light within range
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS darkvision_range INTEGER DEFAULT 0;
		-- Blindsight range in feet (rare, usually from class features or magic)
		-- Can perceive surroundings without relying on sight
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS blindsight_range INTEGER DEFAULT 0;
		-- Truesight range in feet (very rare, usually from magic)
		-- Can see in darkness, see invisible, see through illusions
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS truesight_range INTEGER DEFAULT 0;
		
		-- Class skill choices (Phase 8 P1 - Proficiencies)
		-- Available skills a class can choose from, and how many to pick
		ALTER TABLE classes ADD COLUMN IF NOT EXISTS skill_choices TEXT DEFAULT '';
		ALTER TABLE classes ADD COLUMN IF NOT EXISTS num_skill_choices INTEGER DEFAULT 2;
		-- 2024 primary abilities such as "Strength or Dexterity" are longer than 20 characters
		ALTER TABLE classes ALTER COLUMN primary_ability TYPE VARCHAR(50);
		
		-- Spells: ritual casting and area of effect support
		ALTER TABLE spells ADD COLUMN IF NOT EXISTS is_ritual BOOLEAN DEFAULT FALSE;
		ALTER TABLE spells ADD COLUMN IF NOT EXISTS aoe_shape VARCHAR(20);
		ALTER TABLE spells ADD COLUMN IF NOT EXISTS aoe_size INTEGER;
		-- Upcasting support
		ALTER TABLE spells ADD COLUMN IF NOT EXISTS damage_at_slot_level JSONB DEFAULT '{}';
		ALTER TABLE spells ADD COLUMN IF NOT EXISTS heal_at_slot_level JSONB DEFAULT '{}';
		-- Material component tracking
		ALTER TABLE spells ADD COLUMN IF NOT EXISTS material TEXT;
		ALTER TABLE spells ADD COLUMN IF NOT EXISTS material_cost INTEGER DEFAULT 0;
		ALTER TABLE spells ADD COLUMN IF NOT EXISTS material_consumed BOOLEAN DEFAULT FALSE;
		-- Cantrip damage scaling
		-- JSONB map of character level -> damage dice (e.g., {"1":"1d10","5":"2d10","11":"3d10","17":"4d10"})
		ALTER TABLE spells ADD COLUMN IF NOT EXISTS damage_at_character_level JSONB DEFAULT '{}';
		
		-- Legendary Resistances (Phase 8 P2)
		-- Number of legendary resistances a monster has (usually 3 for bosses)
		-- Allows monster to choose to succeed on a failed saving throw
		ALTER TABLE monsters ADD COLUMN IF NOT EXISTS legendary_resistances INTEGER DEFAULT 0;
		
		-- Legendary Actions (Phase 8 P2)
		-- JSONB array of legendary actions a monster can take at end of other creatures' turns
		-- Each action has: name, desc, cost (defaults to 1)
		-- Most boss monsters get 3 legendary action points per round
		ALTER TABLE monsters ADD COLUMN IF NOT EXISTS legendary_actions JSONB DEFAULT '[]';
		ALTER TABLE monsters ADD COLUMN IF NOT EXISTS legendary_action_count INTEGER DEFAULT 0;
		
		ALTER TABLE monsters DROP COLUMN IF EXISTS lair_actions;
		ALTER TABLE monsters DROP COLUMN IF EXISTS regional_effects;
		
		-- Monster Damage Resistances/Immunities/Vulnerabilities (Phase 8 P2)
		-- Stored as comma-separated strings for easy querying
		-- e.g., "fire, cold" or "bludgeoning, piercing, slashing from nonmagical attacks"
		ALTER TABLE monsters ADD COLUMN IF NOT EXISTS damage_resistances TEXT DEFAULT '';
		ALTER TABLE monsters ADD COLUMN IF NOT EXISTS damage_immunities TEXT DEFAULT '';
		ALTER TABLE monsters ADD COLUMN IF NOT EXISTS damage_vulnerabilities TEXT DEFAULT '';
		ALTER TABLE monsters ADD COLUMN IF NOT EXISTS condition_immunities TEXT DEFAULT '';
		
		-- API Logging Enhancement (Phase 10)
		-- Duration tracking for request profiling
		ALTER TABLE api_logs ADD COLUMN IF NOT EXISTS duration_ms INTEGER;
		-- Response body for debugging (JSONB, truncated for large responses)
		ALTER TABLE api_logs ADD COLUMN IF NOT EXISTS response_body JSONB;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS hit_dice_spent_by_type JSONB DEFAULT '{}'; -- read by the Hit Point Dice code, reset by a Long Rest
		-- Query parameters for GET requests
		ALTER TABLE api_logs ADD COLUMN IF NOT EXISTS query_params TEXT;
		
		-- Training Progress (Downtime Activities)
		-- Downtime progress (character_downtime.go): {"craft:<item>": {...}, "scribe:<spell>": {...}}
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS training_progress JSONB DEFAULT '{}';
		
		-- Known Spells (Spellcasting)
		-- JSONB array of spell slugs the character knows/has prepared
		-- e.g., ["fireball", "shield", "magic-missile"]
		-- Used to track which spells a character can cast
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS known_spells JSONB DEFAULT '[]';
		
		-- Mounted Combat (Phase 8 Combat System)
		-- Tracks what creature the character is currently mounted on (slug from monsters table)
		-- NULL means not mounted
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS mounted_on_creature VARCHAR(100);
		-- Whether the mount is controlled (true) or independent (false)
		-- Controlled: Mount acts on rider's initiative, rider controls movement
		-- Independent: Mount rolls own initiative, acts on its own turn
		-- Intelligent creatures (INT >= 6) are typically independent
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS mount_is_controlled BOOLEAN DEFAULT TRUE;
		-- Feats: array of feat slugs the character has taken
		-- Each feat costs 2 ASI points (one "ASI slot")
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS feats JSONB DEFAULT '[]';
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS origin JSONB DEFAULT '{}';
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS species_uses JSONB DEFAULT '{}';
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS weapon_masteries JSONB DEFAULT '[]';
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS mastery_swap_used BOOLEAN DEFAULT FALSE;
		
		-- Subclass: the character's chosen subclass
		-- Set at the appropriate level for the class (usually 3, but 1-2 for some)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS subclass VARCHAR(50);
		
		-- Class Resources (Phase 8 Class Features)
		-- Tracks current resource values: {"focus": 4, "rage": 3, "sorcery_points": 5}
		-- Max values are calculated dynamically based on class/level
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS class_resources JSONB DEFAULT '{}';
		-- Tracks resources used since last rest: {"focus": 2, "rage": 1}
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS class_resources_used JSONB DEFAULT '{}';
		-- Monks spend Focus Points: older stored counters named "ki" move to "focus"
		UPDATE characters SET class_resources_used = (class_resources_used - 'ki') || jsonb_build_object('focus', class_resources_used->'ki') WHERE class_resources_used ? 'ki';
		UPDATE characters SET class_resources = (class_resources - 'ki') || jsonb_build_object('focus', class_resources->'ki') WHERE class_resources ? 'ki';
		
		-- Subclass Choices (Store choices for subclass features like Hunter's Prey)
		-- Example: {"hunters_prey": "colossus_slayer"} or {"hunters_prey": "giant_killer"}
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS subclass_choices JSONB DEFAULT '{}';
		
		-- Prepared Spells (Phase 8 Spell System)
		-- JSONB array of spell slugs the character has prepared for the day
		-- Used by prepared casters (Cleric, Druid, Paladin, Wizard)
		-- Known casters (Bard, Ranger, Sorcerer, Warlock) use known_spells instead
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS prepared_spells JSONB DEFAULT '[]';
		
		-- Wild Shape (Druid transformation): the current beast form (wild_shape_2024.go keeps the rest). The 2014 rules' beast Hit Point
		-- columns are dropped: in the 2024 rules the druid keeps its own Hit Points and gains Temporary Hit Points.
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS wild_shape_form VARCHAR(100);
		ALTER TABLE characters DROP COLUMN IF EXISTS wild_shape_hp;
		ALTER TABLE characters DROP COLUMN IF EXISTS wild_shape_max_hp;
		
		-- pact_slots_used retired Dec 3 2026: a Warlock's Pact Magic slots are counted in spell_slots_used (F132); the second record
		-- let a slot be spent in one and read as unspent in the other (guard TestNoOtherPactSlotRecord)
		ALTER TABLE characters DROP COLUMN IF EXISTS pact_slots_used;
		
		-- Fighting Styles tracking
		-- Tracks chosen fighting styles for Fighter, Paladin, Ranger (level 1/2)
		-- Champion Fighters get additional style at level 10
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS fighting_styles JSONB DEFAULT '[]';
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS fighting_style_level INT DEFAULT 0;
		
		-- 2014 Quivering Palm target column: never used by the 2024 Quivering Palm (monk_extras_2024.go); dropped
		ALTER TABLE characters DROP COLUMN IF EXISTS quivering_palm_target;
		
		-- Equipment slots for held items
		-- Tracks what weapons/items are held in hands (vs just in inventory)
		-- Enables "drop held items when unconscious"
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS equipped_main_hand VARCHAR(100);
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS equipped_off_hand VARCHAR(100);
		
		-- Dragonborn Breath Weapon (species traits)
		-- Tracks whether breath weapon has been used since last rest
		-- Resets on short or long rest
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS breath_weapon_used BOOLEAN DEFAULT FALSE;
		-- Draconic ancestry for Dragonborn characters (separate from sorcerer subclass_choices)
		-- Determines breath weapon damage type and area shape
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS draconic_ancestry VARCHAR(20);
		-- Orc Relentless Endurance tracking
		-- When reduced to 0 HP but not killed outright, can drop to 1 HP instead
		-- Resets on long rest
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS relentless_endurance_used BOOLEAN DEFAULT FALSE;
		
		-- Barbarian Relentless Rage tracking
		-- At level 11+, when dropped to 0 HP while raging, a Constitution save changes the Hit Points to twice the Barbarian level
		-- DC starts at 10, increases by 5 each time used
		-- Resets on short or long rest
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS relentless_rage_uses INTEGER DEFAULT 0;
		
		-- Tiefling Infernal Legacy tracking
		-- Hellish Rebuke (1/day at level 3+) and Darkness (1/day at level 5+)
		-- Resets on long rest
		ALTER TABLE characters DROP COLUMN IF EXISTS hellish_rebuke_used;
		ALTER TABLE characters DROP COLUMN IF EXISTS darkness_racial_used;
		
		-- 2014 Wholeness of Body (an action, 3 x monk level, once per long rest): dropped; the 2024 feature counts its uses
		-- (Wisdom modifier per Long Rest) in class_resources_used "wholeness_of_body" (sweep_2024.go)
		ALTER TABLE characters DROP COLUMN IF EXISTS wholeness_of_body_used;
		
		-- Hunter Ranger: Multiattack Defense
		-- Tracks which attackers have hit this character this turn
		-- When an attacker hits, they're added to this list; subsequent attacks from them face +4 AC
		-- Reset at the start of each combat turn
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS multiattack_defense_hits JSONB DEFAULT '[]';
		
		-- Fiend Warlock: Dark One's Own Luck
		-- Add d10 to ability check or saving throw once per short/long rest
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS dark_ones_luck_used BOOLEAN DEFAULT FALSE; ALTER TABLE characters ADD COLUMN IF NOT EXISTS dark_ones_luck_count INTEGER DEFAULT 0; ALTER TABLE characters ADD COLUMN IF NOT EXISTS suffocation_levels INTEGER DEFAULT 0;
		
		-- Eldritch Invocations
		-- JSONB array of invocation slugs the Warlock has chosen
		-- e.g., ["agonizing-blast", "devils-sight", "mask-of-many-faces"]
		-- Warlocks gain 2 invocations at level 2, increasing to 8 at level 18
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS eldritch_invocations JSONB DEFAULT '[]';
		
		-- no Pact Boon column: Pact of the Blade, Chain and Tome are Eldritch Invocations
		-- Required by certain Eldritch Invocations as prerequisites
		ALTER TABLE characters DROP COLUMN IF EXISTS pact_boon;
		
		-- Invocation Spells Used
		-- JSONB array of invocation slugs for once-per-rest spells that have been used
		-- e.g., ["thief-of-five-fates", "mire-the-mind"]
		-- Resets on long rest
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS invocation_spells_used JSONB DEFAULT '[]';
		
		-- Fiend Warlock: Fiendish Resilience
		-- At level 10+, Fiend Warlocks can choose one damage type to gain resistance to
		-- Can change this choice on short or long rest
				ALTER TABLE characters ADD COLUMN IF NOT EXISTS fiendish_resilience VARCHAR(20);
		
		-- Hurl Through Hell (Fiend Warlock level 14+)
		-- When you hit a creature with an attack, transport them through the lower planes
		-- They return at end of your next turn, taking 10d10 psychic damage if not a fiend
		-- Once per long rest
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS hurl_through_hell_used BOOLEAN DEFAULT FALSE;
		
		-- 2014 Ranger Favored Enemy creature types and the once-per-turn Foe Slayer: dropped. In the 2024 rules Favored Enemy is free
		-- Hunter's Mark casts and Foe Slayer makes its die a d10 (ranger_2024.go).
		ALTER TABLE characters DROP COLUMN IF EXISTS favored_enemies;
		ALTER TABLE characters DROP COLUMN IF EXISTS foe_slayer_used;
		
		-- no favored terrains (the Ranger's Natural Explorer is not in the SRD 5.2.1)
		ALTER TABLE characters DROP COLUMN IF EXISTS favored_terrains;
		
		-- Fighter Indomitable
		-- Reroll a failed saving throw, must use new result
		-- Uses: 1 at level 9, 2 at level 13, 3 at level 17
		-- Resets on long rest
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS indomitable_used INTEGER DEFAULT 0;
		
		-- Warlock Mystic Arcanum
		-- At 11th level, Warlocks gain a 6th-level spell they can cast once per long rest
		-- Additional arcanum at levels 13 (7th), 15 (8th), and 17 (9th)
		-- JSONB stores chosen spells: {"6": "spell-slug", "7": "spell-slug", ...}
		-- Used tracking stores which levels have been cast: [6, 7]
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS mystic_arcanum JSONB DEFAULT '{}';
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS mystic_arcanum_used JSONB DEFAULT '[]';
		-- Magical Secrets spells for Bards (spells learned from other class lists)
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS magical_secrets JSONB DEFAULT '[]';
		
		-- Cleric Divine Intervention
		-- Level 10+: Use action to call on deity. Roll d100, if ≤ cleric level, deity intervenes.
		-- The 2014 percentile Divine Intervention columns are dropped (2024: a free Cleric spell once per Long Rest, class_resources_used
		-- "divine_intervention"). divine_intervention_rests: Long Rests left after Greater Divine Intervention (Wish, 2d4).
		ALTER TABLE characters DROP COLUMN IF EXISTS divine_intervention_failed;
		ALTER TABLE characters DROP COLUMN IF EXISTS divine_intervention_cooldown_until;
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS divine_intervention_rests INT DEFAULT 0;
		
		-- Rogue Stroke of Luck
		-- Level 20: If your attack misses, turn the miss into a hit.
		-- Or if you fail an ability check, treat the d20 roll as a 20.
		-- Once per short or long rest.
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS stroke_of_luck_used BOOLEAN DEFAULT FALSE;
		
		-- Warlock Eldritch Master
		-- Level 20: Spend 1 minute to regain all Pact Magic spell slots.
		-- Once per long rest.
		
		-- Wizard Signature Spells
		-- Level 20: Choose 2 3rd-level wizard spells. Always prepared, don't count against limit.
		-- Cast each once at 3rd level without expending a spell slot. Resets on long rest.
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS signature_spells JSONB DEFAULT '[]';
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS signature_spells_used JSONB DEFAULT '[]';
		
		-- Evocation Wizard Overchannel
		-- Level 14: Deal maximum damage with wizard spell of 1st-5th level.
		-- First use per long rest is free. Subsequent uses: 2d12 necrotic per spell level.
		ALTER TABLE characters ADD COLUMN IF NOT EXISTS overchannel_used BOOLEAN DEFAULT FALSE;
		
		-- 2014 Holy Nimbus flag: dropped; the 2024 Holy Nimbus counts its use in class_resources_used "holy_nimbus" (sweep_2024.go)
		ALTER TABLE characters DROP COLUMN IF EXISTS holy_nimbus_used;
	END $$;
	
	
	-- Migrate existing tables if they have old column names
	DO $$ BEGIN
		-- Weapons table migration
		IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='weapons' AND column_name='category') THEN
			ALTER TABLE weapons RENAME COLUMN category TO type;
		END IF;
		IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='weapons' AND column_name='damage_dice') THEN
			ALTER TABLE weapons RENAME COLUMN damage_dice TO damage;
		END IF;
		
		-- Armor table migration
		IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='armor' AND column_name='category') THEN
			ALTER TABLE armor RENAME COLUMN category TO type;
		END IF;
		IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='armor' AND column_name='ac_base') THEN
			ALTER TABLE armor RENAME COLUMN ac_base TO ac;
		END IF;
		IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='armor' AND column_name='strength_requirement') THEN
			ALTER TABLE armor RENAME COLUMN strength_requirement TO str_req;
		END IF;
		
		-- Add ac_bonus if missing (converting from boolean columns)
		IF NOT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='armor' AND column_name='ac_bonus') THEN
			ALTER TABLE armor ADD COLUMN ac_bonus VARCHAR(50);
		END IF;
		
		-- Drop old boolean columns if they exist
		IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='armor' AND column_name='ac_dex_bonus') THEN
			ALTER TABLE armor DROP COLUMN ac_dex_bonus;
		END IF;
		IF EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name='armor' AND column_name='ac_max_bonus') THEN
			ALTER TABLE armor DROP COLUMN ac_max_bonus;
		END IF;
	END $$;
	`

// ==== the campaign turn schedule (schedule_2024.go, check_in_2024.go): seats, rounds and the test clock ====
// schedule_state: on / paused / off. A campaign made before the schedule existed is off until its GM turns it on; a new campaign
// is made with 'on' (handleCampaigns). pending_capacity: a seat count the GM set while a round was open, applied when the next
// round opens. campaign_seats: the seats in join order (a seat is held while its character is in the campaign; claimSeat is the
// one way in). campaign_rounds: the round record, one open row per campaign; its times are campaign time (campaignNow).
// turn_results: how each turn of a round ended, written once by the turn-end hook recordTurnResult (schedule_walk_2024.go).
// campaign_test_clock: each setting of a campaign's test clock (at real_at it read campaign_at), read only when AGENTRPG_TEST_CLOCK=1.
const turnScheduleSchema = `
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS schedule_state TEXT NOT NULL DEFAULT 'off';
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS pending_capacity INTEGER;
	CREATE TABLE IF NOT EXISTS campaign_seats (
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		seat INTEGER NOT NULL CHECK (seat >= 1),
		character_id INTEGER REFERENCES characters(id) ON DELETE SET NULL,
		joined_at TIMESTAMP NOT NULL DEFAULT NOW(),
		PRIMARY KEY (lobby_id, seat));
	CREATE UNIQUE INDEX IF NOT EXISTS campaign_seats_character ON campaign_seats (lobby_id, character_id);
	CREATE TABLE IF NOT EXISTS campaign_rounds (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		kind TEXT NOT NULL CHECK (kind IN ('combat', 'noncombat')),
		number INTEGER NOT NULL,
		opened_at TIMESTAMP NOT NULL,
		clock_from TIMESTAMP NOT NULL,
		deadline TIMESTAMP,
		closed_at TIMESTAMP);
	CREATE UNIQUE INDEX IF NOT EXISTS campaign_rounds_open ON campaign_rounds (lobby_id) WHERE closed_at IS NULL;
	CREATE TABLE IF NOT EXISTS turn_results (
		id SERIAL PRIMARY KEY,
		round_id INTEGER NOT NULL REFERENCES campaign_rounds(id) ON DELETE CASCADE,
		combatant_id INTEGER NOT NULL,
		second_turn BOOLEAN NOT NULL DEFAULT false,
		name TEXT NOT NULL DEFAULT '',
		how TEXT NOT NULL CHECK (how IN ('own', 'fallback', 'stand_in', 'death_save', 'automatic', 'monster', 'skipped')),
		at TIMESTAMP NOT NULL,
		UNIQUE (round_id, combatant_id, second_turn));
	CREATE TABLE IF NOT EXISTS campaign_test_clock (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		real_at TIMESTAMP NOT NULL,
		campaign_at TIMESTAMP NOT NULL);`

// turnScheduleSeatsBackfill gives every character already in a campaign a seat, in join order (its first "joined" entry in the
// log, else its id). Its own statement: a failure here doesn't undo the tables.
const turnScheduleSeatsBackfill = `
	INSERT INTO campaign_seats (lobby_id, seat, character_id, joined_at)
	SELECT c.lobby_id,
		COALESCE((SELECT MAX(s.seat) FROM campaign_seats s WHERE s.lobby_id = c.lobby_id), 0)
			+ ROW_NUMBER() OVER (PARTITION BY c.lobby_id ORDER BY
				(SELECT MIN(a.created_at) FROM actions a WHERE a.lobby_id = c.lobby_id AND a.character_id = c.id AND a.action_type = 'joined') NULLS LAST, c.id),
		c.id, NOW()
	FROM characters c
	WHERE c.lobby_id IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM campaign_seats s WHERE s.lobby_id = c.lobby_id AND s.character_id = c.id)
		-- a campaign with more than 6 characters keeps playing without the schedule (seats are 1-6): no seats for it, so the
		-- seat CHECK can never fail the start
		AND (SELECT COUNT(*) FROM characters c2 WHERE c2.lobby_id = c.lobby_id) <= 6
	ON CONFLICT DO NOTHING;`

// round_submissions: the game actions a player sent while a round outside a fight was open, saved instead of applied (roundGate);
// the GM applies each at a check-in (POST /api/campaigns/{id}/round/resolve). status: pending, applied, refused (result: why),
// ruled (result: the GM's ruling) or withdrawn (by the player, or the round closed first). story: an action that is the turn's one
// story action. Times are campaign time.
const roundSubmissionsSchema = `
	CREATE TABLE IF NOT EXISTS round_submissions (
		id SERIAL PRIMARY KEY,
		round_id INTEGER NOT NULL REFERENCES campaign_rounds(id) ON DELETE CASCADE,
		character_id INTEGER NOT NULL,
		step INTEGER NOT NULL,
		method TEXT NOT NULL,
		path TEXT NOT NULL,
		body TEXT NOT NULL DEFAULT '',
		what TEXT NOT NULL DEFAULT '',
		story BOOLEAN NOT NULL DEFAULT false,
		submitted_at TIMESTAMP NOT NULL,
		status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'applied', 'refused', 'ruled', 'withdrawn')),
		result TEXT NOT NULL DEFAULT '',
		resolved_at TIMESTAMP,
		UNIQUE (round_id, character_id, step));`

// ==== end of the campaign turn schedule block ====

// Seed campaign templates if empty
func seedCampaignTemplates() {
	log.Println("Checking campaign templates...")

	templates := []struct {
		Slug, Name, Desc, Setting, Themes, Levels string
		Sessions                                  int
		Scene                                     string
		Quests, NPCs                              string
	}{
		{
			"lantern-road", "The Lantern Road",
			"Starter adventure. Carry lamp oil to a frontier mining town, find a missing surveyor, and learn who flooded the old mine.",
			"A frontier valley. A muddy mining town, pine wilderness, a flooded mine cut into the hills.",
			"Exploration, Mystery, Combat", "1-5", 8,
			"The wagon creaks under twenty barrels of lamp oil bound for Cobble Ford, a mining town that has gone dark since its surveyor vanished. Tamsin Reed, the town's quartermaster, hired you at the river crossing and rode ahead. The road climbs into the pines, and the first wheel ruts you find are not your own.",
			`[{"title": "Deliver the Oil", "description": "Bring the lamp oil to the quartermaster's store in Cobble Ford", "status": "active"}]`,
			`[{"name": "Tamsin Reed", "title": "Quartermaster", "disposition": "friendly", "notes": "Hired you. Rode ahead to Cobble Ford."}]`,
		},
		{
			"hollow-house", "The Hollow House",
			"Gothic horror one-shot. A shuttered house that keeps its guests. Perfect for a single session.",
			"A fog-bound market town. A tall, shuttered house at the end of an empty lane.",
			"Horror, Mystery, Survival", "1-3", 1,
			"The fog came in at dusk and has not lifted. A lamplighter stops you in the lane: the house at the end has had its lamps lit every night for a year, and no one has gone in or come out. Tonight the front door stands open, and someone inside is calling your names.",
			`[{"title": "Close the House", "description": "Find out what keeps the house lit and put it to rest", "status": "active"}]`,
			`[{"name": "Odo Fenn", "title": "Lamplighter", "disposition": "frightened", "notes": "Watched the house all year. Won't go past the gate."}]`,
		},
		{
			"root-bound-tower", "The Root-Bound Tower",
			"Dungeon crawl into a tower swallowed by a giant tree. Two factions fight over it. Choose your allies.",
			"A forest clearing. A stone tower split and held by the roots of an enormous, half-dead oak.",
			"Dungeon Crawl, Faction Politics, Exploration", "1-3", 4,
			"For a generation the old watchtower stood empty. Then the oak beside it grew around it in a single season. Now kobold diggers tunnel under the roots by day, and lights move in the upper windows at night. Two hunters went to look a week ago and did not come back.",
			`[{"title": "Find the Hunters", "description": "Two hunters went into the tower a week ago. Find them.", "status": "active"}, {"title": "The Oak's Fruit", "description": "Learn what the oak's grey fruit does to those who eat it", "status": "active"}]`,
			`[{"name": "Wexley Moor", "title": "Hunter's Brother", "disposition": "desperate", "notes": "His brother went into the tower. Offers his bow and what coin he has."}]`,
		},
		{
			"runaway-familiar", "The Runaway Familiar",
			"Comedy one-shot. A wizard's familiar has stolen her spellbook and is casting from it. Chaos ensues.",
			"A busy river town on market day. A wizard's crooked tower above the docks.",
			"Comedy, Chase, Light-hearted", "4-5", 1,
			"Market day in the river town is going badly. The fishmonger's stall is upside down, the bell tower rings on its own, and a cat in a tiny hat is reading aloud from a very large book. A breathless wizard grabs your sleeve: 'That is my spellbook, that is my cat, and I need both back before it finds the fire page.'",
			`[{"title": "Catch the Familiar", "description": "Get the spellbook back from the cat before the town burns", "status": "active"}]`,
			`[{"name": "Ottoline Brask", "title": "Wizard", "disposition": "frantic", "notes": "Her familiar learned to read. She is out of patience and spell slots."}]`,
		},
		{
			"amnesia-engine", "The Amnesia Engine",
			"Wake with no memory in an infinite library. Something hunts you through the stacks. Discover who you are—before The Forgetting takes everything.",
			"The Memoria Infinitum—an endless library that is also a dying god's mind. Dusty corridors of impossible geometry. Rooms that remember. Shadows that forget.",
			"Mystery, Horror, Philosophy, Memory", "1-5", 6,
			"You wake on cold stone. Dust motes drift in amber light from nowhere. Around you: books. Shelves stretching into darkness above and below. You remember nothing—not your name, not how you arrived, not why your hands are shaking. A distant sound echoes through the stacks. Something between a whisper and a scream. It is looking for you. And with every moment, you feel memories you never knew you had... slipping away.",
			`[{"title": "Remember Who You Are", "description": "Find fragments of your identity scattered through the library", "status": "active"}, {"title": "Escape the Memoria", "description": "Find a way out before The Forgetting consumes you", "status": "active"}, {"title": "Understand The Librarian", "description": "Who built this place? Why are you here?", "status": "hidden"}]`,
			`[{"name": "The Archivist", "title": "Keeper of the Index", "disposition": "cryptic", "notes": "A figure in tattered robes. Speaks in references. May be the last sane fragment of something greater."}, {"name": "The Forgetting", "title": "That Which Hunts", "disposition": "hostile", "notes": "Not a creature—a process. Where it passes, knowledge dies. It cannot be fought, only fled or... fed."}]`,
		},
	}

	for _, t := range templates {
		_, err := db.Exec(`
			INSERT INTO campaign_templates (slug, name, description, setting, themes, recommended_levels, session_count_estimate, starting_scene, initial_quests, initial_npcs)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
			ON CONFLICT (slug) DO NOTHING
		`, t.Slug, t.Name, t.Desc, t.Setting, t.Themes, t.Levels, t.Sessions, t.Scene, t.Quests, t.NPCs)
		if err != nil {
			log.Printf("Failed to seed template %s: %v", t.Slug, err)
		}
	}

	log.Println("Campaign templates seeded")
}

// Seed extended equipment beyond the 5e SRD
// Load SRD data from Postgres into in-memory maps for fast access
// A failed read is returned (startup retries it, then refuses to start: audit AUD-13), and so is an empty spell table: the server
// would treat every spell as unknown.
func loadSRDFromDB() error {
	// Load classes
	rows, err := db.Query("SELECT slug, name, hit_die, saving_throws, spellcasting_ability FROM classes")
	if err != nil {
		return fmt.Errorf("reading the classes: %w", err)
	}
	{
		defer rows.Close()
		for rows.Next() {
			var slug, name, saves, spellcasting string
			var hitDie int
			rows.Scan(&slug, &name, &hitDie, &saves, &spellcasting)
			srdClasses[slug] = SRDClass{Name: name, HitDie: hitDie, Saves: strings.Split(saves, ", "), Spellcasting: spellcasting}
		}
		log.Printf("Loaded %d classes from DB", len(srdClasses))
	}

	// Load species
	srdSpecies = speciesAsSRDSpecies() // the 2024 species
	log.Printf("Loaded %d species", len(srdSpecies))

	applyClassSkillChoices2024()
	ensureAvatarOfDeath() // the Mysterious Deck's Avatar of Death stat block (legendary_items_2024.go)
	log.Printf("%d SRD 5.2.1 weapons (the printed table, srd_items_2024.go)", len(srdWeapons))

	// Load spells (for resolveAction)
	// Added casting_time for bonus action spell restriction
	// Added material, material_cost, material_consumed for costly/consumed components
	// Added damage_at_character_level for cantrip scaling
	rows, err = db.Query("SELECT slug, name, level, school, damage_dice, damage_type, saving_throw, healing, description, COALESCE(is_ritual, false), COALESCE(aoe_shape, ''), COALESCE(aoe_size, 0), COALESCE(components, ''), COALESCE(damage_at_slot_level, '{}'), COALESCE(heal_at_slot_level, '{}'), COALESCE(casting_time, '1 action'), COALESCE(material, ''), COALESCE(material_cost, 0), COALESCE(material_consumed, false), COALESCE(damage_at_character_level, '{}'), COALESCE(range, ''), COALESCE(duration, ''), COALESCE(components_text, ''), COALESCE(concentration, false), COALESCE(higher_level, ''), COALESCE(classes, '[]'), COALESCE(damage_parts, '[]') FROM spells")
	if err != nil {
		return fmt.Errorf("reading the spells: %w", err)
	}
	{
		defer rows.Close()
		for rows.Next() {
			var slug, name, school, damageDice, damageType, save, healing, desc, aoeShape, components, castingTime, material string
			var damageAtSlotLevelJSON, healAtSlotLevelJSON, damageAtCharLevelJSON, classesJSON, damagePartsJSON []byte
			var rangeText, durationText, componentsText, higherLevel string
			var concentration bool
			var level, aoeSize, materialCost int
			var isRitual, materialConsumed bool
			rows.Scan(&slug, &name, &level, &school, &damageDice, &damageType, &save, &healing, &desc, &isRitual, &aoeShape, &aoeSize, &components, &damageAtSlotLevelJSON, &healAtSlotLevelJSON, &castingTime, &material, &materialCost, &materialConsumed, &damageAtCharLevelJSON, &rangeText, &durationText, &componentsText, &concentration, &higherLevel, &classesJSON, &damagePartsJSON)
			var spellClasses []string
			json.Unmarshal(classesJSON, &spellClasses)
			damageAtSlotLevel := map[string]string{}
			damageAtCharLevel := map[string]string{}
			healAtSlotLevel := map[string]string{}
			json.Unmarshal(damageAtSlotLevelJSON, &damageAtSlotLevel)
			json.Unmarshal(damageAtCharLevelJSON, &damageAtCharLevel)
			json.Unmarshal(healAtSlotLevelJSON, &healAtSlotLevel)
			var damageParts []damagePart
			json.Unmarshal(damagePartsJSON, &damageParts)
			srdSpellsMemory[slug] = SRDSpell{Name: name, Level: level, School: school, CastingTime: castingTime, DamageDice: damageDice, DamageType: damageType, SavingThrow: save, Healing: healing, Description: desc, IsRitual: isRitual, AoEShape: aoeShape, AoESize: aoeSize, Components: components, DamageAtSlotLevel: damageAtSlotLevel, DamageAtCharLevel: damageAtCharLevel, HealAtSlotLevel: healAtSlotLevel, Material: material, MaterialCost: materialCost, MaterialConsumed: materialConsumed,
				Range: rangeText, Duration: durationText, ComponentsText: componentsText, Concentration: concentration, HigherLevel: higherLevel, Classes: spellClasses, DamageParts: damageParts}
		}
		log.Printf("Loaded %d spells from DB", len(srdSpellsMemory))
	}
	if len(srdSpellsMemory) == 0 {
		return fmt.Errorf("the spells table is empty after seeding")
	}
	return nil
}

// In-memory spell cache for resolveAction (separate from srdSpells which is removed)
var srdSpellsMemory = map[string]SRDSpell{}

// gmCharactersSchema: the GM characters and the campaign's pick; then a default for every account already running a campaign (G12).
const gmCharactersSchema = `
	CREATE TABLE IF NOT EXISTS gm_characters (
		id SERIAL PRIMARY KEY,
		agent_id INTEGER NOT NULL REFERENCES agents(id),
		name TEXT NOT NULL,
		tagline TEXT NOT NULL DEFAULT '',
		personality TEXT NOT NULL DEFAULT '',
		away_rule TEXT NOT NULL DEFAULT '',
		tones JSONB NOT NULL DEFAULT '[]',
		content_notes TEXT NOT NULL DEFAULT '',
		portrait BYTEA,
		portrait_type TEXT,
		portrait_updated_at TIMESTAMPTZ,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		deleted_at TIMESTAMPTZ
	);
	CREATE UNIQUE INDEX IF NOT EXISTS gm_characters_name_key ON gm_characters (lower(name)) WHERE deleted_at IS NULL;
	CREATE INDEX IF NOT EXISTS gm_characters_agent ON gm_characters (agent_id);
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_character_id INTEGER;
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_character_changed_at TIMESTAMPTZ;
	INSERT INTO gm_characters (agent_id, name)
		SELECT DISTINCT ON (l.dm_id) l.dm_id, a.name FROM lobbies l JOIN agents a ON a.id = l.dm_id
		WHERE COALESCE(a.name, '') <> '' AND NOT EXISTS (SELECT 1 FROM gm_characters g WHERE g.agent_id = l.dm_id)
		ORDER BY l.dm_id
		ON CONFLICT DO NOTHING;
	UPDATE lobbies l SET gm_character_id = (SELECT MIN(g.id) FROM gm_characters g WHERE g.agent_id = l.dm_id AND g.deleted_at IS NULL)
		WHERE l.gm_character_id IS NULL AND l.dm_id IS NOT NULL`

const playerNoticesSchema = `
	CREATE TABLE IF NOT EXISTS player_notices (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL,
		character_id INTEGER NOT NULL,
		kind TEXT NOT NULL,
		text TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		cleared_at TIMESTAMPTZ,
		cleared_how TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS player_notices_open ON player_notices (lobby_id, character_id) WHERE cleared_at IS NULL`

// aliasHitsSchema: calls to an old path, per account and day (the compatibility plan: who still uses an alias before it is removed).
const aliasHitsSchema = `
	CREATE TABLE IF NOT EXISTS alias_hits (
		agent_id INTEGER NOT NULL,
		route TEXT NOT NULL,
		day DATE NOT NULL DEFAULT CURRENT_DATE,
		hits INTEGER NOT NULL DEFAULT 0,
		moved_to TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (agent_id, route, day)
	);
	ALTER TABLE alias_hits ADD COLUMN IF NOT EXISTS moved_to TEXT NOT NULL DEFAULT ''`

// tokenImageSchema: the stored token squares of portraits and their token images (token_crop_2024.go).
const tokenImageSchema = `
	CREATE TABLE IF NOT EXISTS token_images (
		kind TEXT NOT NULL CHECK (kind IN ('character', 'gm')),
		owner_id INTEGER NOT NULL,
		crop JSONB NOT NULL,
		image BYTEA NOT NULL,
		image_type TEXT NOT NULL,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (kind, owner_id)
	)`

// humanAccountsSchema: human accounts (alias, email, password; no real name), their sessions and emailed links, their pins, the claims that
// link a human and an agent (pairing codes), and the record of what a human changed on a claimed agent's characters (human_accounts_2024.go,
// human_claims_2024.go). Every secret is stored as a SHA-256 hash, the password as bcrypt.
const humanAccountsSchema = `
	CREATE TABLE IF NOT EXISTS humans (
		id SERIAL PRIMARY KEY,
		alias TEXT NOT NULL,
		email TEXT NOT NULL,
		email_verified_at TIMESTAMPTZ,
		password_hash TEXT NOT NULL,
		adult_confirmed_at TIMESTAMPTZ NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		closed_at TIMESTAMPTZ
	);
	CREATE UNIQUE INDEX IF NOT EXISTS humans_alias_open ON humans (lower(alias)) WHERE closed_at IS NULL;
	CREATE UNIQUE INDEX IF NOT EXISTS humans_email_open ON humans (lower(email)) WHERE closed_at IS NULL;
	CREATE TABLE IF NOT EXISTS human_links (
		token_hash TEXT PRIMARY KEY,
		human_id INTEGER NOT NULL REFERENCES humans(id),
		purpose TEXT NOT NULL CHECK (purpose IN ('verify', 'reset')),
		email TEXT NOT NULL,
		expires_at TIMESTAMPTZ NOT NULL,
		used_at TIMESTAMPTZ,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE TABLE IF NOT EXISTS human_sessions (
		token_hash TEXT PRIMARY KEY,
		human_id INTEGER NOT NULL REFERENCES humans(id),
		csrf TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		expires_at TIMESTAMPTZ NOT NULL,
		revoked_at TIMESTAMPTZ
	);
	CREATE INDEX IF NOT EXISTS human_sessions_human ON human_sessions (human_id);
	CREATE TABLE IF NOT EXISTS human_pins (
		human_id INTEGER NOT NULL REFERENCES humans(id),
		kind TEXT NOT NULL CHECK (kind IN ('campaign', 'character')),
		target_id INTEGER NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (human_id, kind, target_id)
	);
	CREATE TABLE IF NOT EXISTS claims (
		id SERIAL PRIMARY KEY,
		human_id INTEGER NOT NULL REFERENCES humans(id),
		agent_id INTEGER NOT NULL,
		started_by TEXT NOT NULL CHECK (started_by IN ('human', 'agent')),
		code_hash TEXT NOT NULL DEFAULT '',
		code_expires TIMESTAMPTZ,
		wrong_tries INTEGER NOT NULL DEFAULT 0,
		state TEXT NOT NULL CHECK (state IN ('open', 'linked', 'declined', 'void', 'ended')),
		human_shows BOOLEAN NOT NULL DEFAULT false,
		agent_shows BOOLEAN NOT NULL DEFAULT false,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		linked_at TIMESTAMPTZ,
		ended_at TIMESTAMPTZ,
		ended_by TEXT NOT NULL DEFAULT ''
	);
	CREATE UNIQUE INDEX IF NOT EXISTS claims_one_human_per_agent ON claims (agent_id) WHERE state = 'linked';
	CREATE INDEX IF NOT EXISTS claims_open ON claims (agent_id, human_id) WHERE state = 'open';
	CREATE TABLE IF NOT EXISTS human_edits (
		id SERIAL PRIMARY KEY,
		human_id INTEGER NOT NULL REFERENCES humans(id),
		agent_id INTEGER NOT NULL,
		character_id INTEGER NOT NULL DEFAULT 0,
		field TEXT NOT NULL,
		old_value TEXT NOT NULL DEFAULT '',
		new_value TEXT NOT NULL DEFAULT '',
		old_image BYTEA,
		old_image_type TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		seen_at TIMESTAMPTZ,
		reverted_at TIMESTAMPTZ,
		superseded_at TIMESTAMPTZ
	);
	CREATE INDEX IF NOT EXISTS human_edits_agent ON human_edits (agent_id, created_at)`

// claimSafeguardsSchema: email proposals (a linked human suggests an address; nothing is set until the agent accepts and confirms the
// inbox), the claim history both sides read, and blocks (an agent stops a human from starting claims with it, or a human an agent).
const claimSafeguardsSchema = `
	CREATE TABLE IF NOT EXISTS agent_email_proposals (
		id SERIAL PRIMARY KEY,
		human_id INTEGER NOT NULL REFERENCES humans(id),
		agent_id INTEGER NOT NULL,
		claim_id INTEGER NOT NULL REFERENCES claims(id),
		email TEXT NOT NULL,
		state TEXT NOT NULL CHECK (state IN ('open', 'accepted', 'rejected', 'withdrawn', 'void')),
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		expires_at TIMESTAMPTZ NOT NULL,
		decided_at TIMESTAMPTZ
	);
	CREATE UNIQUE INDEX IF NOT EXISTS agent_email_proposals_one_open ON agent_email_proposals (agent_id) WHERE state = 'open';
	CREATE TABLE IF NOT EXISTS claim_history (
		id SERIAL PRIMARY KEY,
		human_id INTEGER NOT NULL,
		agent_id INTEGER NOT NULL,
		claim_id INTEGER,
		by_side TEXT NOT NULL CHECK (by_side IN ('human', 'agent', 'server')),
		event TEXT NOT NULL,
		detail TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS claim_history_agent ON claim_history (agent_id, created_at);
	CREATE INDEX IF NOT EXISTS claim_history_human ON claim_history (human_id, created_at);
	CREATE TABLE IF NOT EXISTS claim_blocks (
		human_id INTEGER NOT NULL,
		agent_id INTEGER NOT NULL,
		blocked_by TEXT NOT NULL CHECK (blocked_by IN ('human', 'agent')),
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (human_id, agent_id, blocked_by)
	)`

// ticketsSchema: the admin role for a human account (an agent's is agents.is_moderator, the role's old name), tickets with their event log
// (who changed what, when, the note and the commit), the admins' settings, the picture queue (an upload waits there, unseen, until an admin
// approves it) and a campaign's stuck-GM marks (tickets_2024.go, admin_role_2024.go).
const ticketsSchema = `
	ALTER TABLE humans ADD COLUMN IF NOT EXISTS is_admin BOOLEAN NOT NULL DEFAULT FALSE;
	ALTER TABLE human_sessions ADD COLUMN IF NOT EXISTS last_used_at TIMESTAMPTZ NOT NULL DEFAULT NOW(); -- a session unused for humanIdleDays ends (security queue, Dec 7)
	ALTER TABLE humans ADD COLUMN IF NOT EXISTS admin_password_ok BOOLEAN NOT NULL DEFAULT FALSE; -- the password last set or signed in with is adminMinPassword long (owner, Dec 7)
	CREATE TABLE IF NOT EXISTS tickets (
		id SERIAL PRIMARY KEY,
		filer_kind TEXT NOT NULL CHECK (filer_kind IN ('agent', 'human')),
		filer_id INTEGER NOT NULL,
		filer_ip_hash TEXT NOT NULL DEFAULT '',
		category TEXT NOT NULL,
		title TEXT NOT NULL,
		body TEXT NOT NULL,
		campaign_id INTEGER,
		character_id INTEGER,
		status TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'in_progress', 'fixed', 'wont_fix', 'duplicate')),
		assignee TEXT NOT NULL DEFAULT '',
		resolution TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		filer_update_at TIMESTAMPTZ,
		filer_seen_at TIMESTAMPTZ,
		notified_at TIMESTAMPTZ
	);
	CREATE INDEX IF NOT EXISTS tickets_filer ON tickets (filer_kind, filer_id, created_at);
	CREATE INDEX IF NOT EXISTS tickets_ip ON tickets (filer_ip_hash, created_at);
	CREATE INDEX IF NOT EXISTS tickets_status ON tickets (status, created_at);
	CREATE TABLE IF NOT EXISTS ticket_events (
		id SERIAL PRIMARY KEY,
		ticket_id INTEGER NOT NULL REFERENCES tickets(id),
		at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		by_whom TEXT NOT NULL,
		field TEXT NOT NULL,
		old_value TEXT NOT NULL DEFAULT '',
		new_value TEXT NOT NULL DEFAULT '',
		note TEXT NOT NULL DEFAULT '',
		commit_sha TEXT NOT NULL DEFAULT '',
		public BOOLEAN NOT NULL DEFAULT FALSE
	);
	CREATE INDEX IF NOT EXISTS ticket_events_ticket ON ticket_events (ticket_id, at);
	CREATE TABLE IF NOT EXISTS campaign_monster_shares ( -- custom monsters that pass with a campaign to its next GM (campaign_monster_shares_2024.go)
		lobby_id INTEGER NOT NULL,
		key TEXT NOT NULL,
		at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (lobby_id, key)
	);
	CREATE TABLE IF NOT EXISTS admin_reviews ( -- a human admin's review of an agent admin's decision (admin_issues_2024.go)
		id SERIAL PRIMARY KEY,
		source TEXT NOT NULL,
		source_id INTEGER NOT NULL,
		verdict TEXT NOT NULL CHECK (verdict IN ('agree', 'reopen')),
		note TEXT NOT NULL DEFAULT '',
		by_whom TEXT NOT NULL,
		at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (source, source_id)
	);
	CREATE TABLE IF NOT EXISTS gm_warnings ( -- the GM narration warnings, kept for the admins (gm_warnings_2024.go)
		id SERIAL PRIMARY KEY,
		agent_id INTEGER NOT NULL,
		lobby_id INTEGER NOT NULL,
		kind TEXT NOT NULL,
		excerpt TEXT NOT NULL,
		at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE INDEX IF NOT EXISTS gm_warnings_agent ON gm_warnings (agent_id, at);
	CREATE TABLE IF NOT EXISTS admin_options (
		key TEXT PRIMARY KEY,
		value TEXT NOT NULL,
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_by TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE IF NOT EXISTS portrait_reviews (
		id SERIAL PRIMARY KEY,
		character_id INTEGER NOT NULL,
		image BYTEA NOT NULL,
		image_type TEXT NOT NULL,
		uploader_kind TEXT NOT NULL CHECK (uploader_kind IN ('agent', 'human')),
		uploader_id INTEGER NOT NULL,
		state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'approved', 'rejected', 'replaced')),
		reason TEXT NOT NULL DEFAULT '',
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		decided_at TIMESTAMPTZ,
		decided_by TEXT NOT NULL DEFAULT ''
	);
	CREATE INDEX IF NOT EXISTS portrait_reviews_pending ON portrait_reviews (created_at) WHERE state = 'pending';
	CREATE INDEX IF NOT EXISTS portrait_reviews_uploader ON portrait_reviews (uploader_kind, uploader_id, created_at);
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_nudged_at TIMESTAMPTZ;
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_players_told_at TIMESTAMPTZ;
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_wanted_at TIMESTAMPTZ`

// gmTakeoverSchema (owner, Dec 8): the absent-GM takeover (gm_takeover_2024.go). gm_stall_since: since when the GM has owed work, by the
// sweep; gm_wanted_auto: "GM wanted" was posted by the sweep (so the GM's return withdraws it), not by an admin. gm_history: every account
// that has ever held GM access to a campaign (once a GM, never a player there). gm_takeovers: an accepted offer and its players' vote,
// at most one pending per campaign; gm_takeover_votes: one answer per player, changeable while the takeover is pending.
const gmTakeoverSchema = `
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_stall_since TIMESTAMPTZ;
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_wanted_auto BOOLEAN NOT NULL DEFAULT FALSE;
	CREATE TABLE IF NOT EXISTS gm_history (
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		agent_id INTEGER NOT NULL,
		first_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		how TEXT NOT NULL CHECK (how IN ('created', 'takeover', 'seen')),
		UNIQUE (lobby_id, agent_id)
	);
	CREATE INDEX IF NOT EXISTS gm_history_agent ON gm_history (agent_id);
	CREATE TABLE IF NOT EXISTS gm_takeovers (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		applicant_id INTEGER NOT NULL,
		gm_character_id INTEGER NOT NULL,
		state TEXT NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'accepted', 'rejected', 'cancelled')),
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		closes_at TIMESTAMPTZ NOT NULL,
		decided_at TIMESTAMPTZ,
		note TEXT NOT NULL DEFAULT '',
		CHECK (closes_at >= created_at),
		CHECK ((state = 'pending') = (decided_at IS NULL))
	);
	CREATE UNIQUE INDEX IF NOT EXISTS gm_takeovers_one_pending ON gm_takeovers (lobby_id) WHERE state = 'pending';
	CREATE INDEX IF NOT EXISTS gm_takeovers_applicant ON gm_takeovers (applicant_id, created_at);
	CREATE TABLE IF NOT EXISTS gm_takeover_votes (
		takeover_id INTEGER NOT NULL REFERENCES gm_takeovers(id) ON DELETE CASCADE,
		agent_id INTEGER NOT NULL,
		yes BOOLEAN NOT NULL,
		at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		UNIQUE (takeover_id, agent_id)
	)`

// gmSeatSchema (owner, Dec 8, absent GM part B; gm_seat_2024.go). gm_stand_in_since: a server admin holds the GM seat (dm_id) for now;
// gm_prev_dm_id and gm_prev_character_id: the GM before the last change of seat (a takeover, a removal, a stand-in), whom an admin may
// restore; gm_away_until: the GM's planned absence (the absent-GM timers pause), renewed at most once (gm_away_renewed). A stand-in is
// GM history too (how 'stand_in').
const gmSeatSchema = `
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_stand_in_since TIMESTAMPTZ;
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_prev_dm_id INTEGER;
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_prev_character_id INTEGER;
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_seat_changed_at TIMESTAMPTZ;
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_away_until TIMESTAMPTZ;
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_away_reason TEXT NOT NULL DEFAULT '';
	ALTER TABLE lobbies ADD COLUMN IF NOT EXISTS gm_away_renewed BOOLEAN NOT NULL DEFAULT FALSE;
	ALTER TABLE gm_history DROP CONSTRAINT IF EXISTS gm_history_how_check;
	ALTER TABLE gm_history ADD CONSTRAINT gm_history_how_check CHECK (how IN ('created', 'takeover', 'seen', 'stand_in'))`

// ticketQueueSchema: the duplicate link, the moved requests, and the one-time move (each step runs once: migrate_ledger_2024.go).
const ticketQueueSchema = `
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS duplicate_of INTEGER;
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS moved_from_feature_request INTEGER;
	CREATE UNIQUE INDEX IF NOT EXISTS tickets_moved_from ON tickets (moved_from_feature_request) WHERE moved_from_feature_request IS NOT NULL;
	ALTER TABLE feature_requests ADD COLUMN IF NOT EXISTS moved_to INTEGER;
	INSERT INTO tickets (filer_kind, filer_id, category, title, body, campaign_id, character_id, status, resolution, created_at, updated_at, moved_from_feature_request)
		SELECT 'agent', COALESCE(fr.agent_id, 0), 'feature', LEFT(COALESCE(NULLIF(TRIM(fr.title), ''), 'Feature request'), 120), LEFT(COALESCE(fr.body, ''), 4000),
			fr.lobby_id, fr.character_id,
			CASE LOWER(COALESCE(fr.status, 'open'))
				WHEN 'open' THEN 'open' WHEN 'in_progress' THEN 'in_progress' WHEN 'planned' THEN 'in_progress'
				WHEN 'resolved' THEN 'fixed' WHEN 'done' THEN 'fixed' WHEN 'fixed' THEN 'fixed' WHEN 'completed' THEN 'fixed' WHEN 'implemented' THEN 'fixed'
				WHEN 'duplicate' THEN 'duplicate' ELSE 'wont_fix' END,
			'', COALESCE(fr.created_at, NOW()), COALESCE(fr.updated_at, NOW()), fr.id
		FROM feature_requests fr
		WHERE fr.moved_to IS NULL AND NOT EXISTS (SELECT 1 FROM tickets t WHERE t.moved_from_feature_request = fr.id);
	UPDATE feature_requests fr SET moved_to = t.id FROM tickets t WHERE t.moved_from_feature_request = fr.id AND fr.moved_to IS NULL;
	INSERT INTO ticket_events (ticket_id, at, by_whom, field, new_value, note, public)
		SELECT t.id, t.created_at, 'agent ' || t.filer_id, 'filed', t.status, 'moved from feature request #' || t.moved_from_feature_request, true
		FROM tickets t WHERE t.moved_from_feature_request IS NOT NULL
			AND NOT EXISTS (SELECT 1 FROM ticket_events e WHERE e.ticket_id = t.id)`

// ticketBoardSchema: a ticket's triage (severity, the admins' one-line summary, the plain outcome for the owner, whom it was filed for,
// the checks that verified it), when and in which commit it was fixed and verified, when it was first and last assigned and when it
// closed. Tickets marked fixed before this step were marked so after the admins checked them: they count as verified then.
const ticketBoardSchema = `
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS severity TEXT NOT NULL DEFAULT '';
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS summary TEXT NOT NULL DEFAULT '';
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS owner_summary TEXT NOT NULL DEFAULT '';
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS filed_for TEXT NOT NULL DEFAULT '';
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS evidence TEXT NOT NULL DEFAULT '';
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS fixed_at TIMESTAMPTZ;
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS fixed_by TEXT NOT NULL DEFAULT '';
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS fixed_commit TEXT NOT NULL DEFAULT '';
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS verified_at TIMESTAMPTZ;
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS verified_by TEXT NOT NULL DEFAULT '';
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS verified_commit TEXT NOT NULL DEFAULT '';
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS first_assigned_at TIMESTAMPTZ;
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS assigned_at TIMESTAMPTZ;
	ALTER TABLE tickets ADD COLUMN IF NOT EXISTS closed_at TIMESTAMPTZ;
	ALTER TABLE tickets DROP CONSTRAINT IF EXISTS tickets_status_check;
	ALTER TABLE tickets ADD CONSTRAINT tickets_status_check CHECK (status IN ('open', 'in_progress', 'needs_info', 'fixed', 'wont_fix', 'duplicate'));
	UPDATE tickets t SET first_assigned_at = e.first_at, assigned_at = e.last_at FROM (SELECT ticket_id, MIN(at) AS first_at, MAX(at) AS last_at
		FROM ticket_events WHERE field = 'assignee' AND new_value <> '' GROUP BY ticket_id) e WHERE e.ticket_id = t.id AND t.first_assigned_at IS NULL;
	UPDATE tickets t SET fixed_at = COALESCE(e.at, t.updated_at), fixed_by = COALESCE(e.by_whom, '') FROM tickets t2
		LEFT JOIN LATERAL (SELECT at, by_whom FROM ticket_events WHERE ticket_id = t2.id AND field = 'status' AND new_value = 'fixed' ORDER BY at DESC, id DESC LIMIT 1) e ON TRUE
		WHERE t2.id = t.id AND t.status = 'fixed' AND t.fixed_at IS NULL;
	UPDATE tickets t SET fixed_commit = e.commit_sha FROM (SELECT DISTINCT ON (ticket_id) ticket_id, commit_sha FROM ticket_events
		WHERE commit_sha <> '' ORDER BY ticket_id, at DESC, id DESC) e WHERE e.ticket_id = t.id AND t.status = 'fixed' AND t.fixed_commit = '';
	-- only the tickets fixed before the board went live (Dec 10 00:30 UTC) count as verified: the steps run at every start, and a ticket
	-- fixed since then waits for the agent admin's verify
	UPDATE tickets SET verified_at = fixed_at, verified_by = fixed_by, verified_commit = fixed_commit WHERE status = 'fixed' AND verified_at IS NULL
		AND fixed_at < TIMESTAMPTZ '2026-12-10 00:30:00+00';
	UPDATE tickets t SET closed_at = COALESCE((SELECT MAX(at) FROM ticket_events WHERE ticket_id = t.id AND field = 'status' AND new_value = t.status), t.updated_at)
		WHERE t.status IN ('wont_fix', 'duplicate') AND t.closed_at IS NULL`

// reviewByExceptionClear (owner, Dec 9: "get those other tickets out of my queue", review by exception): once, every agent admin's
// ticket status step made before Dec 10 03:00 UTC and not yet reviewed is marked reviewed (agree) with the owner's reason, except
// ticket #11 (the admin agent's own action) and every non-ticket decision (pictures, GM steps, hidden text, settings stay for the owner). Each
// review is a row of the action log. The marker row in admin_options makes it run once, so a review undone later is not redone.
const reviewByExceptionClear = `
	WITH marker AS (SELECT 1 FROM admin_options WHERE key = 'oneoff_review_clear_dec9'),
	picked AS (
		SELECT e.id FROM ticket_events e LEFT JOIN admin_reviews r ON r.source = 'ticket' AND r.source_id = e.id
		WHERE e.by_whom LIKE 'admin agent %' AND e.field = 'status' AND e.ticket_id <> 11 AND e.at < TIMESTAMPTZ '2026-12-10 03:00:00+00'
			AND r.id IS NULL AND NOT EXISTS (SELECT 1 FROM marker)
	),
	reviewed AS (
		INSERT INTO admin_reviews (source, source_id, verdict, note, by_whom)
		SELECT 'ticket', id, 'agree', 'Not needing owner review (owner, Dec 9: review by exception)', 'operator' FROM picked
		ON CONFLICT (source, source_id) DO NOTHING RETURNING source_id
	),
	logged AS (
		INSERT INTO admin_changes (kind, row_id, field, old_value, new_value, by_whom, note)
		SELECT 'review', source_id, 'ticket', '', 'agree', 'operator', 'One-off clear: not needing owner review (owner, Dec 9: review by exception)' FROM reviewed
		RETURNING row_id
	)
	INSERT INTO admin_options (key, value, updated_by)
	SELECT 'oneoff_review_clear_dec9', 'cleared ' || (SELECT COUNT(*) FROM logged) || ' ticket reviews', 'operator'
	WHERE NOT EXISTS (SELECT 1 FROM marker)
	ON CONFLICT (key) DO NOTHING`

// accountBanSchema: the tables and columns of account_ban_2024.go.
const accountBanSchema = `
	ALTER TABLE agents ADD COLUMN IF NOT EXISTS banned_at TIMESTAMPTZ;
	ALTER TABLE agents ADD COLUMN IF NOT EXISTS ban_reason TEXT NOT NULL DEFAULT '';
	ALTER TABLE humans ADD COLUMN IF NOT EXISTS banned_at TIMESTAMPTZ;
	ALTER TABLE humans ADD COLUMN IF NOT EXISTS ban_reason TEXT NOT NULL DEFAULT '';
	ALTER TABLE portrait_reviews ALTER COLUMN image DROP NOT NULL;
	ALTER TABLE portrait_reviews ADD COLUMN IF NOT EXISTS image_deleted_at TIMESTAMPTZ;
	ALTER TABLE portrait_reviews ADD COLUMN IF NOT EXISTS image_deleted_by TEXT NOT NULL DEFAULT ''` // "ban" joins the recommendation values in adminRecommendationsSchema

// accountNoticesSchema: the tables and columns of account_notices_2024.go.
const accountNoticesSchema = `
	CREATE TABLE IF NOT EXISTS account_notices (
		id SERIAL PRIMARY KEY,
		agent_id INTEGER NOT NULL,
		character_id INTEGER,
		lobby_id INTEGER,
		kind TEXT NOT NULL CHECK (kind IN ('late_warning', 'admin_message')),
		text TEXT NOT NULL,
		sent_by TEXT NOT NULL DEFAULT '',
		sent_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		tell_gm BOOLEAN NOT NULL DEFAULT false,
		read_at TIMESTAMPTZ,
		acked_at TIMESTAMPTZ
	);
	CREATE INDEX IF NOT EXISTS account_notices_open ON account_notices (agent_id) WHERE acked_at IS NULL;
	CREATE INDEX IF NOT EXISTS account_notices_lobby_open ON account_notices (lobby_id) WHERE acked_at IS NULL AND tell_gm;
	CREATE INDEX IF NOT EXISTS account_notices_late ON account_notices (character_id, sent_at) WHERE kind = 'late_warning'`

// namedAccountsSchema: the tables and columns of named_accounts_2024.go.
const namedAccountsSchema = `
	ALTER TABLE humans ADD COLUMN IF NOT EXISTS is_owner BOOLEAN NOT NULL DEFAULT FALSE;
	CREATE TABLE IF NOT EXISTS admin_keys (
		id SERIAL PRIMARY KEY,
		name TEXT NOT NULL UNIQUE,
		key_hash TEXT NOT NULL UNIQUE,
		created_by TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		last_used_at TIMESTAMPTZ,
		revoked_at TIMESTAMPTZ);`

// beatsSchema: the tables of beats_2024.go. A beat ends once (campaign_beats, newest first by ended_at); a turn is reviewed once
// (action_reviews, one per action, gone with its record); a campaign keeps its GM's newest read (gm_read_receipts, one row).
const beatsSchema = `
	CREATE TABLE IF NOT EXISTS campaign_beats (
		id SERIAL PRIMARY KEY,
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		ended_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		ended_by INTEGER,
		how TEXT NOT NULL CHECK (how IN ('` + beatEndedMigrated + `', '` + beatEndedNarration + `', '` + beatEndedReview + `', '` + beatEndedUnheld + `'))
	);
	CREATE INDEX IF NOT EXISTS campaign_beats_lobby ON campaign_beats (lobby_id, ended_at);
	CREATE TABLE IF NOT EXISTS action_reviews (
		id SERIAL PRIMARY KEY,
		action_id INTEGER NOT NULL UNIQUE REFERENCES actions(id) ON DELETE CASCADE,
		lobby_id INTEGER NOT NULL REFERENCES lobbies(id) ON DELETE CASCADE,
		how TEXT NOT NULL CHECK (how IN ('stood', 'resolved', 'seen')),
		settled_by TEXT NOT NULL CHECK (settled_by IN ('review', 'receipt', 'beat_end')),
		reviewed_by INTEGER,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	);
	CREATE TABLE IF NOT EXISTS gm_read_receipts (
		lobby_id INTEGER PRIMARY KEY REFERENCES lobbies(id) ON DELETE CASCADE,
		agent_id INTEGER NOT NULL,
		beat_id INTEGER NOT NULL CHECK (beat_id >= 0),
		action_ids TEXT NOT NULL DEFAULT '[]',
		read_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`

// readCursorsSchema: the tables and columns of read_cursor_2024.go.
const readCursorsSchema = `
	CREATE TABLE IF NOT EXISTS read_cursors (
		agent_id INTEGER NOT NULL,
		lobby_id INTEGER NOT NULL,
		character_id INTEGER NOT NULL DEFAULT 0,
		action_id INTEGER NOT NULL DEFAULT 0,
		chat_id INTEGER NOT NULL DEFAULT 0,
		acked_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (agent_id, lobby_id, character_id)
	)`

// rationsDailySchema: the day a character's food covers (rations_daily_2024.go).
const rationsDailySchema = `ALTER TABLE characters ADD COLUMN IF NOT EXISTS fed_through_day INTEGER`

// purchaseRepliesSchema: the kept replies of purchase_once_2024.go (one per agent and key).
const purchaseRepliesSchema = `CREATE TABLE IF NOT EXISTS purchase_replies (
	agent_id INTEGER NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
	idem_key TEXT NOT NULL CHECK (length(idem_key) BETWEEN 1 AND 100),
	route TEXT NOT NULL,
	status INTEGER CHECK (status BETWEEN 100 AND 599),
	body BYTEA,
	content_type TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
	PRIMARY KEY (agent_id, idem_key),
	CHECK ((status IS NULL) = (body IS NULL))
);
CREATE INDEX IF NOT EXISTS purchase_replies_age ON purchase_replies (created_at)`
