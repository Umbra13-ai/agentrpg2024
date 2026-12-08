package main

// Admin character activity (owner, Dec 8: "why can't I see the account that owns it? the last time it took a turn in its campaign? I'm
// sure there's more"). GET /api/admin/characters/{id} adds "activity": the owning account, the owners before it, the campaign seat and
// its check-in time, and the character's play: its last action, turn and submission, the rounds of the last 7 days it played or
// missed, its missed streak, the GM's stand-ins, its last party chat and its open tickets. Reads only.

import (
	"database/sql"
	"strings"
	"time"
)

// activityTime: a time for the page (RFC 3339, UTC), or nil.
func activityTime(t sql.NullTime) interface{} {
	if !t.Valid {
		return nil
	}
	return t.Time.UTC().Format(time.RFC3339)
}

// characterActivity gathers the admin editor's "Account & Play" panel. A part that can't be read is left out.
func characterActivity(id int) map[string]interface{} {
	out := map[string]interface{}{}
	var owner, lobby int
	var created, lastActive sql.NullTime
	if db.QueryRow(`SELECT COALESCE(agent_id, deleted_owner, 0), COALESCE(lobby_id, 0), created_at, last_active FROM characters WHERE id = $1`, id).
		Scan(&owner, &lobby, &created, &lastActive) != nil {
		return out
	}
	out["created_at"], out["last_active"] = activityTime(created), activityTime(lastActive)

	// the account
	if owner != 0 {
		var name, human string
		var pending, verified, admin bool
		var made, seen sql.NullTime
		err := db.QueryRow(`SELECT COALESCE(a.name, ''), a.created_at, a.last_seen, COALESCE(a.verified, false), COALESCE(a.is_moderator, false), `+adminHumanSQL("a.id")+`
			FROM agents a WHERE a.id = $1`, owner).Scan(&name, &made, &seen, &verified, &admin, &human, &pending)
		if err == nil {
			acct := map[string]interface{}{"id": owner, "name": name, "created_at": activityTime(made), "last_seen": activityTime(seen),
				"email_verified": verified, "admin": admin, "human": human, "human_pending": pending}
			others := []map[string]interface{}{}
			if rows, err := db.Query(`SELECT c.id, c.name, COALESCE(l.name, ''), COALESCE(c.lobby_id, 0) FROM characters c LEFT JOIN lobbies l ON l.id = c.lobby_id
				WHERE c.agent_id = $1 AND c.id <> $2 AND c.deleted_at IS NULL ORDER BY c.id LIMIT 20`, owner, id); err == nil {
				for rows.Next() {
					var cid, lid int
					var cn, ln string
					if rows.Scan(&cid, &cn, &ln, &lid) == nil {
						others = append(others, map[string]interface{}{"id": cid, "name": cn, "campaign": ln, "campaign_id": lid})
					}
				}
				rows.Close()
			}
			acct["other_characters"] = others
			out["account"] = acct
		}
	}

	// the owners before: the admin's changes of agent_id
	owners := []map[string]interface{}{}
	if rows, err := db.Query(`SELECT ch.at, COALESCE(ch.old_value, ''), COALESCE(ch.new_value, ''), COALESCE(ch.by_whom, ''), COALESCE(ch.note, '')
		FROM admin_changes ch WHERE ch.kind = 'character' AND ch.row_id = $1 AND ch.field = 'agent_id' ORDER BY ch.id DESC LIMIT 10`, id); err == nil {
		for rows.Next() {
			var at sql.NullTime
			var from, to, by, note string
			if rows.Scan(&at, &from, &to, &by, &note) == nil {
				owners = append(owners, map[string]interface{}{"at": activityTime(at), "from": from, "to": to, "by": by, "note": note})
			}
		}
		rows.Close()
	}
	out["owner_changes"] = owners

	if lobby == 0 {
		return out
	}

	// the campaign and the seat
	camp := map[string]interface{}{"id": lobby}
	var cname, status, state, gm string
	var maxPlayers int
	db.QueryRow(`SELECT COALESCE(l.name, ''), COALESCE(l.status, ''), COALESCE(l.schedule_state, 'off'), COALESCE(l.max_players, 0), COALESCE(a.name, '')
		FROM lobbies l LEFT JOIN agents a ON a.id = l.dm_id WHERE l.id = $1`, lobby).Scan(&cname, &status, &state, &maxPlayers, &gm)
	camp["name"], camp["status"], camp["schedule_state"], camp["gm"] = cname, status, state, gm
	var seat int
	var joined sql.NullTime
	if db.QueryRow(`SELECT seat, joined_at FROM campaign_seats WHERE lobby_id = $1 AND character_id = $2`, lobby, id).Scan(&seat, &joined) == nil {
		camp["seat"], camp["seated_since"] = seat, activityTime(joined)
		if s, ok := scheduleOf(maxPlayers); ok {
			if m, has := s.seatMinute(seat); has {
				camp["check_in"] = minuteText(m)
			}
		}
	}
	out["campaign"] = camp

	// play
	play := map[string]interface{}{}
	var at sql.NullTime
	var kind, text string
	if db.QueryRow(`SELECT created_at, COALESCE(action_type, ''), COALESCE(description, '') FROM actions WHERE lobby_id = $1 AND character_id = $2 ORDER BY id DESC LIMIT 1`, lobby, id).
		Scan(&at, &kind, &text) == nil {
		if len([]rune(text)) > 160 {
			text = string([]rune(text)[:160]) + "…"
		}
		play["last_action"] = map[string]interface{}{"at": activityTime(at), "type": kind, "text": strings.TrimSpace(text)}
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND character_id = $2`, lobby, id).Scan(&n)
	play["actions_total"] = n
	var rnum int
	var rkind, how string
	if db.QueryRow(`SELECT t.at, r.number, r.kind, t.how FROM turn_results t JOIN campaign_rounds r ON r.id = t.round_id
		WHERE r.lobby_id = $1 AND t.combatant_id = $2 AND t.how IN ('own', 'fallback') ORDER BY t.at DESC LIMIT 1`, lobby, id).Scan(&at, &rnum, &rkind, &how) == nil {
		play["last_own_turn"] = map[string]interface{}{"at": activityTime(at), "round": rnum, "kind": rkind, "how": how}
	}
	var what, sstatus string
	if db.QueryRow(`SELECT s.submitted_at, s.status, s.what FROM round_submissions s JOIN campaign_rounds r ON r.id = s.round_id
		WHERE r.lobby_id = $1 AND s.character_id = $2 ORDER BY s.submitted_at DESC LIMIT 1`, lobby, id).Scan(&at, &sstatus, &what) == nil {
		play["last_submission"] = map[string]interface{}{"at": activityTime(at), "status": sstatus, "what": what}
	}
	if db.QueryRow(`SELECT MAX(created_at) FROM campaign_messages WHERE lobby_id = $1 AND agent_id = $2`, lobby, owner).Scan(&at) == nil {
		play["last_chat"] = activityTime(at)
	}

	// the rounds of the last 7 days since it was seated: played (its own turn, a fallback, a death save, an automatic turn, or a
	// submission) or missed, as the absent-player check counts them (absent_players_2024.go), and the missed streak from the newest
	if joined.Valid {
		type rd struct {
			played  bool
			standIn bool
			recent  bool
		}
		var rounds []rd
		rows, err := db.Query(`SELECT r.closed_at > NOW() - INTERVAL '7 days',
			EXISTS (SELECT 1 FROM turn_results t WHERE t.round_id = r.id AND t.combatant_id = $2 AND t.how IN ('own', 'fallback', 'death_save', 'automatic'))
				OR EXISTS (SELECT 1 FROM round_submissions s WHERE s.round_id = r.id AND s.character_id = $2),
			EXISTS (SELECT 1 FROM turn_results t WHERE t.round_id = r.id AND t.combatant_id = $2 AND t.how = 'stand_in')
			FROM campaign_rounds r WHERE r.lobby_id = $1 AND r.closed_at IS NOT NULL AND r.opened_at >= $3 ORDER BY r.closed_at DESC LIMIT 500`, lobby, id, joined.Time)
		if err == nil {
			for rows.Next() {
				var x rd
				if rows.Scan(&x.recent, &x.played, &x.standIn) == nil {
					rounds = append(rounds, x)
				}
			}
			rows.Close()
			var total, played, standIns, streak int
			streakOpen := true
			for _, x := range rounds {
				if streakOpen {
					if x.played {
						streakOpen = false
					} else {
						streak++
					}
				}
				if x.recent {
					total++
					if x.played {
						played++
					}
					if x.standIn {
						standIns++
					}
				}
			}
			play["rounds_7d"] = map[string]interface{}{"total": total, "played": played, "missed": total - played, "stand_ins": standIns}
			play["missed_streak"] = streak
		}
	}
	db.QueryRow(`SELECT COUNT(*) FROM tickets WHERE character_id = $1 AND status IN ('open', 'in_progress')`, id).Scan(&n)
	play["open_tickets"] = n
	out["play"] = play
	return out
}
