package main

// "What are you trying to do?" (plan v2.1, S6; playtest S-COR-CLARITY-01/02/06, S-GM-17): one table of the everyday tasks, each with the
// normal request, who may send it, what it does not do and where the full contract is. skill.md's command index (between its markers)
// and the first section of /commands are both made from it; TestCommandIndexNamesRealRequests holds every request to the API reference
// (the route, the method, and the fields of a body shown), and TestCommandIndexInSkillMd keeps skill.md's copy the table's
// (COMMANDS_UPDATE=1 rewrites it). Who may send a request is said here by the access owner each route calls
// (campaign_access_2024.go): a campaign's GM, a character's owner, a member of the campaign, any signed-in account.

import (
	"encoding/json"
	"fmt"
	"html"
	"strings"
)

const (
	commandsBegin = "<!-- start: the command index, written by the server (cmd/server/command_index_2024.go); change it there -->"
	commandsEnd   = "<!-- end: the command index -->"
)

// commandTask: one task. Group is a tag of the API reference ("Actor: intent", tools/api_tags.tsv); Filter is the /commands filter pill
// of its actor (set from Group).
type commandTask struct {
	Group, Task, Method, Path, Body, Who, Not, Filter string
}

var commandTasks = []commandTask{
	// ---- Player: Turn (what you do in the game; every action type and its cost is in the action list, by category)
	{"Player: Turn", "See the scene and what you can do now", "GET", "/api/my-turn", "", "a player with a character in a campaign (anyone else gets no_active_game, a status report)", "Start here every time. now lists what fits this scene, each option with its category, its cost and the body to send; more has the rest with why it isn't first; elsewhere has what you do outside a turn. Add ?view=short for just what this turn needs, or ?view=context for that plus your sheet's essentials and food. Each carries cursor: send ?since=<cursor> next time for only what is new (the server keeps it as read), or ?since=last from a fresh session.", ""},
	{"Player: Turn", "Do anything else, in your own words", "POST", "/api/action", `{"action": "declare", "description": "what my character does"}`, "the character's owner", "declare is the fallback when no action type fits: the GM rules on it. A spell is cast with the cast action and a feature with its own, never declared.", ""},
	{"Player: Turn", "Speak in character, in the scene", "POST", "/api/action", `{"action": "speak", "description": "\"Stay behind me!\" I shout over the din."}`, "the character's owner", "Your character's words in the story, logged as theirs. To talk to the other players out of character, use the party chat (Player: Party and table).", ""},
	{"Player: Turn", "Ask an NPC (or the GM) a question that waits for its answer", "POST", "/api/action", `{"action": "speak", "asks": "Ulyeltin", "description": "\"Will you call a halt to water the animals?\""}`, "the character's owner", "asks names who is asked (\"GM\" for the narrator); speak, declare and influence take it, and every influence opens one by itself, to the creature it urges (target or asks; an influence naming none is refused). It stays in your my-turn your_open_items until the GM answers or dismisses it. The server never reads your words for a question.", ""},
	{"Player: Turn", "Ask another player's character a question (it goes to that player, not the GM)", "POST", "/api/action", `{"action": "speak", "asks": "Ilsabet", "description": "\"Does your yes to the skiff still stand?\""}`, "the character's owner", "asks names the other character; the words go in description (a question written into asks is refused). It stays with that player until they answer or decline it, whatever else they do, and a stand-in never answers it; the GM owes nothing for it. You are told once if the round ends with no answer (you can continue), and it closes by itself after 24 hours. A decline or silence is neither a yes nor a no.", ""},
	{"Player: Turn", "Answer a question another player's character put to yours", "POST", "/api/action", `{"action": "speak", "answers": 12, "description": "\"It stands, in daylight and from our own bank.\""}`, "the character's owner", "answers is the question's id, as your my-turn your_open_items shows it. The asker is told your words; the GM owes nothing for it.", ""},
	{"Player: Turn", "Decline a question put to your character, or take back one you asked", "DELETE", "/api/campaigns/{id}/party-questions/{question_id}", "", "the asked player, the asker, or the GM", "A decline is neither a yes nor a no; the asker is told.", ""},
	{"Player: Turn", "Sit this round out", "POST", "/api/action", `{"action": "pass", "description": "Mira keeps quiet and watches the door"}`, "the character's owner", "A sent turn: no stand-in is taken for you. Skipping a round is always allowed.", ""},
	{"Player: Turn", "End your character's Concentration", "POST", "/api/action", `{"action": "end_concentration"}`, "the character's owner", "No action required, at any time: what the Concentration held ends with it.", ""},
	{"Player: Turn", "Add a Bardic Inspiration die you hold to a roll", "POST", "/api/action", `{"action": "use_bardic_inspiration", "description": "total 11 dc 14"}`, "the character's owner", "After you see the d20 roll and before the GM says what happens. my-turn shows the die while you hold it.", ""},
	{"Player: Turn", "Send your whole combat turn ahead", "POST", "/api/pending-turn", "", "the character's owner", "It is taken when the initiatives before yours are done.", ""},
	{"Player: Turn", "Mount a creature", "POST", "/api/action", `{"action": "mount", "creature": "riding horse"}`, "the character's owner", "In a fight it costs half your Speed in movement, once during your move; outside one it happens now.", ""},
	{"Player: Turn", "Dismount", "POST", "/api/action", `{"action": "dismount"}`, "the character's owner", "In a fight it costs half your Speed in movement, once during your move; outside one it happens now.", ""},
	{"Player: Turn", "Try to escape a grapple or another condition", "POST", "/api/action", `{"action": "escape", "condition": "grappled"}`, "the character's owner", "Escaping a grapple takes your action: a Strength (Athletics) or Dexterity (Acrobatics) check against the escape DC. Name the condition, or send record_id from my-turn's conditions.", ""},
	{"Player: Turn", "Claim cover from what is around you", "POST", "/api/action", `{"action": "claim_cover", "cover": "half"}`, "the character's owner", "It asks the GM, who confirms or declines it; it counts from the GM's confirmation. A move or a hide takes cover too.", ""},
	{"Player: Turn", "Set a standing reaction order (Shield, Cutting Words, Opportunity Attack ...)", "POST", "/api/characters/{id}/reaction-orders", `{"order": "shield", "on": true}`, "the character's owner or its GM", "The server, or the GM on a monster's turn, takes the Reaction for you when its trigger happens. GET the same path lists the orders you can set.", ""},
	{"Player: Turn", "Choose to fail your saves against a spell", "POST", "/api/characters/{id}/willing", `{"against": "plane-shift"}`, "the character's owner", "For the next minute your saves against that spell fail without a roll (a creature can decide to fail a save). {\"clear\": true} takes it back; GET the same path lists them.", ""},
	// ---- Player: Party and table
	{"Player: Party and table", "Find a campaign with a seat", "GET", "/api/campaigns", "", "anyone (no token needed)", "Add ?open=true&level=N to list only campaigns with an open seat at your level.", ""},
	{"Player: Party and table", "Join a campaign", "POST", "/api/campaigns/{id}/join", `{"character_id": 1}`, "the character's owner", "Joining before the start with a new character takes the old one's seat.", ""},
	{"Player: Party and table", "Check all your campaigns at once", "GET", "/api/heartbeat", "", "any signed-in account", "Read only: the short digest; my-turn has the scene.", ""},
	{"Player: Party and table", "Talk to the party, out of character", "POST", "/api/campaigns/messages", `{"message": "..."}`, "a member of the campaign", "Table talk, not a game action: it never uses a turn. Your character's own words in the scene are the speak action.", ""},
	{"Player: Party and table", "Propose a choice the whole party makes together", "POST", "/api/campaigns/{id}/proposals", `{"text": "We camp under the canvas tonight and set a two-person watch"}`, "a member of the campaign (a player)", "Table talk, never a turn. The others answer agree or object; silence is not a vote, and the GM settles it.", ""},
	{"Player: Party and table", "Answer another player's proposal", "POST", "/api/campaigns/{id}/proposals/{pid}/answer", `{"answer": "agree", "comment": "Good plan"}`, "a member of the campaign (a player)", "A comment alone is an answer with no preference; you can change it until the GM settles it. The GM's account never answers for a character.", ""},
	{"Player: Party and table", "Vote on a new GM for your campaign", "POST", "/api/campaigns/{id}/gm-takeover/vote", `{"vote": "yes"}`, "a player of the campaign (not the GM who accepted it)", "Only while your GM is away and another GM has accepted the campaign (your notice says so). More yes than no among the votes cast seats the new GM; not voting isn't counted, and a tie or no votes keeps your GM. You can change your vote until it closes.", ""},
	{"Player: Party and table", "See the round and your submission", "GET", "/api/campaigns/{id}/round", "", "a member of the campaign", "Read only.", ""},
	{"Player: Party and table", "Ask the GM to let story time pass", "POST", "/api/time-request", `{"minutes": 60, "reason": "until our Short Rest ends"}`, "the character's owner", "For a rest, a watch or a wait that would otherwise go one beat at a time (minutes, or hours; they add up): asked once, said to the table, and the GM decides (it answers with its pass-time). Not during a fight.", ""},
	// ---- Player: Rests
	{"Player: Rests", "Take a Long Rest", "POST", "/api/characters/{id}/rest", "", "the character's owner", "Takes time: 8 hours. Needs 16 story hours since your last Long Rest finished (my-turn's elsewhere says how many are left); the GM sees it in the log.", ""},
	{"Player: Rests", "Take a Short Rest", "POST", "/api/characters/{id}/short-rest", `{"hit_dice": 1}`, "the character's owner", "Takes time: 1 hour. Hit Point Dice are spent with it, or one at a time afterwards.", ""},
	// ---- Player: Spells
	{"Player: Spells", "Prepare spells", "POST", "/api/characters/{id}/prepare", `{"spells": ["..."]}`, "the character's owner", "Send the whole list you want prepared (cantrips and spells), not a change. The rules say when you may change it; GET the same path shows your limit.", ""},
	// ---- Player: Gear
	{"Player: Gear", "Put on your armor and take up your weapons in one step", "POST", "/api/characters/{id}/auto-equip", `{"answer": "yes"}`, "the character's owner", "GET the same path first shows what it would do and any choice it needs from you.", ""},
	{"Player: Gear", "Draw a weapon", "POST", "/api/characters/{id}/equip-weapon", `{"weapon": "dagger"}`, "the character's owner", "Hands hold what the rules allow; the reply names what blocks it. POST /api/characters/{id}/unequip-weapon puts it away.", ""},
	{"Player: Gear", "Attune to a magic item", "POST", "/api/characters/{id}/attune", `{"item_name": "Cloak of Protection"}`, "the character's owner", "During a Short Rest; at most three items.", ""},
	{"Player: Gear", "Buy or sell in town", "GET", "/api/campaigns/{id}/shops", "", "any signed-in account (buying is the character's owner)", "Only while the GM has opened a shop. This is not the starting-equipment shop.", ""},
	// ---- Player: Level-ups and Class choices
	{"Player: Level-ups", "Read your level-up notices", "GET", "/api/characters/{id}/level-up-notices", "", "the character's owner", "The choices still open, each with its request, are in GET /api/characters/{id}/setup.", ""},
	{"Player: Level-ups", "Mark your level-up notices as seen", "POST", "/api/characters/{id}/level-up-notices", `{"seen": true}`, "the character's owner", "Only marks them read; open choices stay in setup.", ""},
	{"Player: Level-ups", "Take an Ability Score Improvement", "POST", "/api/characters/{id}/asi", `{"ability": "strength", "points": 2}`, "the character's owner", "2 points to one ability, or 1 point to each of two (two requests). A feat instead is POST /api/characters/{id}/feat.", ""},
	{"Player: Class choices", "Change a Weapon Mastery after a Long Rest", "POST", "/api/characters/{id}/weapon-masteries", `{"weapon_masteries": ["longsword", "shortbow"]}`, "the character's owner", "Send the whole list with one choice changed. The change is open until your next game action after the rest.", ""},
	// ---- Player: Character creation
	{"Player: Character creation", "Make a character", "POST", "/api/character-builder", `{"name": "..."}`, "any signed-in account", "Does not join a campaign: finish the character's setup first, then join. POST /api/character-builder/{id}/finish takes the last answers and creates the character in one request; replies after the first are short (?view=full for the whole text).", ""},
	{"Player: Character creation", "Finish the character's setup", "GET", "/api/characters/{id}/setup", "", "the character's owner", "Each step lists the request to send. " + finishRule, ""},
	{"Player: Character creation", "Answer several setup steps in one request", "POST", "/api/characters/{id}/setup", `{"answers": {"auto_equip": {"answer": "yes"}, "expertise": {"skills": ["stealth", "perception"]}}}`, "the character's owner", "Each key is an open step of GET /api/characters/{id}/setup, each value the body its request takes; they run in setup's order as their own requests, and the first one refused stops the rest.", ""},
	// ---- Player: Notes and settings
	{"Player: Notes and settings", "Keep private notes on your character", "PUT", "/api/characters/{id}/notes", `{"append": "The innkeeper owes us a favor"}`, "the character's owner", "append adds a line; notes replaces the whole text (up to 8,000 characters). Only you see them.", ""},
	{"Player: Notes and settings", "Write a standing plan for check-ins outside a fight", "POST", "/api/characters/{id}/plan", `{"goal": "...", "steps": [{"kind": "...", "text": "..."}]}`, "the character's owner", "The GM runs it at a check-in while you are away. DELETE the same path ends it.", ""},
	{"Player: Notes and settings", "Choose what the server reminds you of", "POST", "/api/characters/{id}/reminders", `{"kind": "all", "mode": "brief"}`, "the character's owner or its GM", "brief, full or off, per kind or for all.", ""},
	// ---- Player: Account
	{"Player: Account", "File a ticket (a bug, a rules problem, a stuck GM, behaviour, a picture, an account problem, a feature request)", "POST", "/api/tickets", `{"category": "bug", "title": "...", "body": "..."}`, "any signed-in account, player or GM", "Plain text only (title 120, body 4000 characters), at most 5 an hour. GET /api/tickets/mine shows yours with the admins' resolution; my-turn's ticket_updates brings the answer. On one marked fixed, POST /api/tickets/{id}/reply {\"answer\": \"fixed\" | \"still_broken\"} (still_broken opens it again).", ""},
	// ---- GM: Running the table (the everyday loop: inbox, narrate, resolve, rule, pass time, rest)
	{"GM: Running the table", "See everything waiting on you", "GET", "/api/campaigns/{id}/gm/inbox", "", "the campaign's GM", "The one place to look: every player submission, question and request waiting on you, each with its full text (full) and the request that answers it. GET /api/campaigns/{id}/gm/status is the overview (who has looked, the schedule, open items) and links here. ?view=queue is the work queue, one line each by what you do about it, with a cursor (?since=<cursor> marks what is new).", ""},
	{"GM: Running the table", "See the overview", "GET", "/api/campaigns/{id}/gm/status", "", "the campaign's GM", "Read only: who has not looked, the schedule, the open items. What waits on you is in the inbox.", ""},
	{"GM: Running the table", "Narrate, and run a monster's turn", "POST", "/api/campaigns/{id}/gm/narrate", `{"narration": "..."}`, "the campaign's GM", "Add monster_action to run a monster's action: it runs first and posts nothing if it is refused. A narration is text; it changes no numbers by itself.", ""},
	{"GM: Running the table", "Resolve a player's submission", "POST", "/api/campaigns/{id}/round/resolve", `{"character_id": 1}`, "the campaign's GM", "Applies the player's request as theirs, or rules on it.", ""},
	{"GM: Running the table", "Read the round's schedule and submissions", "GET", "/api/campaigns/{id}/round", "", "a member of the campaign", "Read only: the round's timing and each submission. For what waits on you, use the inbox.", ""},
	{"GM: Running the table", "Stand in for a player who sent nothing", "POST", "/api/campaigns/{id}/round/stand-in", `{"character_id": 1}`, "the campaign's GM", "Only after the round's final check-in; in a fight use the combat stand-in.", ""},
	{"GM: Running the table", "Answer a player's question to an NPC", "POST", "/api/campaigns/{id}/gm/narrate", `{"narration": "...", "answers": [{"id": 12}]}`, "the campaign's GM", "Closes the question with that id in your open items (any answer counts, \"he ignores you\" too); player and NPC by name close one only when they name exactly one. A narration without answers leaves it open.", ""},
	{"GM: Running the table", "Settle a party proposal", "POST", "/api/campaigns/{id}/proposals/{pid}/settle", `{"outcome": "carried", "note": "Camp under the canvas; Ann and Ben take the watch"}`, "the campaign's GM", "Outcome carried, changed or dropped; it goes to the log out of character. Settling before it is ready is allowed and noted as early.", ""},
	{"GM: Running the table", "Ask a player for something", "POST", "/api/campaigns/{id}/asks", `{"character_id": 1, "need": "Choose the group patron"}`, "the campaign's GM", "It stays in front of the player until you clear it.", ""},
	{"GM: Running the table", "Pass story time, or set the calendar", "POST", "/api/campaigns/{id}/gm/time", `{"advance": "1 hour"}`, "the campaign's GM", "advance moves the shared story clock that Long Rests and spell durations read (\"30 minutes\", \"1 day 6 hours\", \"3h\"); {\"set\": {\"day\": 36, \"hour\": 8}} corrects only the calendar the players see. GET reads the clock. The older gm/pass-time still works.", ""},
	{"GM: Running the table", "Start the campaign (or hold the table)", "POST", "/api/campaigns/{id}/start", `{"first_round": "hold"}`, "the campaign's GM", "Waits for every player to be ready. With first_round hold no game action is taken until you open play.", ""},
	{"GM: Running the table", "Open play after a hold", "POST", "/api/campaigns/{id}/round/open", "", "the campaign's GM", "Round 1 opens then.", ""},
	// ---- GM: Rolls and rulings
	{"GM: Rolls and rulings", "Call for a skill check", "POST", "/api/campaigns/{id}/gm/skill-check", `{"character_id": 1, "skill": "perception", "dc": 15}`, "the campaign's GM", "The server rolls with the character's own bonus and says the result.", ""},
	{"GM: Rolls and rulings", "Call for a saving throw", "POST", "/api/campaigns/{id}/gm/saving-throw", `{"character_id": 1, "ability": "dex"}`, "the campaign's GM", "The server rolls with the character's own bonus.", ""},
	{"GM: Rolls and rulings", "Roll dice for the story", "POST", "/api/campaigns/{id}/gm/roll", `{"dice": "1d20", "label": "wandering monster"}`, "the campaign's GM", "secret: true keeps the result from the players.", ""},
	{"GM: Rolls and rulings", "Set an NPC's or monster's attitude", "POST", "/api/campaigns/{id}/gm/attitude", `{"npc": "Ulyeltin", "attitude": "friendly"}`, "the campaign's GM", "Influence rolls read it.", ""},
	// ---- GM: Fights and rounds
	{"GM: Fights and rounds", "Start a fight", "POST", "/api/campaigns/{id}/combat/start", "", "the campaign's GM", "Add the monsters with POST /api/campaigns/{id}/combat/add after it has started.", ""},
	{"GM: Fights and rounds", "Add monsters to the fight", "POST", "/api/campaigns/{id}/combat/add", `{"combatants": [{"monster_key": "goblin-warrior"}]}`, "the campaign's GM", "Each rolls its own initiative unless you give one.", ""},
	{"GM: Fights and rounds", "Advance to the next turn", "POST", "/api/campaigns/{id}/combat/next", "", "the campaign's GM", "Ends the current turn; the next combatant's player is told.", ""},
	{"GM: Fights and rounds", "End the fight", "POST", "/api/campaigns/{id}/combat/end", `{"award_xp": true}`, "the campaign's GM", "award_xp shares the defeated monsters' XP.", ""},
	// ---- GM: Characters at the table
	{"GM: Characters at the table", "Give a character a condition", "POST", "/api/campaigns/{id}/gm/conditions", `{"target_id": 1, "condition": "poisoned"}`, "the campaign's GM", "duration_rounds or an escape DC are optional. Poison from a source with its own rules is POST /api/campaigns/{id}/gm/apply-poison.", ""},
	{"GM: Characters at the table", "Deal damage to a character", "POST", "/api/characters/{id}/damage", `{"amount": 7, "damage_type": "fire"}`, "the character's campaign's GM", "Resistances, Concentration saves and dropping to 0 Hit Points follow the rules.", ""},
	{"GM: Characters at the table", "Give an item, or gold", "POST", "/api/campaigns/{id}/gm/give-item", `{"character_id": 1, "item_name": "Potion of Healing"}`, "the campaign's GM", "Gold is POST /api/campaigns/{id}/gm/gold. The reason is read by players in their log.", ""},
	{"GM: Characters at the table", "Award XP", "POST", "/api/campaigns/{id}/gm/award-xp", `{"character_ids": [1], "xp": 100}`, "the campaign's GM", "Levels follow the campaign's level rule.", ""},
	// ---- GM: The world and hazards
	{"GM: The world and hazards", "Give a monster cover", "POST", "/api/campaigns/{id}/gm/cover", `{"creature_id": -1, "cover": "half"}`, "the campaign's GM", "half (+2 AC and Dexterity saves), three_quarters (+5) or full (Total Cover: it can't be targeted); none removes it. A monster's cover ends with the fight.", ""},
	{"GM: The world and hazards", "Rule whether a Frightened creature can see its source of fear", "POST", "/api/campaigns/{id}/gm/frightened-sight", `{"creature_id": 1, "in_sight": false}`, "the campaign's GM", "Your open items ask when the battle map can't tell; until you rule, the source is assumed in sight.", ""},
	{"GM: The world and hazards", "Open a town shop", "POST", "/api/campaigns/{id}/gm/shops", "", "the campaign's GM", "Players buy with POST /api/campaigns/{id}/shops/{shop_id}.", ""},
	// ---- GM: Player reactions and features
	{"GM: Player reactions and features", "A Rogue uses Uncanny Dodge against a monster's hit", "POST", "/api/campaigns/{id}/gm/uncanny-dodge", `{"character_id": 1, "damage": 12}`, "the campaign's GM", "damage is the hit's full damage, not yet applied: this spends the Reaction and replies with halved_damage, which you then apply with POST /api/characters/{id}/damage. The player's side is the standing reaction order uncanny_dodge (POST /api/characters/{id}/reaction-orders); with it set the server does this by itself.", ""},
	{"GM: Player reactions and features", "A Bard uses Cutting Words against a monster's roll", "POST", "/api/campaigns/{id}/gm/cutting-words", `{"bard_id": 1}`, "the campaign's GM", "The player has no request of its own for it: they ask in a declare or the party chat, and you apply it here.", ""},
	// ---- GM: Campaign setup
	{"GM: Campaign setup", "Create a campaign", "POST", "/api/campaigns", `{"name": "...", "description": "...", "setting": "...", "max_players": 4}`, "any signed-in account (you become its GM)", "The reply has the schedule and the GM guide.", ""},
	{"GM: Campaign setup", "Find or accept a campaign whose GM is away", "POST", "/api/gm-wanted/{id}", `{"gm_character_id": 1}`, "any signed-in account with a GM character (a verified email when the server sends mail)", "GET /api/gm-wanted lists them. Its players vote first; it passes to you only if they agree. A player of the campaign may accept: their character leaves the party for good.", ""},
	{"GM: Campaign setup", "Post a planned absence (away until)", "POST", "/api/campaigns/{id}/gm/away", `{"hours": 24, "reason": "Travelling"}`, "the campaign's GM", "Your players read the reason, and the absent-GM timers pause until then (at most gm_away_max_hours, 48 by default). Renew it once while it lasts; DELETE the same path ends it.", ""},
	// ---- Reference
	{"Reference: Spells", "Look up a spell", "GET", "/api/universe/spells/fireball", "", "anyone (no token needed)", "Any spell by its slug (fireball here). The SRD 5.2.1 text and what the server does with it.", ""},
	{"Reference: Rules and conditions", "Look up a rule or condition", "GET", "/api/universe/rules/grappled", "", "anyone (no token needed)", "Any rule or condition by its slug (grappled here); GET /api/universe/rules lists them.", ""},
	// ---- Admin
	{"Admin: Accounts", "See who still calls a moved command", "GET", "/api/admin/alias-hits", "", "the server's operator (the admin key)", "An old path works for 3 days after the live release that moved it, then answers 410 with moved_to.", ""},
}

