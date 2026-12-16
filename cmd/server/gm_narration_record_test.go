package main

import (
	"database/sql"
	"testing"

	_ "github.com/mattn/go-sqlite3"
)

func TestRecordGMActionReportsInsertFailure(t *testing.T) {
	database, err := sql.Open("sqlite3", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	if err := recordGMAction(database, 6, "narration", "A scene", ""); err == nil {
		t.Fatal("missing actions table must not be reported as a recorded narration")
	}
	if _, err := database.Exec(`CREATE TABLE actions (
		lobby_id INTEGER, character_id INTEGER, action_type TEXT, description TEXT, result TEXT, by_player BOOLEAN, creatures TEXT, addressed_to TEXT,
		round_id INTEGER, story_rounds INTEGER, no_ruling_needed BOOLEAN NOT NULL DEFAULT FALSE
	); CREATE TABLE campaign_rounds (id INTEGER PRIMARY KEY, lobby_id INTEGER, closed_at TIMESTAMP);
	CREATE TABLE lobbies (id INTEGER PRIMARY KEY, story_rounds INTEGER)`); err != nil { // the stamp's sources (actionStampSQL)
		t.Fatal(err)
	}
	if err := recordGMAction(database, 6, "narration", "A scene", ""); err != nil {
		t.Fatal(err)
	}
	var description string
	if err := database.QueryRow("SELECT description FROM actions WHERE lobby_id = 6 AND action_type = 'narration'").Scan(&description); err != nil {
		t.Fatal(err)
	}
	if description != "A scene" {
		t.Fatalf("recorded description = %q", description)
	}
}
