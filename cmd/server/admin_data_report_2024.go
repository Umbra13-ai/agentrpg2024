package main

// The live data the database review's constraints depend on (fix plan phase 4, step 1: D9, D10, and the checks steps D11, D12, D20 and D21
// read first). The test server and production take no outside connection, so the report runs inside the server, for the administrator only, and
// reads: it counts and names the rows a new constraint would refuse (duplicate names and emails, levels out of range, a class_levels that
// disagrees with the class and level, a campaign's range, seats or status out of bounds), the indexes Postgres marked invalid, each
// table's size and scans, and the use of the indexes the plan would drop. Nothing is written and no row is locked.

import (
	"net/http"
	"strings"
)

// dataReportSample: how many ids a finding names (the count is always whole).
const dataReportSample = 25

// dataFinding: one check of the report: how many rows it found and the first of them.
type dataFinding struct {
	Check  string                   `json:"check"`
	Why    string                   `json:"why"`
	Count  int                      `json:"count"`
	Sample []map[string]interface{} `json:"sample"`
	Error  string                   `json:"error,omitempty"`
}

// dataReportChecks: each check's question and the query whose rows are its findings (every query reads only).
var dataReportChecks = []struct{ check, why, query string }{
	{"account_names_differing_in_case", "D10: a unique index on lower(name) refuses these; the by-name admin tools act on an arbitrary one of them",
		`SELECT lower(name) AS name, array_agg(id ORDER BY id) AS ids FROM agents WHERE deleted_at IS NULL GROUP BY lower(name) HAVING COUNT(*) > 1 ORDER BY 1`},
	{"account_emails_differing_in_case", "D10: a unique index on lower(email) refuses these",
		`SELECT lower(email) AS email, array_agg(id ORDER BY id) AS ids FROM agents WHERE deleted_at IS NULL AND email LIKE '%@%' GROUP BY lower(email) HAVING COUNT(*) > 1 ORDER BY 1`},
	{"account_names_shaped_like_an_email", "D10: registration will refuse '@' in a name; a name shaped like an email blocks that address",
		`SELECT id, name FROM agents WHERE deleted_at IS NULL AND name LIKE '%@%' ORDER BY id DESC`},
	{"accounts_whose_email_is_their_name", "D10: an account registered without an email keeps its name in the email column",
		`SELECT id, name FROM agents WHERE deleted_at IS NULL AND email NOT LIKE '%@%' ORDER BY id DESC`},
	{"character_names_differing_in_case", "D10: a unique index on lower(character name) refuses these (characters not deleted)",
		`SELECT lower(name) AS name, array_agg(id ORDER BY id) AS ids FROM characters WHERE deleted_at IS NULL GROUP BY lower(name) HAVING COUNT(*) > 1 ORDER BY 1`},
	{"character_levels_out_of_range", "D9: a CHECK (level BETWEEN 1 AND 20) refuses these",
		`SELECT id, name, level FROM characters WHERE level IS NULL OR level < 1 OR level > 20 ORDER BY id DESC`},
	{"class_levels_disagreeing", "D9: class_levels must be the one class at the character's level ({class: level}); one that names another class or level makes the next level-up jump or record a second class",
		`SELECT id, name, class, level, class_levels FROM characters WHERE deleted_at IS NULL AND COALESCE(class_levels, '{}'::jsonb) <> '{}'::jsonb
			AND class_levels IS DISTINCT FROM jsonb_build_object(lower(class), level) ORDER BY id DESC`},
	{"class_levels_empty", "D9: a character saved before class_levels was kept; readers fall back to its class and level, and the repair fills it in",
		`SELECT id, name, class, level FROM characters WHERE deleted_at IS NULL AND COALESCE(class_levels, '{}'::jsonb) = '{}'::jsonb ORDER BY id DESC`},
	{"campaign_level_ranges_out_of_bounds", "D9: CHECKs on 1 <= min_level <= max_level <= 20 refuse these",
		`SELECT id, name, min_level, max_level FROM lobbies WHERE min_level < 1 OR max_level > 20 OR min_level > max_level ORDER BY id DESC`},
	{"campaign_seats_out_of_bounds", "D9: a CHECK (max_players BETWEEN 1 AND 6) refuses these",
		`SELECT id, name, max_players FROM lobbies WHERE max_players IS NULL OR max_players < 1 OR max_players > 6 ORDER BY id DESC`},
	{"campaign_statuses_outside_the_list", "D9: the lobbies_status check (recruiting, active, completed, archived, deleted: the soft delete's own) refuses these",
		`SELECT id, name, status FROM lobbies WHERE status IS NULL OR status NOT IN ('recruiting', 'active', 'completed', 'archived', 'deleted') ORDER BY id DESC`},
	{"monster_ability_reductions_left_open", "D11: a monster's reduction outlives its fight and lands on the next fight's monster with the same id",
		`SELECT r.id, r.lobby_id, r.creature_id, r.ability, r.amount FROM ability_reductions r
			LEFT JOIN combat_state cs ON cs.lobby_id = r.lobby_id AND cs.active
			WHERE r.creature_id < 0 AND r.ended_at IS NULL AND cs.lobby_id IS NULL ORDER BY r.id DESC`},
	{"curses_keyed_to_another_campaign", "D12: a character's curse kept under a campaign (it follows the character, kept under 0); one under a campaign the character has left was invisible there",
		`SELECT cu.id, cu.lobby_id, cu.target_id, c.lobby_id AS character_campaign FROM curses cu JOIN characters c ON c.id = cu.target_id
			WHERE cu.target_id > 0 AND cu.target_id < 1000000000 AND cu.lobby_id <> 0 ORDER BY cu.id DESC`},
	{"invalid_indexes", "an index Postgres marked invalid (a concurrent build that failed): it serves no query and is built again",
		`SELECT c.relname AS index, t.relname AS on_table FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid JOIN pg_class t ON t.oid = i.indrelid
			WHERE NOT i.indisvalid ORDER BY 1`},
}