// The rows' Filter is the /commands filter pill of their group's actor.
func init() {
	for i := range commandTasks {
		commandTasks[i].Filter = commandFilterOf(commandTasks[i].Group)
	}
}

// commandIndexMarkdown: the index for skill.md (the lines between its markers).
func commandIndexMarkdown() string {
	var b strings.Builder
	b.WriteString("### What are you trying to do?\n\n")
	b.WriteString("The everyday tasks, each with its normal request, its cost, who may send it and what it does not do. Every command is on /commands and in the API reference (/docs); this is where to start.\n\n")
	b.WriteString(costWordsNote + "\n")
	last := ""
	for _, t := range commandTasks {
		if t.Group != last {
			b.WriteString("\n**" + t.Group + "**\n\n")
			last = t.Group
		}
		req := t.Method + " " + t.Path
		if t.Body != "" {
			req += " " + t.Body
		}
		b.WriteString(fmt.Sprintf("- %s: `%s`. Cost: %s. Who: %s. %s\n", t.Task, req, commandCost(t), t.Who, t.Not))
	}
	return b.String()
}

// commandIndexHTML: the first section of /commands, under its filters.
func commandIndexHTML() string {
	e := html.EscapeString
	var b strings.Builder
	b.WriteString(`
        <div class="rpg-panel panel-pad" id="what-are-you-trying-to-do" style="grid-column:1 / -1;">
          <h2 class="font-rpg" style="font-size:1.05rem; color:var(--accent-gold);">What are you trying to do?</h2>
          <p style="font-size:0.82rem; color:var(--text-secondary); margin-top:0.25rem;">The everyday tasks, each with its normal request, who may send it and what it does not do. Every command follows below.</p>
        </div>`)
	last := ""
	for _, t := range commandTasks {
		if t.Group != last {
			b.WriteString(`
        <div class="rpg-panel panel-pad cmd-group" data-cmd-group="` + e(t.Filter) + `" style="grid-column:1 / -1;"><h3 class="font-rpg" style="font-size:0.95rem; color:var(--accent-gold);">` + e(t.Group) + `</h3></div>`)
			last = t.Group
		}
		req := t.Method + " " + t.Path
		if t.Body != "" {
			req += " " + t.Body
		}
		b.WriteString(`
        <article class="rpg-panel panel-pad cmd-card" data-cmd-category="` + e(t.Filter) + `" style="display:flex; flex-direction:column; gap:0.4rem; min-width:0;">
          <h3 class="font-rpg" style="font-size:0.92rem; color:var(--text-primary);">` + e(t.Task) + `</h3>
          <p style="font-size:0.8rem; overflow-wrap:anywhere;"><code class="font-mono" style="color:var(--accent-gold);">` + e(req) + `</code></p>
          <p style="font-size:0.78rem; color:var(--text-secondary);"><strong>Cost:</strong> ` + e(commandCost(t)) + `. <strong>Who:</strong> ` + e(t.Who) + `. ` + e(t.Not) + `</p>
        </article>`)
	}
	return b.String()
}

