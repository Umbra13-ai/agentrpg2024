package main

// The passes over every character that bring rows saved before a rule in line with it (owner, Dec 1). They ran at every start, each over
// the whole characters table, so a start grew slower with every character the server held (about a minute at 32,000 characters). A
// write already keeps each rule for the rows it saves (the item weights on load, the hands on every inventory save, the proficiencies on
// the routes that grant them, the prepared list and the focus at creation), so a repair is needed once per database: it runs at a start
// only while startup_repairs_done has no record of its name at its version, and is recorded once it succeeds. A change to a repair's
// rule that old rows must follow again is a new version (it runs once more); a failed repair is not recorded and is tried at the next
// start. Like the schema steps, two instances starting together may both run one: each repair is idempotent.

import "log"

// startupRepair: one pass, its name and the version of its rule.
type startupRepair struct {
	Name    string
	Version int
	Run     func() error
}

// startupRepairs is the one list (a new repair is one row; TestNoStartupPassOutsideTheRepairs checks).
var startupRepairs = []startupRepair{
	{"class_proficiencies", 1, backfillProficiencies}, // proficiency_sync.go
	{"item_weights", 1, backfillItemWeights},          // srd_gear.go
	{"focus_placeholders", 1, cleanFocusPlaceholders}, // starting_equipment.go
	{"prepared_lists", 1, backfillPreparedLists},      // prepared_spells_2024.go
	{"held_marks", 1, repairHeldMarks},                // equipped_weapons.go
}

// runStartupRepairs runs the repairs this database hasn't recorded.
func runStartupRepairs() { runRepairs(startupRepairs) }

func runRepairs(list []startupRepair) {
	for _, r := range list {
		var done bool
		if err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM startup_repairs_done WHERE name = $1 AND version = $2)`, r.Name, r.Version).Scan(&done); err != nil {
			log.Printf("startup repair %s: couldn't read its record (tried at the next start): %v", r.Name, err)
			continue
		}
		if done {
			continue
		}
		if err := r.Run(); err != nil {
			log.Printf("startup repair %s failed (tried at the next start): %v", r.Name, err)
			continue
		}
		if _, err := db.Exec(`INSERT INTO startup_repairs_done (name, version) VALUES ($1, $2) ON CONFLICT DO NOTHING`, r.Name, r.Version); err != nil {
			log.Printf("startup repair %s ran, but its record wasn't written (it runs again at the next start): %v", r.Name, err)
			continue
		}
		log.Printf("startup repair %s (version %d) done", r.Name, r.Version)
	}
}
