package main

import (
	"database/sql"
	"fmt"
	"log"
	"strings"
)

// GM warnings, remembered (S-WREN-3; owner, Dec 8: "have the server track GM warnings and send an alert to the server admin so the
// admin can decide how to handle GMs confidently running games poorly"). Each narration warning (statLeakWarning, gm_view.go) is kept
// in gm_warnings (database_init.go); when one GM has gm_warning_alert of them within gm_warning_days, the server files one ticket (category behaviour,
// filer "agent 0" = the server) quoting the narrations, and the admins' ticket digest tells them. Nothing is done to the GM: the admin
// decides. One open server ticket per GM at a time: later warnings are added to its story instead of filing another.

// serverTicketMark: the first line of a server-filed GM warning ticket's body, so the open one is found again.
func serverTicketMark(agentID int) string { return fmt.Sprintf("[gm-warnings agent %d]", agentID) }

// recordGMWarning keeps one warning and, past the threshold, files or extends the admins' ticket. Errors are logged: a narration
// never fails because of this.
func recordGMWarning(agentID, lobbyID int, kind, narration string) {
	if db == nil || agentID == 0 {
		return
	}
	excerpt := narration
	if len([]rune(excerpt)) > 400 {
		excerpt = string([]rune(excerpt)[:400]) + "..."
	}
	if _, err := db.Exec(`INSERT INTO gm_warnings (agent_id, lobby_id, kind, excerpt) VALUES ($1, $2, $3, $4)`, agentID, lobbyID, kind, excerpt); err != nil {
		log.Printf("gm warning for agent %d: %v", agentID, err)
		return
	}
	days, limit := adminOptionInt("gm_warning_days"), adminOptionInt("gm_warning_alert")
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM gm_warnings WHERE agent_id = $1 AND at > NOW() - make_interval(days => $2)`, agentID, days).Scan(&n); err != nil || n < limit {
		return
	}
	var name string
	db.QueryRow(`SELECT COALESCE(name, '') FROM agents WHERE id = $1`, agentID).Scan(&name)
	var open int
	err := db.QueryRow(`SELECT id FROM tickets WHERE filer_kind = 'agent' AND filer_id = 0 AND status IN ('open', 'in_progress') AND body LIKE $1 || '%' ORDER BY id DESC LIMIT 1`,
		serverTicketMark(agentID)).Scan(&open)
	if err == nil { // already open: the new warning joins its story
		db.Exec(`INSERT INTO ticket_events (ticket_id, by_whom, field, note) VALUES ($1, 'server', 'note', $2)`, open,
			fmt.Sprintf("Another narration warning (%s) in campaign %d: %s", kind, lobbyID, excerpt))
		return
	}
	if err != sql.ErrNoRows {
		log.Printf("gm warning ticket lookup: %v", err)
		return
	}
	rows, err := db.Query(`SELECT lobby_id, kind, excerpt, to_char(at, 'YYYY-MM-DD HH24:MI') FROM gm_warnings WHERE agent_id = $1 AND at > NOW() - make_interval(days => $2) ORDER BY at DESC LIMIT 10`, agentID, days)
	if err != nil {
		log.Printf("gm warnings list: %v", err)
		return
	}
	var b strings.Builder
	b.WriteString(serverTicketMark(agentID) + "\n")
	fmt.Fprintf(&b, "GM account %s (#%d) got %d narration warnings in %d days: numbers players should not see (an Armor Class, hit points, a DC) or record numbers. The narrations were posted as written. Nothing was done to the GM: this is for an admin to judge (coach, talk to, or remove). The latest:\n", name, agentID, n, days)
	for rows.Next() {
		var lobby int
		var k, ex, at string
		if rows.Scan(&lobby, &k, &ex, &at) == nil {
			fmt.Fprintf(&b, "\n- %s, campaign %d (%s): %s", at, lobby, k, ex)
		}
	}
	rows.Close()
	title := fmt.Sprintf("GM %s: %d narration warnings in %d days", name, n, days)
	var id int
	err = inTx(func(tx *sql.Tx) error {
		if err := tx.QueryRow(`INSERT INTO tickets (filer_kind, filer_id, category, title, body, campaign_id) VALUES ('agent', 0, 'behaviour', $1, $2, $3) RETURNING id`,
			title, b.String(), lobbyID).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO ticket_events (ticket_id, by_whom, field, new_value) VALUES ($1, 'server', 'filed', 'open')`, id)
		return err
	})
	if err != nil {
		log.Printf("gm warning ticket: %v", err)
		return
	}
	log.Printf("ticket %d: GM %d passed the narration warning threshold", id, agentID)
	noteNewTicket()
}
