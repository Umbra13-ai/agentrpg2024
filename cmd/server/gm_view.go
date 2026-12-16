package main

// What a GM may see and a player may not: monster AC, hit points and stat blocks.
// Players see a monster's name, type and a descriptive health ("wounded", "bloodied").
// They never see its Armor Class, exact hit points, abilities, actions or resistances.
// The GM gets all of it: GET /api/campaigns/{id}/combat and GET /api/campaigns/{id}/gm/status list
// every combatant with `ac`, `hp`, `max_hp` and a `stat_block`, and
// GET /api/universe/monsters/{slug} returns the full stat block to a GM.

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

// requestIsGM reports whether the caller is signed in and runs at least one campaign (or is an admin).
func requestIsGM(r *http.Request) bool {
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		return false
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM lobbies WHERE dm_id = $1`, agentID).Scan(&n)
	return n > 0
}

// requestIsGMOf reports whether the caller is the GM of this campaign.
func requestIsGMOf(r *http.Request, campaignID int) bool {
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		return false
	}
	role, _, _ := campaignRole(agentID, campaignID) // campaign_access_2024.go
	return role == "gm"
}

// monsterStatBlock is the full stat block of a monster, for the GM.
func monsterStatBlock(slug string) map[string]interface{} {
	if slug == "" {
		return nil
	}
	var name, size, mtype, hitDice, cr, resist, immune, vuln, condImm string
	var ac, hp, speed, str, dex, con, intl, wis, cha, xp int
	var actions []byte
	err := monsterQueryRow(`SELECT name, COALESCE(size,''), COALESCE(type,''), COALESCE(ac,0), COALESCE(hp,0), COALESCE(hit_dice,''), COALESCE(speed,0),
		COALESCE(str,10), COALESCE(dex,10), COALESCE(con,10), COALESCE(intl,10), COALESCE(wis,10), COALESCE(cha,10), COALESCE(cr,''), COALESCE(xp,0), COALESCE(actions,'[]'),
		COALESCE(damage_resistances,''), COALESCE(damage_immunities,''), COALESCE(damage_vulnerabilities,''), COALESCE(condition_immunities,'')
		FROM monsters WHERE slug = $1`, slug).
		Scan(&name, &size, &mtype, &ac, &hp, &hitDice, &speed, &str, &dex, &con, &intl, &wis, &cha, &cr, &xp, &actions, &resist, &immune, &vuln, &condImm)
	if err != nil {
		return nil
	}
	m := map[string]interface{}{"name": name, "size": size, "type": mtype, "ac": ac, "hp": hp, "hit_dice": hitDice, "speed": speed,
		"str": str, "dex": dex, "con": con, "int": intl, "wis": wis, "cha": cha, "cr": cr, "xp": xp, "actions": json.RawMessage(actions)}
	// the rest of the stat block: traits (Pack Tactics, Magic Resistance ...), bonus actions, reactions, Legendary Actions
	var traits, bonus, reactions, legendary []byte
	monsterQueryRow(`SELECT COALESCE(traits,'[]'), COALESCE(bonus_actions,'[]'), COALESCE(reactions,'[]'), COALESCE(legendary_actions,'[]') FROM monsters WHERE slug = $1`, slug).
		Scan(&traits, &bonus, &reactions, &legendary)
	if t := traitsForGM(slug); len(t) > 0 { // each trait with what the server does about it, or that the GM applies it
		m["traits"] = t
		traits = nil
	}
	if r := entryReports(monsterMetaFor(slug)); len(r) > 0 { // what a rule of the server reads in each entry, sentence by sentence, and what the GM resolves (monster_entry_verdicts_2024.go)
		m["entry_rules"] = r
	}
	if c := replaceChoicesView(monsterMetaFor(slug)); len(c) > 0 { // what an entry can replace part of itself with: monster_action's "use"
		m["action_choices"] = c
	}
	if o := optionalEffectsView(monsterMetaFor(slug)); len(o) > 0 { // what the creature may also choose on a hit, once a turn: monster_action's "use"
		m["optional_effects"] = o
	}
	for k, v := range map[string][]byte{"traits": traits, "bonus_actions": bonus, "reactions": reactions, "legendary_actions": legendary} {
		if len(v) > 2 && string(v) != "null" {
			m[k] = json.RawMessage(v)
		}
	}
	if resist != "" {
		m["damage_resistances"] = resist
	}
	if immune != "" {
		m["damage_immunities"] = immune
	}
	if vuln != "" {
		m["damage_vulnerabilities"] = vuln
	}
	if condImm != "" {
		m["condition_immunities"] = condImm
	}
	return m
}

// gmCombatants lists every combatant with the numbers only the GM may see.
func gmCombatants(turnOrderJSON []byte, lobbyID int) []map[string]interface{} {
	var entries []struct {
		ID         int    `json:"id"`
		Name       string `json:"name"`
		Initiative int    `json:"initiative"`
		IsMonster  bool   `json:"is_monster"`
		MonsterKey string `json:"monster_key"`
		HP         int    `json:"hp"`
		MaxHP      int    `json:"max_hp"`
		AC         int    `json:"ac"`
	}
	json.Unmarshal(turnOrderJSON, &entries)
	out := []map[string]interface{}{}
	for _, e := range entries {
		c := map[string]interface{}{"id": e.ID, "name": e.Name, "initiative": e.Initiative, "is_monster": e.IsMonster}
		if e.IsMonster {
			if cs := monsterConditionViews(lobbyID, e.ID); len(cs) > 0 {
				c["conditions"] = cs
			}
			if ef := combatEffectViews(lobbyID, e.ID); len(ef) > 0 {
				c["effects"] = ef
			}
			if optionalRiderUsed(lobbyID, e.ID) {
				c["optional_effect_used_this_turn"] = true // its once-a-turn optional hit effect is spent until its next turn
			}
		}
		if sp := spellEffectViews(lobbyID, e.ID); len(sp) > 0 {
			c["spell_effects"] = sp
		}
		if !e.IsMonster {
			if dk := deckEffects(e.ID); len(dk) > 0 {
				c["deck_effects"] = dk // lasting Mysterious Deck cards: the Flames' devil, the Rogue, the Donjon ...
			}
		}
		if e.IsMonster {
			c["ac"], c["hp"], c["max_hp"] = e.AC, e.HP, e.MaxHP
			if e.MonsterKey != "" {
				c["monster_key"] = e.MonsterKey
				if sb := monsterStatBlock(e.MonsterKey); sb != nil {
					c["stat_block"] = sb
				}
			}
		} else {
			var hp, maxHP, ac int
			if db.QueryRow(`SELECT hp, max_hp, ac FROM characters WHERE id = $1`, e.ID).Scan(&hp, &maxHP, &ac) == nil {
				c["ac"], c["hp"], c["max_hp"] = ac, hp, maxHP
			}
		}
		out = append(out, c)
	}
	return out
}

var revealsStats = regexp.MustCompile(`(?i)\b(?:AC|armor class)\s*(?:of\s*)?\d+\b|\b\d+\s*(?:hp|hit points)\b|\b(?:hp|hit points)\s*[:=]?\s*\d+\b|\bDC\s*\d+\b|\bthe (?:module|adventure|book) (?:says|gives|lists|calls for)\b`)

// revealsRecordNumbers: the server's own record numbers in words a player reads ("narration 4709", "Marigold's actual Search 5223",
// "actual5160"): players cannot look them up and they read as leaked internal ids (playtest S-BRISA-12).
var revealsRecordNumbers = regexp.MustCompile(`(?i)\b(?:narration|record|entry|action|actual\w*(?:\s+\w+)?|log)\s*#?\d{3,}\b`)

// recordNumberWarning: "" or what to say to a GM whose text (a narration, the reason of a gold award) names a record by its number.
// The one check, read by narrate and by the gold award's reply.
func recordNumberWarning(text string) string {
	if revealsRecordNumbers.MatchString(text) {
		return "Your text names a record by its number (\"narration 4709\", \"actual 5223\"). Players cannot look those up and they read as leaked internal ids: say what the player did in words (\"Marigold's Search\") and keep record numbers out of narration and gold reasons."
	}
	return ""
}

const statLeakStatsWarning = "Your narration seems to include an Armor Class, hit point number, DC or the module's own words. Players should learn only whether an attack hit or missed and how a creature looks (wounded, bloodied), and a task's difficulty in story terms (\"the chain looks old but thick\"), never an AC, exact hit points, a DC or what the module says. The narration was posted as written and stays in the log: a narration can't be edited or removed. If the number wasn't meant to be shown, post a corrected narration with POST /api/campaigns/{id}/gm/narrate."

// statLeakWarning warns a GM whose narration seems to give away a number players should not see: an Armor Class, Hit Points, a DC,
// the module's own words, or a record number.
func statLeakWarning(narration string) string {
	warn := ""
	if revealsStats.MatchString(narration) {
		warn = statLeakStatsWarning
	}
	if w := recordNumberWarning(narration); w != "" {
		warn = strings.TrimSpace(warn + " " + w)
	}
	return warn
}