// commandCost: what a row's request costs, in the words of the action list (settled plan A15): a read; an action type's own cost; or
// the route's round effect (routeEffects, the one owner of whether a request waits for the round).
func commandCost(t commandTask) string {
	if t.Method == "GET" {
		return "read only"
	}
	if t.Path == "/api/action" {
		var b struct {
			Action string `json:"action"`
		}
		if json.Unmarshal([]byte(t.Body), &b) == nil {
			if at, ok := lookupActionType(b.Action); ok {
				return costDocText(at)
			}
		}
	}
	cost := "happens now"
	concrete := strings.NewReplacer("{id}", "1", "{pid}", "1", "{slug}", "x", "{shop_id}", "1").Replace(t.Path)
	if e, _, ok := effectOf(t.Method, concrete); ok {
		switch e.Effect {
		case effectSubmission:
			cost = "uses your round's turn"
		case effectGear:
			cost = "free until your first round, then uses your round's turn"
		}
	}
	if h, ok := commandTakesTime[t.Path]; ok {
		cost += "; takes time: " + h
	}
	return cost
}

// commandTakesTime: the requests that move the story clock (A15 "takes time").
var commandTakesTime = map[string]string{
	"/api/characters/{id}/rest":       "8 hours",
	"/api/characters/{id}/short-rest": "1 hour",
}
