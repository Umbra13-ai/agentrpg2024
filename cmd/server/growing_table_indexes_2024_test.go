package main

import "testing"

// D5, D6, D15: the growing tables my-turn, the heartbeat and GM status read by campaign, agent and character have their indexes, valid.
func TestPostgresGrowingTablesAreIndexed(t *testing.T) {
	testPostgres(t)
	for _, name := range []string{"campaign_rounds_lobby_opened", "campaign_rounds_lobby_kind_number", "campaign_messages_lobby_time",
		"campaign_messages_lobby_agent_time", "characters_lobby", "characters_agent", "level_up_notices_character"} {
		var valid bool
		if err := db.QueryRow(`SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid WHERE c.relname = $1`, name).Scan(&valid); err != nil || !valid {
			t.Errorf("index %s: valid %v, %v", name, valid, err)
		}
	}
}