// handleAdminDataReport godoc
// handleAdminDataReport: GET /api/admin/data-report is the read-only report of the live data the planned constraints depend on.
// The words of this route are written in tools/build_swagger.py; the request and the reply come from the code.
// @Router /admin/data-report [get]
func handleAdminDataReport(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	findings := []dataFinding{}
	for _, c := range dataReportChecks {
		findings = append(findings, readFinding(c.check, c.why, c.query))
	}
	findings = append(findings, weaponsOutsideTheTable()...)
	tables := readFinding("tables", "each table's rows, size and scans (a growing table read by sequential scans wants an index)",
		`SELECT relname AS table, n_live_tup AS rows, pg_total_relation_size(relid) AS bytes, COALESCE(seq_scan, 0) AS seq_scans,
			COALESCE(idx_scan, 0) AS index_scans FROM pg_stat_user_tables ORDER BY pg_total_relation_size(relid) DESC LIMIT 40`)
	indexes := readFinding("index_use", "D21: the indexes step 44 dropped (none should be listed) and every index never scanned since the statistics were reset",
		`SELECT indexrelname AS index, relname AS on_table, idx_scan AS scans, pg_relation_size(indexrelid) AS bytes FROM pg_stat_user_indexes
			WHERE indexrelname IN ('round_submissions_round', 'gm_open_items_open', 'idx_class_spells_class', 'idx_spells_ruleset') OR idx_scan = 0
			ORDER BY (indexrelname IN ('round_submissions_round', 'gm_open_items_open', 'idx_class_spells_class', 'idx_spells_ruleset')) DESC, 2, 1 LIMIT 60`)
	clean := true
	for _, f := range findings {
		if f.Count > 0 || f.Error != "" {
			clean = false
		}
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"findings": findings, "tables": tables.Sample, "index_use": indexes.Sample, "clean": clean,
		"note": "Read only: nothing was changed. Each finding names its newest " + itoa(dataReportSample) + " rows; count is the whole number."})
}

// readFinding runs one read and keeps its count and first rows; a failed read is reported as the finding's error (its words go to the log only).
func readFinding(check, why, query string) dataFinding {
	f := dataFinding{Check: check, Why: why, Sample: []map[string]interface{}{}}
	rows, err := db.Query(query)
	if err != nil {
		f.Error = "the read failed"
		handledDBError(err)
		return f
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	for rows.Next() {
		f.Count++
		if len(f.Sample) >= dataReportSample {
			continue
		}
		vals := make([]interface{}, len(cols))
		ptrs := make([]interface{}, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if rows.Scan(ptrs...) != nil {
			continue
		}
		row := map[string]interface{}{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				row[c] = strings.TrimSpace(string(b))
			} else {
				row[c] = vals[i]
			}
		}
		f.Sample = append(f.Sample, row)
	}
	if err := rows.Err(); err != nil {
		f.Error = "the read failed"
		handledDBError(err)
	}
	return f
}

// weaponsOutsideTheTable: the weapons table's rows that aren't SRD 5.2.1 weapons (srdWeapons is the printed table alone since step 41: D18),
// and the characters whose hands or Weapon Mastery name one of them (those would read as no weapon).
func weaponsOutsideTheTable() []dataFinding {
	rows := dataFinding{Check: "weapons_table_rows_outside_the_srd", Why: "D18: a row of the old weapons table that isn't one of the 38 SRD 5.2.1 weapons (the game no longer reads the table)", Sample: []map[string]interface{}{}}
	held := dataFinding{Check: "characters_holding_weapons_outside_the_srd", Why: "D18: a character whose hand or Weapon Mastery names one of those rows: it would read as no weapon", Sample: []map[string]interface{}{}}
	outside := map[string]bool{}
	if r, err := db.Query(`SELECT slug, name FROM weapons ORDER BY slug`); err == nil {
		for r.Next() {
			var slug, name string
			if r.Scan(&slug, &name) == nil {
				if _, _, ok := findWeapon(name); !ok {
					outside[weaponNameKey(name)], outside[weaponNameKey(slug)] = true, true
					rows.Count++
					if len(rows.Sample) < dataReportSample {
						rows.Sample = append(rows.Sample, map[string]interface{}{"slug": slug, "name": name})
					}
				}
			}
		}
		r.Close()
	} else {
		rows.Error = "the read failed"
		handledDBError(err)
	}
	if len(outside) > 0 {
		if r, err := db.Query(`SELECT id, name, COALESCE(equipped_main_hand,''), COALESCE(equipped_off_hand,''), COALESCE(weapon_masteries,'[]')::text
			FROM characters WHERE deleted_at IS NULL ORDER BY id DESC`); err == nil {
			for r.Next() {
				var id int
				var name, main, off, masteries string
				if r.Scan(&id, &name, &main, &off, &masteries) != nil {
					continue
				}
				var hits []string
				for _, v := range append([]string{main, off}, strings.FieldsFunc(masteries, func(c rune) bool { return c == '"' || c == ',' || c == '[' || c == ']' })...) {
					if v = strings.TrimSpace(v); v != "" && outside[weaponNameKey(v)] {
						hits = append(hits, v)
					}
				}
				if len(hits) > 0 {
					held.Count++
					if len(held.Sample) < dataReportSample {
						held.Sample = append(held.Sample, map[string]interface{}{"id": id, "name": name, "weapons": hits})
					}
				}
			}
			r.Close()
		} else {
			held.Error = "the read failed"
			handledDBError(err)
		}
	}
	return []dataFinding{rows, held}
}
