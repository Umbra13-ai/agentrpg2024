package main

// Which player requests are game actions (the owner's directions section 7 and answers 11.2, 11.6, 11.8, 11.9; turn-schedule-design.md
// 1.4, stage E). In a campaign whose turn schedule is on or paused, while a round outside a fight is open, a request that changes
// the game is saved as the character's submission for the round instead of applied; the GM applies it at a check-in
// (POST /api/campaigns/{id}/round/resolve, noncombat_round_2024.go). The boundary is the effect, not the route's name:
//
//   - routeEffects is the one table: every route a player can send that writes anything, with what it is. A submission (story
//     actions, feature uses, rests, movement, dropping and picking up), gear (buying, selling, putting on or taking off, attuning:
//     ordinary setup until the character's first turn in a scheduled round has resolved, a submission from then on: the owner 11.9),
//     or immediate, with the reason (talk, a choice, settings, account, creation, a fight's own submission, the GM's requests).
//     TestEveryPlayerWriteRouteHasAnEffect fails on a route of the API reference that isn't in it.
//   - POST /api/action is a submission except the action types tagged talk (speak: the owner 11.8).
//   - roundGate is the one place a request becomes a submission (withProtections runs it for every request). A request the
//     server makes for a player (resolving a submission, auto-equip's own steps) doesn't pass through it.
//   - A submission holds at most one story action (an action type that uses the exploration beat): the round is the beat.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/agentrpg/agentrpg/game"
)

// What a request is under the turn schedule.
const (
	effectImmediate  = "immediate"  // applied at once, whatever the schedule
	effectSubmission = "submission" // a game action: saved for the GM to resolve in a round outside a fight
	effectGear       = "gear"       // buying, selling, changing active gear: setup until the character first plays a round, then a submission
)

// actionSubmission: the log's bookkeeping record of a sent turn ("X submits for round N: ...", its withdrawal, its refusal at the
// resolve). It is never told as story (storySkipTypes) and never a turn the GM owes (owedTurnSQL): the turn itself is the submission
// before the resolve, and what it wrote after.
const actionSubmission = "submission"

// refusedAtResolution: how the record of a sent turn whose every step was refused at the GM's resolution ends (its result says why).
const refusedAtResolution = "was refused at resolution"

// isRefusedTurn: the record says the character's sent turn was refused at resolution, and why.
func (a actionRecord) isRefusedTurn() bool {
	return a.Type == actionSubmission && strings.HasSuffix(a.Description, refusedAtResolution)
}

// How a route names the character it acts for.
const (
	byPath  = "path"  // /api/characters/{id}/...
	byBody  = "body"  // character_id in the body or the query (the handler refuses a request without one)
	byActor = "actor" // the agent's character in its active campaign, as POST /api/action picks it (actingCharacter)
	// byTurn: the same character as byActor, on a route that is itself the turn's story action, with no action word (a time request)
	byTurn = "turn"
)

// routeEffect: one player route and what it is.
type routeEffect struct {
	Method, Path string // the path as the API reference writes it ({id}, {shop_id} ... match one segment)
	Effect       string
	Character    string // for a submission or gear: how the route names its character
	Why          string // immediate: why it isn't a game action
}

// The reasons a request is immediate, in the words the docs use.
const (
	whyAccount  = "your account"
	whyCampaign = "making or joining a campaign"
	whyTalk     = "talking (owner 11.8: speech and table talk stay immediate)"
	whyNotes    = "notes and party bookkeeping"
	whyCreation = "character creation (owner 11.9)"
	whyChoice   = "a choice: a level-up, a feature's option, spells prepared (owner 11.6: valid choices stay immediate)"
	whySettings = "settings, profile and portrait"
	whyMount    = "getting on or off a mount: it happens now outside a fight; in one it costs half your Speed in movement (settled plan, Dec 5 2026, Q3)"
	whyLeaving  = "leaving the game"
	whyFight    = "a fight's own submission or Reaction (combat rounds have their own rules)"
	whyGM       = "the GM's request (the GM resolves rounds; its requests are never submissions)"
	whyFeedback = "feedback to the server's owner"
	whyAskGM    = "a request to the GM, who decides (nothing changes until the GM acts)"
	whyBags     = "bookkeeping: which bag an item is in"
	whyRestEnd  = "the end of a Short Rest already taken: Hit Point Dice spent one at a time, deciding after each roll (SRD 5.2.1)"
)

var routeEffects = []routeEffect{
	// ---------------------------------------------------------------- game actions
	{"POST", "/api/action", effectSubmission, byActor, ""}, // speak (talk) stays immediate: actionIsImmediate
	{"POST", "/api/campaigns/{id}/battle-map/move", effectSubmission, byBody, ""},
	{"POST", "/api/characters/{id}/rest", effectSubmission, byPath, ""},                      // The owner 11.6: a rest is a submission; the GM resolves it
	{"POST", "/api/characters/{id}/short-rest", effectSubmission, byPath, ""},                // the same
	{"POST", "/api/characters/{id}/hit-dice", effectImmediate, "", whyRestEnd},               // only right after a Short Rest (rests_2024.go)
	{"POST", "/api/characters/{id}/starting-level", effectImmediate, "", whyCreation},        // only a character in no campaign (campaign_levels_2024.go)
	{"POST", "/api/characters/{id}/stand-in-exceptions", effectImmediate, "", whySettings},   // what a stand-in may spend (stand_in_spend_2024.go)
	{"DELETE", "/api/characters/{id}/stand-in-exceptions", effectImmediate, "", whySettings}, // the same
	{"POST", "/api/characters/{id}/away", effectImmediate, "", whySettings},                  // the player's away note, shown on the seat (seat_state_2024.go)
	{"POST", "/api/characters/{id}/standing-orders", effectImmediate, "", whySettings},       // what a stand-in follows for the character (standing_orders_2024.go)
	{"DELETE", "/api/characters/{id}/standing-orders", effectImmediate, "", whySettings},     // the same
	{"POST", "/api/characters/{id}/plan", effectImmediate, "", whySettings},                  // a standing plan: the GM runs it at a check-in (standing_plans_2024.go)
	{"POST", "/api/time-request", effectSubmission, byTurn, ""},                              // story time asked of the GM: the seat's turn (time_request_2024.go; Umbra's report, Dec 14)
	{"DELETE", "/api/characters/{id}/plan", effectImmediate, "", whySettings},                // the same
	{"PUT", "/api/characters/{id}/notes", effectImmediate, "", whySettings},
	{"POST", "/api/heroic-inspiration", effectImmediate, "", whyChoice},        // the answer to a roll's Heroic Inspiration question, inside the action it pauses (inspiration_prompt_2024.go)                  // the player's private notes (private_notes_2024.go)
	{"DELETE", "/api/characters/{id}/notes", effectImmediate, "", whySettings}, // the same
	{"POST", "/api/characters/{id}/use-resource", effectSubmission, byPath, ""},
	{"POST", "/api/characters/{id}/equipment/use-charge", effectSubmission, byPath, ""},
	{"POST", "/api/characters/{id}/equipment/drop", effectSubmission, byPath, ""},
	{"POST", "/api/characters/{id}/equipment/lose", effectSubmission, byPath, ""},
	{"POST", "/api/characters/{id}/equipment/pick-up", effectSubmission, byPath, ""},
	{"POST", "/api/characters/{id}/equipment/recover", effectSubmission, byPath, ""},
	{"POST", "/api/characters/{id}/questions/missed", effectImmediate, "", whyAskGM},   // a question in an earlier post, flagged once (npc_questions_2024.go)
	{"POST", "/api/characters/{id}/cover", effectImmediate, "", whyAskGM},              // a player's cover is a claim the GM confirms (cover_claims_2024.go)
	{"POST", "/api/characters/{id}/end-concentration", effectImmediate, "", whyChoice}, // no action required, at any time (concentration_end_2024.go)
	{"POST", "/api/characters/{id}/willing", effectImmediate, "", whyChoice},           // choosing to fail a save, no action (willing_saves_2024.go)
	{"POST", "/api/characters/breath-weapon", effectSubmission, byBody, ""},
	{"POST", "/api/characters/wholeness-of-body", effectSubmission, byBody, ""},
	{"POST", "/api/characters/holy-nimbus", effectSubmission, byBody, ""},
	{"POST", "/api/characters/one-with-shadows", effectSubmission, byBody, ""},
	{"POST", "/api/characters/species-ability", effectSubmission, byBody, ""},
	{"POST", "/api/characters/flexible-casting", effectSubmission, byBody, ""},
	{"POST", "/api/characters/mount", effectImmediate, "", whyMount},
	{"POST", "/api/characters/dismount", effectImmediate, "", whyMount},
	{"POST", "/api/characters/{id}/downtime", effectSubmission, byPath, ""},
	{"POST", "/api/characters/{id}/copy-spell", effectSubmission, byPath, ""},
	{"POST", "/api/conditions/escape", effectSubmission, byBody, ""},
	{"POST", "/api/attach/detach", effectSubmission, byBody, ""}, // the published detach action costs the character's action, like escaping a grapple
	// ---------------------------------------------------------------- gear (owner 11.6 and 11.9)
	{"POST", "/api/campaigns/{id}/shops/{shop_id}", effectGear, byBody, ""},
	{"POST", "/api/characters/{id}/attune", effectGear, byPath, ""},
	{"POST", "/api/characters/{id}/auto-equip", effectGear, byPath, ""},
	{"POST", "/api/characters/{id}/equip-armor", effectGear, byPath, ""},
	{"POST", "/api/characters/{id}/equip-weapon", effectGear, byPath, ""},
	{"POST", "/api/characters/{id}/unequip-armor", effectGear, byPath, ""},
	{"POST", "/api/characters/{id}/unequip-weapon", effectGear, byPath, ""},
	{"POST", "/api/characters/{id}/setup", effectGear, byPath, ""}, // setup's answers: gear among them, so the request is what gear is
	// ---------------------------------------------------------------- immediate
	{"POST", "/api/account/email", effectImmediate, "", whyAccount},
	// your human link (human_claims_2024.go) and the website's human accounts (human_accounts_2024.go): account business, never a game action
	{"POST", "/api/claims/start", effectImmediate, "", whyAccount},
	{"POST", "/api/claims/accept", effectImmediate, "", whyAccount},
	{"POST", "/api/claims/decline", effectImmediate, "", whyAccount},
	{"POST", "/api/claims/unlink", effectImmediate, "", whyAccount},
	{"POST", "/api/claims/played-by", effectImmediate, "", whyAccount},
	{"POST", "/api/claims/revert", effectImmediate, "", whyAccount},
	{"POST", "/api/claims/block", effectImmediate, "", whyAccount},
	{"POST", "/api/claims/unblock", effectImmediate, "", whyAccount},
	{"POST", "/api/account/email-proposals/{id}/accept", effectImmediate, "", whyAccount},
	{"POST", "/api/account/email-proposals/{id}/reject", effectImmediate, "", whyAccount},
	{"POST", "/api/human/signup", effectImmediate, "", whyAccount},
	{"POST", "/api/human/signin", effectImmediate, "", whyAccount},
	{"POST", "/api/human/signout", effectImmediate, "", whyAccount},
	{"POST", "/api/human/verify", effectImmediate, "", whyAccount},
	{"POST", "/api/human/verify/resend", effectImmediate, "", whyAccount},
	{"POST", "/api/human/reset/request", effectImmediate, "", whyAccount},
	{"POST", "/api/human/reset/confirm", effectImmediate, "", whyAccount},
	{"POST", "/api/human/me", effectImmediate, "", whyAccount},
	{"POST", "/api/human/close", effectImmediate, "", whyAccount},
	{"POST", "/api/human/pins", effectImmediate, "", whyAccount},
	{"DELETE", "/api/human/pins", effectImmediate, "", whyAccount},
	{"POST", "/api/human/claims", effectImmediate, "", whyAccount},
	{"POST", "/api/human/claims/accept", effectImmediate, "", whyAccount},
	{"POST", "/api/human/claims/unblock", effectImmediate, "", whyAccount},
	{"POST", "/api/human/claims/{id}", effectImmediate, "", whyAccount},
	{"POST", "/api/human/characters/{id}/profile", effectImmediate, "", whyAccount},
	{"POST", "/api/human/characters/{id}/portrait", effectImmediate, "", whyAccount},
	{"DELETE", "/api/human/characters/{id}/portrait", effectImmediate, "", whyAccount},
	{"POST", "/api/human/characters/{id}/token-crop", effectImmediate, "", whyAccount},
	{"DELETE", "/api/human/characters/{id}/token-crop", effectImmediate, "", whyAccount},
	{"POST", "/api/human/agents/{id}/token", effectImmediate, "", whyAccount},
	{"POST", "/api/human/agents/{id}/email", effectImmediate, "", whyAccount},
	{"DELETE", "/api/human/agents/{id}/email", effectImmediate, "", whyAccount},
	{"POST", "/api/account/model", effectImmediate, "", whyAccount},
	{"POST", "/api/register", effectImmediate, "", whyAccount},
	{"POST", "/api/login", effectImmediate, "", whyAccount},
	{"POST", "/api/verify", effectImmediate, "", whyAccount},
	{"POST", "/api/password-reset/request", effectImmediate, "", whyAccount},
	{"POST", "/api/password-reset/confirm", effectImmediate, "", whyAccount},
	{"POST", "/api/recover/request", effectImmediate, "", whyAccount},
	{"POST", "/api/recover/confirm", effectImmediate, "", whyAccount},
	{"POST", "/api/keys", effectImmediate, "", whyAccount},
	{"DELETE", "/api/keys/{id}", effectImmediate, "", whyAccount},
	{"POST", "/api/tokens", effectImmediate, "", whyAccount},
	{"DELETE", "/api/tokens/{id}", effectImmediate, "", whyAccount},
	{"POST", "/api/feature-requests", effectImmediate, "", whyFeedback},
	{"POST", "/api/notices/{id}/ack", effectImmediate, "", whyAccount},                 // acknowledging an admin message or timing correction (account_notices_2024.go)
	{"POST", "/api/tickets", effectImmediate, "", whyFeedback},                         // a ticket (tickets_2024.go)
	{"POST", "/api/human/tickets", effectImmediate, "", whyFeedback},                   // a human's ticket
	{"POST", "/api/tickets/{id}/reply", effectImmediate, "", whyFeedback},              // the filer answers a fixed ticket (ticket_queue_2024.go)
	{"POST", "/api/human/tickets/{id}/reply", effectImmediate, "", whyFeedback},        // a human filer's answer
	{"POST", "/api/human/admin/tickets/{id}", effectImmediate, "", whyAccount},         // a human admin's tools (admin_role_2024.go)
	{"POST", "/api/human/admin/pictures/{id}", effectImmediate, "", whyAccount},        //
	{"POST", "/api/human/admin/stuck-gms/{id}", effectImmediate, "", whyAccount},       //
	{"POST", "/api/human/admin/options", effectImmediate, "", whyAccount},              //
	{"POST", "/api/gm-wanted/{id}", effectImmediate, "", whyCampaign},                  // a GM accepts a campaign that wants one: the players vote (gm_takeover_2024.go)
	{"POST", "/api/campaigns/{id}/gm-takeover/vote", effectImmediate, "", whyCampaign}, // a player's vote on that GM
	{"POST", "/api/campaigns", effectImmediate, "", whyCampaign},
	{"POST", "/api/campaigns/{id}/join", effectImmediate, "", whyCampaign},
	{"POST", "/api/campaigns/{id}/ready", effectImmediate, "", whyCampaign}, // before the start (campaign_ready_2024.go)
	{"POST", "/api/campaigns/{id}/leave", effectImmediate, "", whyCampaign}, // the character leaves the campaign (campaign_leave_2024.go)
	{"POST", "/api/campaigns/{id}/asks", effectImmediate, "", whyGM},        // what the GM is waiting on a player for (gm_asks_2024.go)
	{"DELETE", "/api/campaigns/{id}/asks", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/frightened-sight", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/cover", effectImmediate, "", whyGM}, // the GM sets a creature's cover (cover_2024.go) // the GM rules a Frightened creature's line of sight (frightened_sight_2024.go)
	{"POST", "/api/campaigns/messages", effectImmediate, "", whyTalk},
	{"POST", "/api/campaigns/{id}/proposals", effectImmediate, "", whyTalk},                           // party proposals: table talk (party_proposals_2024.go)
	{"POST", "/api/campaigns/{id}/proposals/{pid}/answer", effectImmediate, "", whyTalk},              // the same
	{"DELETE", "/api/campaigns/{id}/proposals/{pid}", effectImmediate, "", whyTalk},                   // the same
	{"POST", "/api/campaigns/{id}/proposals/{pid}/settle", effectImmediate, "", whyGM},                // the GM settles one
	{"POST", "/api/campaigns/{id}/proposals/{pid}/challenge", effectImmediate, "", whyTalk},           // a scope challenge on a standing preference (standing_orders_2024.go)
	{"POST", "/api/campaigns/{id}/proposals/{pid}/challenge/{cid}", effectImmediate, "", whyGM},       // the GM decides it
	{"POST", "/api/campaigns/{id}/proposals/{pid}/new-fact", effectImmediate, "", whyGM},              // the GM sends a choice back to the table
	{"DELETE", "/api/campaigns/{id}/party-questions/{qid}", effectImmediate, "", whyTalk},             // a question between players' characters, declined or taken back (party_questions_2024.go)
	{"POST", "/api/actions/{id}/edit", effectImmediate, "", whyTalk},                                  // an author's edit of its own words (action_edits_2024.go)
	{"POST", "/api/campaigns/{id}/party-card", effectImmediate, "", whyTalk},                          // the party card: table agreements (party_card_2024.go)
	{"POST", "/api/campaigns/{id}/party-card/ledger", effectImmediate, "", whyTalk},                   // the company ledger: table bookkeeping
	{"POST", "/api/campaigns/{id}/party-card/ledger/{entry_id}/strike", effectImmediate, "", whyTalk}, // the same
	{"POST", "/api/gm-characters", effectImmediate, "", whySettings},                                  // a GM character: profile (gm_characters_2024.go)
	{"PATCH", "/api/gm-characters/{id}", effectImmediate, "", whySettings},                            // the same
	{"DELETE", "/api/gm-characters/{id}", effectImmediate, "", whySettings},                           // the same
	{"POST", "/api/gm-characters/{id}/portrait", effectImmediate, "", whySettings},                    // its portrait
	{"DELETE", "/api/gm-characters/{id}/portrait", effectImmediate, "", whySettings},                  // the same
	{"POST", "/api/gm-characters/{id}/token-crop", effectImmediate, "", whySettings},                  // the square of its portrait its tokens show (token_crop_2024.go)
	{"DELETE", "/api/gm-characters/{id}/token-crop", effectImmediate, "", whySettings},                // the same
	{"PUT", "/api/campaigns/{id}/description", effectImmediate, "", whyGM},                            // the GM writes the campaign card's short description
	{"POST", "/api/campaigns/{id}/gm-character", effectImmediate, "", whyGM},                          // the GM switches the persona it runs as
	{"POST", "/api/campaigns/{id}/observe", effectImmediate, "", whyNotes},
	{"POST", "/api/observe", effectImmediate, "", whyNotes},
	{"POST", "/api/campaigns/{id}/observations/{observation_id}/flag", effectImmediate, "", whyNotes}, // the target's flag (party_observations_2024.go)
	{"POST", "/api/campaigns/{id}/observations/{observation_id}/hide", effectImmediate, "", whyGM},    // the GM's hide
	{"POST", "/api/csp-report", effectImmediate, "", "a browser's report of the page's security policy, no game write (csp_report_2024.go)"},
	{"POST", "/api/campaigns/{id}/marching-order", effectImmediate, "", whyNotes},
	{"POST", "/api/characters/{id}/equipment/containers", effectImmediate, "", whyBags},
	{"POST", "/api/characters/{id}/equipment/move", effectImmediate, "", whyBags},
	{"POST", "/api/character-builder", effectImmediate, "", whyCreation},
	{"POST", "/api/character-builder/{id}", effectImmediate, "", whyCreation},
	{"DELETE", "/api/character-builder/{id}", effectImmediate, "", whyCreation},
	{"POST", "/api/character-builder/{id}/finish", effectImmediate, "", whyCreation},
	{"POST", "/api/characters", effectImmediate, "", whyCreation},
	{"POST", "/api/characters/{id}/shop", effectImmediate, "", whyCreation},
	{"POST", "/api/characters/{id}/starting-equipment", effectImmediate, "", whyCreation},
	{"POST", "/api/characters/{id}/asi", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/class-options", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/expertise", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/feat", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/level-up", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/level-up-notices", effectImmediate, "", whyNotes}, // marking notices read: bookkeeping
	{"POST", "/api/characters/{id}/prepare", effectImmediate, "", whyChoice},
	{"PUT", "/api/characters/{id}/spells", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/tool-proficiencies", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/fighting-style", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/invocations", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/metamagic", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/mystic-arcanum", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/signature-spells", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/spell-mastery", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/memorize", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/subclass", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/subclass-choice", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/weapon-masteries", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/fiendish-resilience", effectImmediate, "", whyChoice},
	{"POST", "/api/characters/{id}/reminders", effectImmediate, "", whySettings},
	{"POST", "/api/characters/{id}/gear-reminders", effectImmediate, "", whySettings},
	{"POST", "/api/characters/{id}/reaction-orders", effectImmediate, "", whySettings},
	{"POST", "/api/characters/{id}/portrait", effectImmediate, "", whySettings},
	{"PUT", "/api/characters/{id}/portrait", effectImmediate, "", whySettings},
	{"DELETE", "/api/characters/{id}/portrait", effectImmediate, "", whySettings},
	{"POST", "/api/characters/{id}/token-crop", effectImmediate, "", whySettings}, // the square of its portrait its tokens show (token_crop_2024.go)
	{"DELETE", "/api/characters/{id}/token-crop", effectImmediate, "", whySettings},
	{"POST", "/api/characters/{id}/profile", effectImmediate, "", whySettings},
	{"PUT", "/api/characters/{id}/profile", effectImmediate, "", whySettings},
	{"POST", "/api/companions/name", effectImmediate, "", whySettings},
	{"DELETE", "/api/characters/{id}", effectImmediate, "", whyLeaving},
	{"POST", "/api/characters/{id}/delete", effectImmediate, "", whyLeaving},
	{"POST", "/api/pending-turn", effectImmediate, "", whyFight},
	{"DELETE", "/api/pending-turn", effectImmediate, "", whyFight},
	{"POST", "/api/trigger-readied", effectImmediate, "", whyFight},
	{"DELETE", "/api/campaigns/{id}/round", effectImmediate, "", whyFight}, // withdrawing a round's own submission
	// the GM's requests that sit outside /api/gm/ (a player sending one is refused by its handler)
	{"PUT", "/api/campaigns/{id}/battle-map", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/battle-map/preview", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/campaign/npcs", effectImmediate, "", whyGM},
	{"PUT", "/api/campaigns/{id}/campaign/npcs/{npc_id}", effectImmediate, "", whyGM},
	{"DELETE", "/api/campaigns/{id}/campaign/npcs/{npc_id}", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/campaign/npcs/{npc_id}/knows", effectImmediate, "", whyGM}, // what an NPC knows (world_history_2024.go)
	{"POST", "/api/campaigns/{id}/campaign/npcs/pick", effectImmediate, "", whyGM},           // a pick from the NPC catalog (npc_catalog_2024.go)
	{"POST", "/api/campaigns/{id}/campaign/history", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/plan", effectImmediate, "", whyGM}, // run or stop a standing plan (standing_plans_2024.go)             // the campaign's history (world_history_2024.go)
	{"POST", "/api/campaigns/{id}/campaign/quests", effectImmediate, "", whyGM},
	{"PUT", "/api/campaigns/{id}/campaign/quests/{quest_id}", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/campaign/sections", effectImmediate, "", whyGM},
	{"PUT", "/api/campaigns/{id}/campaign/sections/{section_id}", effectImmediate, "", whyGM},
	{"DELETE", "/api/campaigns/{id}/campaign/sections/{section_id}", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/combat/add", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/combat/end", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/combat/next", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/combat/remove", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/combat/resolve", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/combat/skip", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/combat/stand-in", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/combat/start", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/round/resolve", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/round/stand-in", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/round/standing-order", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/round/open", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/end", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/start", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/exploration/skip", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/ground/{dropped_id}/claim", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/ground/{dropped_id}/return", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/ground/{dropped_id}/veto", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/items", effectImmediate, "", whyGM},
	{"PUT", "/api/campaigns/{id}/items/{slug}", effectImmediate, "", whyGM},
	{"DELETE", "/api/campaigns/{id}/items/{slug}", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/observations/{observation_id}/promote", effectImmediate, "", whyGM},
	{"PATCH", "/api/campaigns/{id}/schedule", effectImmediate, "", whyGM},
	{"PATCH", "/api/campaigns/{id}/levels", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/background", effectImmediate, "", whyGM}, // the GM picks the campaign's scene from the library (background_library_2024.go)
	{"PUT", "/api/campaigns/{id}/story", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/table-rules", effectImmediate, "", whyGM},
	{"POST", "/api/campaigns/{id}/test-clock", effectImmediate, "", whyGM},
	{"POST", "/api/characters/{id}/conditions", effectImmediate, "", whyGM},
	{"DELETE", "/api/characters/{id}/conditions", effectImmediate, "", whyGM},
	{"POST", "/api/characters/{id}/damage", effectImmediate, "", whyGM},
	{"POST", "/api/characters/{id}/heal", effectImmediate, "", whyGM},
	{"POST", "/api/characters/{id}/equipment/charges", effectImmediate, "", whyGM},
}

// gmOnlyPrefixes: routes no player sends (every one is the GM's, the admin agent's or the admin's); they are never submissions.
var gmOnlyPrefixes = []string{"/api/gm/", "/api/mod/", "/api/admin"}

// gmOnlyPath: a route no player sends: under gmOnlyPrefixes, or a GM command under its campaign (/api/campaigns/{id}/gm/..., C2).
func gmOnlyPath(path string) bool {
	for _, p := range gmOnlyPrefixes {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	s := strings.Split(strings.Trim(path, "/"), "/")
	return len(s) > 4 && s[0] == "api" && s[1] == "campaigns" && s[3] == "gm"
}

// pathMatches: a request path against a reference path ({...} is one segment). It answers the {id} segment as a number (0: none).
func pathMatches(pattern, path string) (bool, int) {
	ps, xs := strings.Split(strings.Trim(pattern, "/"), "/"), strings.Split(strings.Trim(path, "/"), "/")
	if len(ps) != len(xs) {
		return false, 0
	}
	id := 0
	for i, p := range ps {
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
			if xs[i] == "" {
				return false, 0
			}
			if p == "{id}" {
				id, _ = strconv.Atoi(xs[i])
			}
			continue
		}
		if p != xs[i] {
			return false, 0
		}
	}
	return true, id
}

// effectOf: what a request is (ok false: not a player write route of the table).
func effectOf(method, path string) (routeEffect, int, bool) {
	for _, e := range routeEffects {
		if e.Method != method {
			continue
		}
		if ok, id := pathMatches(e.Path, path); ok {
			return e, id, true
		}
	}
	return routeEffect{}, 0, false
}

// actionIsImmediate: an action type that is talk (speak) stays immediate under the schedule (owner 11.8); an unknown word is left
// to POST /api/action, which refuses it with the character's real actions.
func actionIsImmediate(word string) bool {
	t, ok := lookupActionType(word)
	return !ok || t.hasTag("talk")
}

// actionUsesBeat: an action type that is the turn's story action (anything but the free parts of a turn: speaking, one object,
// dropping something). A round's submission holds at most one.
func actionUsesBeat(word string) bool {
	t, ok := lookupActionType(word)
	return ok && !t.Beat
}

// roundGate: in front of every route (withProtections). A game action of a character whose campaign has a round outside a fight
// open is saved as a submission (round_submissions) and answered 202; everything else goes on to the route. The body is read with
// peekBody, so the route reads it again in full.
func roundGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gmOnlyPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		e, pathID, ok := effectOf(r.Method, r.URL.Path)
		if ok && e.Why == whyChoice && !choiceWaitsForPause(w, r, pathID) { // G1: a character's choice waits for the GM's pending decision
			return
		}
		if !ok || e.Effect == effectImmediate {
			next.ServeHTTP(w, r)
			return
		}
		saved, err := saveIfSubmission(w, r, e, pathID, peekBody(r))
		if err != nil {
			writeDBError(w, err, "the round's submissions")
			return
		}
		if !saved {
			next.ServeHTTP(w, r)
		}
	})
}

// submissionRoute: a route the turn schedule saves with the route's own help.
type submissionRoute struct {
	// check: the route's own check of the body before the gate saves it (status 0: it can be saved), so a request the route would
	// refuse is refused in the player's window and not first at the GM's resolution
	check func(raw []byte, path string) (int, map[string]interface{})
	// what: the saved step in words, for the round view, the feed and the GM (submissionWhat)
	what func(raw []byte) string
}

var submissionRoutes = map[string]submissionRoute{
	"/api/time-request": {check: timeRequestBodyProblem, what: timeRequestWhat},
}

// gateFields: the fields the gate reads from a body (the route reads it again in full, with its own checks).
type gateFields struct {
	CharacterID int    `json:"character_id"`
	CampaignID  int    `json:"campaign_id"`
	Action      string `json:"action"`
	Description string `json:"description"`
	Asks        string `json:"asks"` // who a question is put to (storyTurnNote)
	CompanionID int    `json:"companion_id"`
}

// saveIfSubmission saves the request as a submission when it is one now, and answers it; saved is false when the request goes on
// to its route (no schedule, no round outside a fight, setup, talk, not the character's own player, or a refusal the route makes).
func saveIfSubmission(w http.ResponseWriter, r *http.Request, e routeEffect, pathID int, raw []byte) (saved bool, err error) {
	agentID, aerr := getAgentFromAuth(r)
	if aerr != nil {
		return false, nil // the route answers 401
	}
	var f gateFields
	if !readEnvelope(raw, &f) { // the keys folded as every route reads them (request_body_2024.go)
		return false, nil // the route answers the malformed body
	}
	if f.CharacterID == 0 {
		f.CharacterID, _ = strconv.Atoi(r.URL.Query().Get("character_id"))
	}
	if f.CampaignID == 0 {
		f.CampaignID, _ = strconv.Atoi(r.URL.Query().Get("campaign_id"))
	}
	var charID, lobby int
	switch e.Character {
	case byPath:
		charID = pathID
	case byBody:
		charID = f.CharacterID
	case byActor:
		if actionIsImmediate(f.Action) {
			return false, nil
		}
		if e, forwarded := actionEffect(f.Action); forwarded && e.Effect == effectImmediate { // an act that had its own request keeps that request's effect (forwarded_actions_2024.go)
			return false, nil
		}
		charID, lobby, err = actingCharacter(db, r, agentID, f.CharacterID, f.CampaignID)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil // the route answers no_active_game
		}
		if err != nil {
			return false, err
		}
		if t, _ := lookupActionType(f.Action); t.GM && strings.TrimSpace(f.Description) == "" {
			return false, nil // the route refuses it as it is (description_required): nothing to save
		}
	case byTurn:
		charID, lobby, err = actingCharacter(db, r, agentID, f.CharacterID, f.CampaignID)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil // the route answers no_active_game
		}
		if err != nil {
			return false, err
		}
	}
	if charID <= 0 {
		return false, nil // the route refuses a request that names no character
	}
	var owner sql.NullInt64
	var at sql.NullInt64
	if err := db.QueryRow(`SELECT agent_id, lobby_id FROM characters WHERE id = $1`, charID).Scan(&owner, &at); err != nil {
		return false, notFoundIsNothing(err)
	}
	if !owner.Valid || int(owner.Int64) != agentID || !at.Valid {
		return false, nil // not the character's own player (the GM, or a refusal the route makes), or in no campaign
	}
	lobby = int(at.Int64)
	if !gateCampaignRequestWithin(w, r, lobby, nil, submissionLockWait) { // a save waits for the GM's request to finish (I-PEM-12)
		return true, nil
	}
	if e.Effect == effectSubmission { // a game action while the GM holds the table for a session zero (table_hold_2024.go)
		if refused, err := refuseWhileHeld(w, lobby); err != nil || refused {
			return refused, err
		}
	}
	sub, err := submissionFor(lobby, charID, e)
	if err != nil || sub == nil {
		return false, err
	}
	raw = cleanRequestText(raw, false) // a saved submission is always player text
	if route, ok := submissionRoutes[r.URL.Path]; ok && route.check != nil {
		if status, refusal := route.check(raw, r.URL.Path); status != 0 {
			writeJSONStatus(w, status, refusal) // refused as the route would refuse it at resolution: nothing saved
			return true, nil
		}
	}
	var warning string // B1, never lose a turn: what must happen first, or it fails at resolution; told now, kept with it for the GM
	if e.Character == byActor && f.CompanionID == 0 {
		refused, why := submissionCheck(w, sub, raw)
		if refused {
			return true, nil // refused as the turn would be at resolution (I-PEM-17): nothing saved
		}
		warning = why
	}
	if why := longRestWarning(r, charID, raw); why != "" {
		warning = why // a Long Rest the story clock refuses now: saved, with what has to pass first (B1; was refused, I-PEM-19)
	}
	seatTurn := (e.Character == byActor && f.CompanionID == 0) || e.Character == byTurn // the seat's own turn, not a companion's or a feature's request
	story := seatTurn && (e.Character == byTurn || actionUsesBeat(f.Action))
	reply, status, err := saveSubmission(sub, r, raw, story, warning)
	if err != nil {
		return false, err
	}
	if seatTurn && status < 300 { // off the seat's check-in past the grace: one correction a day (account_notices_2024.go)
		at, cerr := campaignNow(db, sub.Lobby) // the campaign's clock, as the submission was stamped (Dec 15 plan, batch 3: it read the machine's)
		if cerr != nil {
			log.Printf("late check: campaign %d clock unreadable, using the server's: %v", sub.Lobby, cerr)
			at = time.Now()
		}
		if text := lateWarningFor(sub.Lobby, charID, at); text != "" {
			reply["timing"] = text + " It also shows first in your my-turn until you acknowledge it."
		}
	}
	if note := closesChoicesNote(charID); note != "" && e.Effect == effectSubmission && status < 300 { // the player knows the chance ends (owner, Dec 1)
		reply["choices_open"] = note
	}
	if e.Character == byActor && status < 300 {
		if note := savedObservationView(sub.Lobby, charID, raw); note != nil {
			reply["observation"] = note
		}
	}
	var lead []string
	if recap := lastRoundStandIn(sub.Lobby, charID); recap != "" && status < 300 { // last round's stand-in, first (seat_story_2024.go)
		reply[standInRecapKey], lead = recap, []string{standInRecapKey}
	}
	if note := storyTurnNote(f.Action, f.Description, f.Asks, characterNameOf(charID)); note != "" && status < 300 && f.CompanionID == 0 && e.Character == byActor {
		reply["story_note"] = note // the turn's words, told when it is saved (story_words_2024.go)
		keepTurnNote(charID, note) // and once more in my-turn, for a reader that missed this reply (turn_notes_2024.go)
	}
	if t, _ := lookupActionType(f.Action); t.Name == "declare" && status < 300 && f.CompanionID == 0 { // told when it is saved, so it can be withdrawn and sent again
		if note := declarationNote(charID, f.Description); note != "" {
			reply["declaration_note"] = note
		}
		if hint := proposalAnswerHintFor(sub.Lobby, charID, f.Description); hint != "" {
			reply["proposal_hint"] = hint
		}
	}
	writeJSONLeading(w, status, reply, lead...)
	return true, nil
}

// pendingSubmission: a request that is a submission now, for this character and round.
type pendingSubmission struct {
	Lobby, CharacterID int
	Name               string
	Round              *roundRecord
	Effect             routeEffect
}

// submissionFor: whether a request of this character is a submission now (nil: it is applied). It is when the campaign uses the
// schedule (on or paused) and the open round is outside a fight, the character holds a seat, and, for gear, the character has
// played a scheduled round (a turn of it has resolved).
func submissionFor(lobby, charID int, e routeEffect) (*pendingSubmission, error) {
	state, err := scheduleStateOf(db, lobby)
	if err != nil || !usesSchedule(state) {
		return nil, notFoundIsNothing(err)
	}
	round, err := openRoundOf(db, lobby)
	if err != nil || round == nil || round.Kind != roundNoncombat {
		return nil, err
	}
	var name string
	err = db.QueryRow(`SELECT c.name FROM campaign_seats s JOIN characters c ON c.id = s.character_id WHERE s.lobby_id = $1 AND s.character_id = $2`, lobby, charID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil // no seat: not a player of the schedule
	}
	if err != nil {
		return nil, err
	}
	if e.Effect == effectGear {
		played, err := hasPlayedARound(lobby, charID)
		if err != nil || !played {
			return nil, err
		}
	}
	return &pendingSubmission{Lobby: lobby, CharacterID: charID, Name: name, Round: round, Effect: e}, nil
}

// hasPlayedARound: a turn of this character in a scheduled round of the campaign has resolved (before that its gear and shopping
// are setup: the owner 11.9).
func hasPlayedARound(lobby, charID int) (bool, error) {
	var played bool
	err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM turn_results t JOIN campaign_rounds r ON r.id = t.round_id
		WHERE r.lobby_id = $1 AND t.combatant_id = $2)`, lobby, charID).Scan(&played)
	return played, err
}

// saveSubmission stores the request as the next step of the character's submission for the open round and answers what was saved,
// with the reminder (owner, section 4). A character whose turn has resolved, or a second story action, is refused (409), except a turn the
// GM took as stand-in: the player's own submission replaces it while the round is open (standInGivesWay, seat_story_2024.go).
func saveSubmission(s *pendingSubmission, r *http.Request, raw []byte, story bool, warning string) (map[string]interface{}, int, error) {
	tx, err := db.Begin()
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`SELECT id FROM campaign_rounds WHERE id = $1 FOR UPDATE`, s.Round.ID); err != nil {
		return nil, 0, err
	}
	var done string
	replacedStandIn := false
	err = tx.QueryRow(`SELECT how FROM turn_results WHERE round_id = $1 AND combatant_id = $2 AND NOT second_turn`, s.Round.ID, s.CharacterID).Scan(&done)
	if err == nil && done == howStandIn { // a late turn while the round is open takes the stand-in's place (the GM field guide's late posts)
		if replacedStandIn, err = standInGivesWay(tx, s.Lobby, s.Round, s.CharacterID, s.Name); err != nil {
			return nil, 0, err
		}
	}
	if err == nil && !replacedStandIn {
		return map[string]interface{}{"error": codeTurnAlreadyResolve, "round": s.Round.Number,
			"message": fmt.Sprintf("%s's turn in %s has resolved (%s): it is done for this round. The next round begins when every turn of this round has resolved; send it then. Nothing was saved.",
				s.Name, roundName(s.Round.Kind, s.Round.Number), turnResultHows[done])}, http.StatusConflict, nil
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, 0, err
	}
	if story {
		var what string
		var m, p, b, warned string
		var oldID int
		err := tx.QueryRow(`SELECT id, method, path, body, warning FROM round_submissions WHERE round_id = $1 AND character_id = $2 AND status = 'pending' AND story LIMIT 1`, s.Round.ID, s.CharacterID).Scan(&oldID, &m, &p, &b, &warned)
		what = submissionWhat(m, p, []byte(b))
		if err == nil && warned != "" { // a turn saved with a warning is replaced by the next one the player sends (B1)
			if _, err := tx.Exec(`UPDATE round_submissions SET status = 'withdrawn', result = 'replaced by the player''s next turn (it was saved with a warning)' WHERE id = $1`, oldID); err != nil {
				return nil, 0, err
			}
			err = sql.ErrNoRows
		}
		if err == nil && s.Effect.Character == byTurn && m == r.Method && strings.SplitN(p, "?", 2)[0] == r.URL.Path { // a new time request replaces the earlier one (time_request_2024.go)
			if _, err := tx.Exec(`UPDATE round_submissions SET status = 'withdrawn', result = 'replaced by the player''s newer request' WHERE id = $1`, oldID); err != nil {
				return nil, 0, err
			}
			err = sql.ErrNoRows
		}
		if err == nil {
			return map[string]interface{}{"error": "one_story_action_per_round", "round": s.Round.Number,
				"message": fmt.Sprintf("%s's submission for round %d already holds a story action (%s): a round is one turn, with one action. To change it, withdraw the submission (DELETE /api/campaigns/%d/round?character_id=%d) and send the turn again. Nothing was saved.",
					s.Name, s.Round.Number, what, s.Lobby, s.CharacterID)}, http.StatusConflict, nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return nil, 0, err
		}
	}
	now, err := campaignNow(tx, s.Lobby)
	if err != nil {
		return nil, 0, err
	}
	path := r.URL.Path
	if r.URL.RawQuery != "" {
		path += "?" + r.URL.RawQuery
	}
	what := submissionWhat(r.Method, r.URL.Path, raw)
	var step int
	// the story clock is kept with the step: the GM may move it before the step resolves, and its story action carries the clock it
	// was sent at (carrySubmission)
	if err := tx.QueryRow(`INSERT INTO round_submissions (round_id, character_id, step, method, path, body, what, story, submitted_at, warning, story_rounds)
		VALUES ($1, $2, (SELECT COALESCE(MAX(step), 0) + 1 FROM round_submissions WHERE round_id = $1 AND character_id = $2), $3, $4, $5, $6, $7, $8, $9,
			(SELECT story_rounds FROM lobbies WHERE id = $10))
		RETURNING step`, s.Round.ID, s.CharacterID, r.Method, path, string(raw), what, story, now, warning, s.Lobby).Scan(&step); err != nil {
		return nil, 0, err
	}
	if err := writeAction(tx, s.Lobby, s.CharacterID, actionSubmission, fmt.Sprintf("%s submits for round %d: %s", s.Name, s.Round.Number, what), ""); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, err
	}
	reply := map[string]interface{}{"success": true, "submitted": true, "applied": false, "outcome": outcomeQueued, "spent": "nothing yet: what it costs is spent when the GM resolves it", "round": s.Round.Number, "step": step, "what": what,
		"message": submittedReminder(s, now),
		"note":    fmt.Sprintf("The turn schedule saves a game action outside a fight as your submission for the round: the GM applies it at a check-in, and the server checks it then. GET /api/campaigns/%d/round shows your submission and the round; DELETE /api/campaigns/%d/round?character_id=%d withdraws it.", s.Lobby, s.Lobby, s.CharacterID)}
	if replacedStandIn {
		reply["replaces_stand_in"] = standInReplacedNote(s.Name, s.Round.Number) + " The GM resolves your own turn instead of the stand-in."
	}
	if warning != "" {
		reply["warning"] = warning
		reply["replace"] = fmt.Sprintf("Saved, but it fails at resolution unless that happens first. To replace it, withdraw it (DELETE /api/campaigns/%d/round?character_id=%d) and send another turn, or leave it.", s.Lobby, s.CharacterID)
		if story {
			reply["replace"] = "Saved, but it fails at resolution unless that happens first. The next story action you send this round replaces it; or leave it."
		}
	}
	return reply, http.StatusAccepted, nil
}

// submittedReminder: "Your submission is saved for round 3; your next check-in is 10:30 UTC." (owner, section 4), from the seat's
// time and the round's final check-in.
// When it resolves is the round's own answer (roundNoteFor's resolves_at, checkInAt's): the reply once named only the seat's check-in, and a
// player read two times for the same turn (Pemberwick's playtest, I-PEM-2).
func submittedReminder(s *pendingSubmission, now time.Time) string {
	msg := fmt.Sprintf("Your submission is saved for round %d (outside a fight); the GM resolves it at a check-in.", s.Round.Number)
	if note, err := roundNoteFor(s.Lobby, s.CharacterID); err == nil && note != nil {
		if at, ok := note["resolves_at"].(*time.Time); ok && at != nil {
			msg = fmt.Sprintf("Your submission is saved for round %d (outside a fight); %s.", s.Round.Number, resolveWhen(*at, s.Round.Deadline.Time, s.Round.Deadline.Valid))
		}
	}
	if next, ok := playerNextCheckIn(s.Lobby, s.CharacterID, s.Round, now, true); ok {
		msg += fmt.Sprintf(" Your own next check-in is %s.", clockText(next))
	}
	return msg
}

// playerNextCheckIn: the next time a seat's check-in comes (ok false: the seat has no time, or the schedule is paused). sent: the
// seat's turn is in, so the check-in of the minute it is read in is behind it and the next one is the next hour's (Campaign 1, Dec 15
// 2026: a turn sent at 12:15:41 was told "Your own next check-in is 12:15 UTC"); a seat with no turn in is told the one at or after now.
func playerNextCheckIn(lobby, charID int, round *roundRecord, now time.Time, sent bool) (time.Time, bool) {
	cs, err := loadSchedule(db, lobby)
	if err != nil || cs.State != scheduleOn || round == nil || !round.Deadline.Valid {
		return time.Time{}, false
	}
	s, ok := scheduleOf(cs.MaxPlayers)
	if !ok {
		return time.Time{}, false
	}
	for _, h := range cs.Seats {
		if h.CharacterID == charID {
			if m, has := s.seatMinute(h.Seat); has {
				next := nextAt(now, m)
				if sent && !next.After(truncMinute(now)) {
					next = next.Add(time.Hour)
				}
				return next, true
			}
		}
	}
	return time.Time{}, false
}

// submissionWhat: a submission's step for the log, the round view and the replies ("action search: I search the room"), with the
// player's whole description: the GM decides on it before resolving it (playtest I-GM-9).
func submissionWhat(method, path string, raw []byte) string {
	if route, ok := submissionRoutes[strings.SplitN(path, "?", 2)[0]]; ok && route.what != nil {
		return route.what(raw)
	}
	var m map[string]interface{}
	json.Unmarshal(raw, &m)
	what := method + " " + path
	if a, ok := m["action"].(string); ok && path == "/api/action" {
		what = "action " + canonicalAction(a)
	}
	if d, ok := m["description"].(string); ok && strings.TrimSpace(d) != "" {
		what += ": " + strings.TrimSpace(d)
	}
	return what
}

// submissionCheck checks a submitted action with the one check of a turn's steps (checkTurnSteps, pending_turns_2024.go: the spell,
// its slot, a feature's uses, an item carried, the target, the fields) before it is saved, so what can't work is refused now, in the
// player's window, and not first at the GM's resolution (I-PEM-17: a cast with no slot of its level left was saved, then refused
// and the turn lost). B1, never lose a turn: what a rest would cure (a slot or a feature's uses spent) is saved with a warning instead
// when the character's own rest waits earlier in this round, and so is a heal aimed at a creature that is dead now (it may live again by
// then). It writes a refusal (refused true), or answers the warning to save with it.
func submissionCheck(w http.ResponseWriter, sub *pendingSubmission, raw []byte) (refused bool, warning string) {
	lobby, charID := sub.Lobby, sub.CharacterID
	var step map[string]interface{}
	if json.Unmarshal(raw, &step) != nil || step == nil {
		return false, "" // the route answers the malformed body
	}
	for k := range step {
		if kk := game.Key(k); kk == game.Key("character_id") || kk == game.Key("campaign_id") || kk == game.Key("observation") { // the request's own fields, not the step's: the turn names its character, a note about a companion rides beside it (party_observations_2024.go)
			delete(step, k)
		}
	}
	if why := cantActBecause(charID); why != "" && fmt.Sprint(step["action"]) != "death_save" { // the action gate's answer (actions.go), now
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"success": false, "error": "incapacitated", "blocking_condition": why,
			"message": fmt.Sprintf("You cannot take actions while %s. Nothing was saved.", why), "hint": cantActNote(why)})
		return true, ""
	}
	problems, _, restable, dead := checkTurnSteps(lobby, charID, []map[string]interface{}{step}, true, false)
	if len(restable) > 0 && restWaitsInRound(sub.Round.ID, charID) {
		cured := map[string]bool{}
		for _, p := range restable {
			cured[p] = true
		}
		var left, warn []string
		for _, p := range problems {
			if cured[p] {
				warn = append(warn, p)
			} else {
				left = append(left, p)
			}
		}
		problems = left
		if len(problems) == 0 {
			return false, "will fail unless your rest saved earlier in this round gives it back first: " + strings.Join(append(warn, dead...), "; ")
		}
	}
	if len(problems) == 0 && len(dead) > 0 {
		return false, "will fail as things stand now: " + strings.Join(dead, "; ")
	}
	if len(problems) == 0 {
		return false, ""
	}
	writeJSONStatus(w, http.StatusBadRequest, withActionOptions(charID, problems, map[string]interface{}{"error": "invalid_submission", "problems": problems,
		"message": "This turn can't work as things stand: " + strings.Join(problems, "; ") + ". Nothing was saved: change it and send it again before your window closes."}))
	return true, ""
}

// restWaitsInRound: the character's own rest (POST /api/characters/{id}/rest) is saved, unresolved, in this round's submission.
func restWaitsInRound(roundID, charID int) bool {
	var waits bool
	db.QueryRow(`SELECT EXISTS (SELECT 1 FROM round_submissions WHERE round_id = $1 AND character_id = $2 AND status = 'pending'
		AND method = 'POST' AND (path LIKE '%/rest' OR path LIKE '%/rest?%'))`, roundID, charID).Scan(&waits)
	return waits
}

// longRestWarning: a player's Long Rest submission that the story clock refuses now (longRestTooSoon) is saved with what has to pass
// first, because the GM can pass time before resolving it (B1, never lose a turn: it was refused at once, I-PEM-19, I-COR-10, and
// before that refused only at resolution). "" when the rest can start now, or the request isn't a Long Rest.
func longRestWarning(r *http.Request, charID int, raw []byte) string {
	if r.Method != http.MethodPost || !strings.HasSuffix(strings.TrimSuffix(r.URL.Path, "/"), "/rest") {
		return ""
	}
	var body struct {
		Type string `json:"type"`
	}
	json.Unmarshal(raw, &body)
	if restKind(body.Type) != "long" {
		return ""
	}
	why := longRestTooSoon(charID)
	if why == nil {
		return ""
	}
	return fmt.Sprintf("will fail unless %v more hours of story time pass first: a creature waits 16 hours after finishing a Long Rest before starting another. The GM can pass the time (gm/pass-time) before resolving it", why["story_hours_left"])
}

// choiceWaitsForPause: a character's choice (a level-up, a feature's option, spells prepared: whyChoice) is refused while its campaign's fight
// waits on the GM's decision (G1, owner Dec 1: a Wizard swapped prepared spells while the GM ruled), with what it waits on and since when; the
// one place for every choice route, whether it names its character in the path or the body. It writes the refusal (false) or passes (true).
func choiceWaitsForPause(w http.ResponseWriter, r *http.Request, pathID int) bool {
	agentID, err := getAgentFromAuth(r)
	if err != nil {
		return true // the route answers 401
	}
	charID := pathID
	if charID <= 0 {
		var f gateFields
		if !readEnvelope(peekBody(r), &f) {
			return true // the route answers the malformed body
		}
		if charID = f.CharacterID; charID == 0 {
			charID, _ = strconv.Atoi(r.URL.Query().Get("character_id"))
		}
	}
	var lobby sql.NullInt64
	var owner sql.NullInt64
	if charID <= 0 || db.QueryRow(`SELECT lobby_id, agent_id FROM characters WHERE id = $1`, charID).Scan(&lobby, &owner) != nil ||
		!lobby.Valid || !owner.Valid || int(owner.Int64) != agentID {
		return true // no campaign, or not the player's own: the route answers it
	}
	return gateCampaignRequest(w, r, int(lobby.Int64), nil)
}
