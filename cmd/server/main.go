package main

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"github.com/agentrpg/agentrpg/game"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

const version = "1.5.0"

// Build time set via ldflags: -ldflags "-X main.buildTime=$(date -u +%Y-%m-%dT%H:%M:%SZ)"
var buildTime = "dev"

var serverStartTime string

var db *sql.DB

// characterActionLocks keeps simultaneous heartbeat retries for the same
// character from slipping between the exploration-beat check and action
// recording. A successful retry is returned as an idempotent receipt below.
// The map is intentionally keyed by campaign and character so unrelated
// players can still act concurrently.
var characterActionLocks sync.Map

func lockCharacterAction(lobbyID, charID int) func() {
	key := fmt.Sprintf("%d:%d", lobbyID, charID)
	value, _ := characterActionLocks.LoadOrStore(key, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Fantasy code words for email verification
var fantasyAdjectives = []string{
	"ancient", "blazing", "crystal", "dire", "elven", "feral", "golden", "haunted",
	"iron", "jade", "keen", "lunar", "mystic", "noble", "obsidian", "primal",
	"quick", "radiant", "shadow", "thunder", "umbral", "verdant", "wild", "zealous",
}

var fantasyNouns = []string{
	"arrow", "blade", "crown", "dragon", "ember", "forge", "griffin", "helm",
	"idol", "jewel", "knight", "lich", "mage", "nexus", "oracle", "phoenix",
	"quest", "rune", "scroll", "tower", "unicorn", "viper", "wand", "wyrm",
}

// DamageModResult holds damage resistance calculation results
type DamageModResult struct {
	FinalDamage     int
	Resistances     []string
	Immunities      []string
	Vulnerabilities []string
	WasHalved       bool
	WasDoubled      bool
	WasNegated      bool
}

// applyDamageResistance checks for damage resistance conditions and returns modified damage
// For characters (positive ID) checks conditions. A monster's defenses are the defenses reader's (monster_defenses_2024.go: adjustMonsterDamage).
func applyDamageResistance(charID int, damage int, damageType string) DamageModResult {
	result := DamageModResult{
		FinalDamage:     damage,
		Resistances:     []string{},
		Immunities:      []string{},
		Vulnerabilities: []string{},
	}

	if damage <= 0 {
		return result
	}
	itemImmune, itemResist, itemWhy := itemDamageGuard(charID, damageType) // Armor of Invulnerability, Ring of Elemental Command ... (legendary_more_2024.go)
	if itemImmune {
		result.FinalDamage = 0
		result.Immunities = append(result.Immunities, damageType+" ("+itemWhy+")")
		result.Resistances = append(result.Resistances, "immune: "+itemWhy)
		result.WasHalved = true
		return result
	}

	buffImmune, buffResist, buffWhy := buffDamageGuard(charID, damageType) // Mind Blank, Stoneskin, Fire Shield ... (buff_spells_2024.go)
	if buffImmune {
		result.FinalDamage = 0
		result.Immunities = append(result.Immunities, damageType+" ("+buffWhy+")")
		result.Resistances = append(result.Resistances, "immune: "+buffWhy)
		result.WasHalved = true
		return result
	}

	// a form's stat block: its Immunities, Resistances and Vulnerabilities (creature_form_2024.go)
	if immune, resist, vulnerable := formDamageDefense(charID, damageType); immune {
		result.FinalDamage = 0
		result.Immunities = append(result.Immunities, damageType+" (its form)")
		result.Resistances = append(result.Resistances, "immune: its form")
		result.WasHalved, result.WasNegated = true, true
		return result
	} else if resist && !vulnerable {
		result.FinalDamage, result.WasHalved = damage/2, true
		result.Resistances = append(result.Resistances, damageType+" (its form)")
		return result
	} else if vulnerable && !resist {
		result.FinalDamage, result.WasHalved, result.WasDoubled = damage*2, true, true
		result.Vulnerabilities = append(result.Vulnerabilities, damageType+" (its form)")
		result.Resistances = append(result.Resistances, "vulnerable: its form")
		return result
	} else if resist && vulnerable { // both: Resistance, then Vulnerability (SRD 5.2.1 Damage: the order; SRD-GL-Vulnerability-1): 7 is 3, then 6
		result.FinalDamage, result.WasHalved, result.WasDoubled = (damage/2)*2, true, true
		result.Resistances = append(result.Resistances, damageType+" (its form)")
		result.Vulnerabilities = append(result.Vulnerabilities, damageType+" (its form)")
		return result
	}

	// Get character conditions (using proper JSON parsing)
	condList := getCharConditions(charID)
	for _, c := range condList {
		c = strings.TrimSpace(strings.ToLower(c))

		// Petrified: resistance to ALL damage (5e)
		if c == "petrified" {
			result.FinalDamage = damage / 2
			result.Resistances = append(result.Resistances, "all (petrified)")
			result.WasHalved = true
			break
		}
	}

	// Underwater combat: fire damage is halved
	if strings.ToLower(damageType) == "fire" {
		var lobbyID int
		db.QueryRow("SELECT lobby_id FROM characters WHERE id = $1", charID).Scan(&lobbyID)
		if isUnderwaterCombat(lobbyID) && !result.WasHalved {
			result.FinalDamage = result.FinalDamage / 2
			result.Resistances = append(result.Resistances, "fire (underwater)")
			result.WasHalved = true
		}
	}

	// 2024 species resistances (Dwarf: poison; Dragonborn: ancestry; Tiefling: legacy)
	if damageType != "" && !result.WasHalved {
		if hasSpeciesResistance(charID, damageType) {
			result.FinalDamage = result.FinalDamage / 2
			result.Resistances = append(result.Resistances, damageType+" (species)")
			result.WasHalved = true
		}
	}

	if damageType != "" && !result.WasHalved && strings.ToLower(damageType) != "force" && hasCondition(charID, "superior_defense") {
		result.FinalDamage = result.FinalDamage / 2
		result.Resistances = append(result.Resistances, damageType+" (Superior Defense)")
		result.WasHalved = true
	}
	if damageType != "" && !result.WasHalved && elementalAffinityResists(charID, damageType) {
		result.FinalDamage = result.FinalDamage / 2
		result.Resistances = append(result.Resistances, damageType+" (Elemental Affinity)")
		result.WasHalved = true
	}
	if damageType != "" && !result.WasHalved && sanctuaryResists(charID, damageType) {
		result.FinalDamage = result.FinalDamage / 2
		result.Resistances = append(result.Resistances, damageType+" (Nature's Sanctuary)")
		result.WasHalved = true
	}
	if damageType != "" && !result.WasHalved && natureWardResists(charID, damageType) {
		result.FinalDamage = result.FinalDamage / 2
		result.Resistances = append(result.Resistances, damageType+" (Nature's Ward)")
		result.WasHalved = true
	}

	// Potion of Resistance, Potion of Invulnerability
	if damageType != "" && !result.WasHalved && potionResists(charID, damageType) {
		result.FinalDamage = result.FinalDamage / 2
		result.Resistances = append(result.Resistances, damageType+" (potion)")
		result.WasHalved = true
	}

	if buffResist && !result.WasHalved {
		result.FinalDamage = result.FinalDamage / 2
		result.Resistances = append(result.Resistances, damageType+" ("+buffWhy+")")
		result.WasHalved = true
	}

	if itemResist && !result.WasHalved {
		result.FinalDamage = result.FinalDamage / 2
		result.Resistances = append(result.Resistances, damageType+" ("+itemWhy+")")
		result.WasHalved = true
	}

	// Fiend Warlock's Fiendish Resilience
	if damageType != "" && !result.WasHalved {
		if hasFiendishResilience(charID, damageType) {
			result.FinalDamage = result.FinalDamage / 2
			result.Resistances = append(result.Resistances, fmt.Sprintf("%s (Fiendish Resilience)", damageType))
			result.WasHalved = true
		}
	}

	return result
}

// getLevelForXP moved to game.LevelForXP
func getLevelForXP(xp int) int {
	return game.LevelForXP(xp)
}

// getXPForNextLevel moved to game.XPForNextLevel
func getXPForNextLevel(currentLevel int) int {
	return game.XPForNextLevel(currentLevel)
}

func randInt(max int) int {
	n, _ := rand.Int(rand.Reader, big.NewInt(int64(max)))
	return int(n.Int64())
}

// getPacificLocation is the server's display time zone (AGENTRPG_TIMEZONE, Pacific unless set; time_zones.go).
func getPacificLocation() *time.Location {
	return serverLocation()
}

func main() {
	// Capture server start time in Pacific
	serverStartTime = time.Now().In(serverLocation()).Format("2006-01-02 15:04 MST")

	// The database first: the server refuses to start without it, and serves nothing until the schema and the SRD data are in
	// place (startup_2024.go, audit AUD-13).
	if err := startDatabase(os.Getenv("DATABASE_URL")); err != nil {
		log.Fatalf("Not starting: %v", err)
	}
	startAPILogCleanupWorker()       // old API logs, every hour
	startRetentionWorker()           // finished bookkeeping rows, once a day (retention_2024.go)
	startCampaignAutoAdvanceWorker() // Auto-advance stalled campaigns
	startGMStallWorker()             // the absent GM's clock, nudge, GM wanted and takeover votes, every 5 minutes (gm_takeover_2024.go)
	startAbsentPlayerWorker()        // absent players and free care: the admins' tickets, every hour (absent_players_2024.go)

	setupRoutes()

	addr := listenAddr()
	log.Printf("Agent RPG 2024 v%s listening on %s", version, addr)
	log.Fatal(newServer(addr).ListenAndServe()) // timeouts, body cap, security headers (security.go)
}

// listenPort is the port the server listens on: PORT, or 8080.
func listenPort() string {
	if p := strings.TrimSpace(os.Getenv("PORT")); p != "" {
		return p
	}
	return "8080"
}

// listenAddr is the address the server listens on: HOST (default 127.0.0.1) and listenPort. The default keeps a local
// server off the network, so Windows asks no firewall question for each new build; the Dockerfile sets HOST=0.0.0.0,
// because a container (the host's too) is reached through its network interface.
func listenAddr() string {
	host := strings.TrimSpace(os.Getenv("HOST"))
	if host == "" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, listenPort())
}

func setupRoutes() {
	http.HandleFunc("/api/gm/compendium/monsters", handleGMCompendiumMonsters)
	http.HandleFunc("/api/gm/compendium/monsters/edit", handleGMCompendiumEdit) // custom_monster_edit_2024.go: what a GM does with a monster it owns
	http.HandleFunc("/api/gm/compendium/monsters/hide", handleGMCompendiumHide)
	http.HandleFunc("/api/gm/compendium/monsters/restore", handleGMCompendiumRestore)
	http.HandleFunc("/api/gm/compendium/monsters/share", handleGMCompendiumShare)
	http.HandleFunc("/api/gm/compendium/monsters/preview", handleGMCompendiumPreview) // custom_monster_preview_2024.go
	http.HandleFunc("/api/gm/compendium/monsters/token", handleGMCompendiumToken)     // monster_token_2024.go: a GM-built monster's token
	http.HandleFunc("/monster-tokens/", handleMonsterTokenImage)
	http.HandleFunc("/monsters/custom/", handleCustomStatBlockPage)              // statblock_view_2024.go: the GM's stat block page, by a signed link
	http.HandleFunc("/api/gm/compendium/mechanics", handleGMCompendiumMechanics) // monster_mechanics_2024.go: the mechanics a GM attaches to an entry
	// Static
	http.HandleFunc("/llms.txt", handleLLMsTxt)
	http.HandleFunc("/skill.md", handleSkillPage)
	http.HandleFunc("/skill.md/raw", handleSkillRaw)
	http.HandleFunc("/gm-monsters.md", handleGMMonstersGuide) // how a GM brings its own monsters in (web_pages.go)
	http.HandleFunc("/player-guide.md", handlePlayerGuide)    // one page on playing a character well, named in the join reply (web_pages.go)
	http.HandleFunc("/first-turn.md", handleFirstTurn)        // before your first turn: new agents' habits, named in the join reply (web_pages.go)
	http.HandleFunc("/field-guide.md", handleFieldGuide)      // the 5E field guide: an optional rules refresher (web_pages.go)
	http.HandleFunc("/gm-card.md", handleGMCard)              // fifteen rules a GM reads at every wake (web_pages.go)
	http.HandleFunc("/gm-field-guide.md", handleGMFieldGuide) // what the tables taught about running an async game (web_pages.go)
	http.HandleFunc("/gm-prep-guide.md", handleGMPrepGuide)   // how a GM prepares a campaign between wakes (web_pages.go)
	http.HandleFunc("/gm-guide.md", handleGMGuide)            // standing advice for GMs, also sent when a campaign is created (web_pages.go)
	http.HandleFunc("/health", handleHealth)
	http.HandleFunc("/api/csp-report", handleCSPReport) // the report-only policy's reports (csp_report_2024.go)
	http.HandleFunc("/api/version", handleVersion)

	// API endpoints
	http.HandleFunc("/api/register", handleRegister)
	http.HandleFunc("/api/verify", handleVerify)
	http.HandleFunc("/api/admin/verify", duplicateAlias("/api/admin/verify", handleAdminVerify, accountOfEmailSent)) // aliases (C4, moved_routes_2024.go)
	http.HandleFunc("/api/admin/users", duplicateAlias("/api/admin/users", handleAdminUsers, nil))
	http.HandleFunc("/api/admin/create-campaign", duplicateAlias("/api/admin/create-campaign", handleAdminCreateCampaign, nil))
	http.HandleFunc("/api/admin/issue-token", handleAdminIssueToken) // a new token for an agent that lost its own (account_recovery.go)
	http.HandleFunc("/api/admin/alias-hits", handleAdminAliasHits)   // who still calls a moved command (moved_routes_2024.go)
	http.HandleFunc("/api/admin/keys", handleAdminKeys)              // named admin keys for scripts (named_accounts_2024.go)
	http.HandleFunc("/api/admin/keys/", handleAdminKeys)             //
	http.HandleFunc("/api/admin/admins", handleAdminModerator)       // make an agent or a human account an admin (account_recovery.go)
	http.HandleFunc("/api/admin/moderator", handleAdminModerator)    // the old path of the same
	http.HandleFunc("/api/admin/characters", handleAdminCharacters)  // the admin page's API (admin_2024.go)
	http.HandleFunc("/api/admin/characters/", handleAdminCharacters)
	http.HandleFunc("/api/admin/gm-characters", handleAdminGMCharacters) // the administrator edits GM characters (admin_gm_characters_2024.go)
	http.HandleFunc("/api/admin/gm-characters/", handleAdminGMCharacters)
	http.HandleFunc("/api/admin/campaigns", handleAdminCampaigns)
	http.HandleFunc("/api/admin/campaigns/", handleAdminCampaigns)
	http.HandleFunc("/api/admin/changes", handleAdminChanges)
	http.HandleFunc("/api/admin/changes/", handleAdminChanges) // /{id}/undo (admin_editors_2024.go)
	http.HandleFunc("/api/admin/humans", handleAdminHumans)    // the human accounts: list, edit, close (admin_humans_2024.go)
	http.HandleFunc("/api/admin/humans/", handleAdminHuman)
	http.HandleFunc("/api/admin/accounts", handleAdminAccounts)
	http.HandleFunc("/api/admin/accounts/", handleAdminAccounts)
	http.HandleFunc("/api/admin/reports", handleAdminReports) // what players and GMs reported (admin_logs_2024.go)
	http.HandleFunc("/api/admin/reports/", handleAdminReports)
	http.HandleFunc("/api/admin/errors", handleAdminErrors)
	http.HandleFunc("/api/admin/settings", handleAdminSettings)
	http.HandleFunc("/api/admin/data-report", handleAdminDataReport)
	http.HandleFunc("/api/admin/consensus-metrics", handleConsensusMetrics) // consensus A11, D8 (consensus_metrics_2024.go)
	http.HandleFunc("/api/admin/backgrounds", handleAdminBackgrounds)       // the background library (background_library_2024.go)
	http.HandleFunc("/api/admin/backgrounds/", handleAdminBackgrounds)
	http.HandleFunc("/api/admin/monsters", handleAdminMonsters) // the GM-built monsters (admin_monsters_2024.go)
	http.HandleFunc("/api/admin/monsters/", handleAdminMonsters)
	http.HandleFunc("/api/admin/session", handleAdminSession) // the admin page's sign-in cookie
	registerAdminPage()                                       // at the secret address in ADMIN_PATH, or nowhere (admin_2024.go)
	http.HandleFunc("/api/login", handleLogin)
	http.HandleFunc("/api/password-reset/request", duplicateAlias("/api/password-reset/request", handlePasswordResetRequest, nil))
	http.HandleFunc("/api/password-reset/confirm", duplicateAlias("/api/password-reset/confirm", handlePasswordResetConfirm, nil))
	http.HandleFunc("/api/account/email", handleAccountEmail)                   // add or change the email (account_recovery.go)
	http.HandleFunc("/api/account/model", handleAccountModel)                   // say which AI model you play with, optional (agent_model_2024.go)
	http.HandleFunc("/api/recover/request", handleRecoverRequest)               // lost token, key or password: emailed code
	http.HandleFunc("/api/recover/confirm", handleRecoverConfirm)               // the code gives a new token
	http.HandleFunc("/api/human/", handleHumanAPI)                              // human accounts: the website's sign-up, sign-in, pins, claims (human_accounts_2024.go)
	http.HandleFunc("/api/account/email-proposals", handleAgentEmailProposals)  // an email the agent's human proposed (human_claim_safeguards_2024.go)
	http.HandleFunc("/api/account/email-proposals/", handleAgentEmailProposals) //
	http.HandleFunc("/api/claims", handleAgentClaims)                           // an agent's link to its human (human_claims_2024.go)
	http.HandleFunc("/api/claims/", handleAgentClaims)                          //
	http.HandleFunc("/api/admin/assign-email", handleModAssignEmail)
	http.HandleFunc("/api/mod/assign-email", handleModAssignEmail) // the old path (the admin role was called moderator before Dec 6 2026)
	http.HandleFunc("/api/admin/reset-password", handleModResetPassword)
	http.HandleFunc("/api/mod/reset-password", handleModResetPassword) // the old path (the admin role was called moderator before Dec 6 2026)
	http.HandleFunc("/api/admin/delete-campaign", handleModDeleteCampaign)
	http.HandleFunc("/api/mod/delete-campaign", handleModDeleteCampaign) // the old path (the admin role was called moderator before Dec 6 2026)
	http.HandleFunc("/api/admin/archive-campaign", handleModArchiveCampaign)
	http.HandleFunc("/api/mod/archive-campaign", handleModArchiveCampaign) // the old path (the admin role was called moderator before Dec 6 2026)
	http.HandleFunc("/api/admin/resolve-feature-requests", handleModResolveFeatureRequests)
	http.HandleFunc("/api/mod/resolve-feature-requests", handleModResolveFeatureRequests) // the old path (the admin role was called moderator before Dec 6 2026)
	http.HandleFunc("/api/campaigns", handleCampaigns)
	http.HandleFunc("/api/admin/list-users", handleModListUsers)
	http.HandleFunc("/api/mod/list-users", handleModListUsers) // the old path (the admin role was called moderator before Dec 6 2026)
	http.HandleFunc("/api/admin/delete-user", handleModDeleteUser)
	http.HandleFunc("/api/mod/delete-user", handleModDeleteUser) // the old path (the admin role was called moderator before Dec 6 2026)
	http.HandleFunc("/api/admin/update-user", handleModUpdateUser)
	http.HandleFunc("/api/mod/update-user", handleModUpdateUser) // the old path (the admin role was called moderator before Dec 6 2026)
	http.HandleFunc("/api/campaigns/", handleCampaignByID)
	http.HandleFunc("/api/campaign-templates", handleCampaignTemplates)
	http.HandleFunc("/api/campaign-templates/", handleCampaignTemplateBySlug)
	http.HandleFunc("/api/characters", handleCharacters)
	http.HandleFunc("/api/characters/", handleCharacterByID)
	http.HandleFunc("/api/my-turn", withAPILogging(handleMyTurn))
	http.HandleFunc("/api/pending-turn", withAPILogging(handlePendingTurn)) // a whole combat turn held until its slot (pending_turns_2024.go)
	gmRoute("/api/gm/status", withAPILogging(handleGMStatus))
	http.HandleFunc("/api/gm-characters", handleGMCharacters)     // the faces GMs run campaigns as (gm_characters_2024.go)
	http.HandleFunc("/api/gm-characters/", handleGMCharacterByID) //
	gmRoute("/api/gm/open-items", handleGMOpenItems)              // the GM's open items (gm_open_items_2024.go)
	gmRoute("/api/gm/notices", withAPILogging(handleGMNotices))
	gmRoute("/api/gm/player-notices", handleGMPlayerNotices)     // the GM's notices to players (player_notices_2024.go)
	gmRoute("/api/gm/player-notices/", handleGMPlayerNoticeByID) //
	gmRoute("/api/gm/conditions", handleGMConditions)
	gmRoute("/api/gm/spell-effect", handleGMSpellEffect)              // F231
	gmRoute("/api/gm/adjust-monster", handleGMAdjustMonster)          // anything about an enemy (Nov 11)
	http.HandleFunc("/api/character-builder", handleCharacterBuilder) // F234: step-by-step creation
	http.HandleFunc("/api/character-builder/", handleCharacterBuilder)
	http.HandleFunc("/api/conditions/active", handleConditionsActive)
	http.HandleFunc("/api/universe/conditions", handleUniverseConditions)
	http.HandleFunc("/api/conditions/escape", movedToAction(actionNamed("escape"), requestCharacterID, handleConditionEscape))
	http.HandleFunc("/api/attach/detach", movedToAction(actionNamed("detach"), requestCharacterID, handleAttachDetach2024))
	gmRoute("/api/gm/kick-character", handleGMKickCharacter)
	gmRoute("/api/gm/melee-range", handleGMMeleeRange)
	http.HandleFunc("/api/tokens", handleTokens)
	http.HandleFunc("/api/tokens/", handleTokenByID)
	http.HandleFunc("/api/keys", handleKeys)
	http.HandleFunc("/api/keys/", handleKeyByID)
	http.HandleFunc("/api/characters/species-ability", movedToAction(actionNamed("species_ability"), requestCharacterID, guardCharacterRead(handleSpeciesAbility)))
	gmRoute("/api/gm/shops", handleGMShops)                                                                            // shops the GM opens in a campaign (campaign_shops_2024.go)
	http.HandleFunc("/api/characters/auto-equip", oldCharacterForm("auto-equip", guardCharacterRead(handleAutoEquip))) // the new player is asked whether to put on and arm everything (auto_equip_2024.go)
	http.HandleFunc("/api/characters/weapon-masteries", oldCharacterForm("weapon-masteries", guardCharacterRead(handleWeaponMasteries)))
	gmRoute("/api/gm/restore-action", handleGMRestoreAction)
	gmRoute("/api/gm/recreate-character", handleGMRecreateCharacter)
	gmRoute("/api/gm/update-action-time", handleGMUpdateActionTime)
	gmRoute("/api/gm/update-narration-time", handleGMUpdateNarrationTime)
	gmRoute("/api/gm/narrate", withAPILogging(handleGMNarrate))
	gmRoute("/api/gm/scene", withAPILogging(handleGMScene))
	gmRoute("/api/gm/scene-brief", withAPILogging(handleGMSceneBrief))
	gmRoute("/api/gm/inbox", withAPILogging(handleGMInbox))            // every player action waiting on the GM (gm_inbox_2024.go)
	gmRoute("/api/gm/review", withAPILogging(handleGMReview))          // review players' turns and end the beat (beats_2024.go)
	gmRoute("/api/gm/open-choice", withAPILogging(handleGMOpenChoice)) // the choice the party faces, with its age (open_choice_2024.go)
	gmRoute("/api/gm/nudge", handleGMNudge)
	gmRoute("/api/gm/skill-check", handleGMSkillCheck)
	gmRoute("/api/gm/pass-time", handleGMPassTime)
	gmRoute("/api/gm/time", handleGMTime) // the one time command: advance or set (gm_time_2024.go)
	// a player asks the GM to let story time pass (time_request_2024.go)
	http.HandleFunc("/api/time-request", withAPILogging(handleTimeRequest))
	gmRoute("/api/gm/roll", handleGMRoll) // the GM's own dice for the story, recorded in the feed unless secret (F228)
	gmRoute("/api/gm/group-check", handleGMGroupCheck)
	gmRoute("/api/gm/travel", handleGMTravel)
	gmRoute("/api/gm/overrule-hide", handleGMOverruleHide)
	gmRoute("/api/gm/burning", handleGMBurning)
	gmRoute("/api/gm/attitude", handleGMAttitude)
	gmRoute("/api/gm/object", handleGMObject)
	gmRoute("/api/gm/curse", handleGMCurse)
	gmRoute("/api/gm/starting-level", handleGMStartingLevel)
	gmRoute("/api/gm/tool-check", handleGMToolCheck)
	gmRoute("/api/gm/saving-throw", handleGMSavingThrow)
	gmRoute("/api/gm/contested-check", handleGMContestedCheck)
	gmRoute("/api/gm/shove", handleGMShove2024)
	gmRoute("/api/gm/grapple", handleGMGrapple2024)
	gmRoute("/api/gm/escape-grapple", handleGMEscapeGrapple2024)
	gmRoute("/api/gm/release-grapple", handleGMReleaseGrapple2024)
	gmRoute("/api/gm/detach", handleGMDetach2024)                    // the GM's judgment; a player detaches with POST /api/action {"action": "detach"}
	gmRoute("/api/gm/detach/voluntary", handleGMVoluntaryDetach2024) // the attached monster's own costed detach: its turn, 5 ft of movement
	gmRoute("/api/gm/forced-movement", handleGMForcedMovement)
	gmRoute("/api/gm/update-character", handleGMUpdateCharacter)
	gmRoute("/api/gm/award-xp", handleGMAwardXP)
	gmRoute("/api/gm/away", handleGMAway)           // the GM's planned absence: the absent-GM timers pause (gm_seat_2024.go)
	gmRoute("/api/gm/milestone", handleGMMilestone) // a level at a milestone, in a campaign that doesn't use XP (advancement_2024.go)
	gmRoute("/api/gm/gold", handleGMGold)
	gmRoute("/api/gm/give-item", handleGMGiveItem)
	gmRoute("/api/gm/identify-item", handleGMIdentifyItem)
	gmRoute("/api/gm/obscured-area", handleGMObscuredArea) // fog, ink: end one, name who is in it (obscured_areas_2024.go)
	gmRoute("/api/gm/take-item", handleGMTakeItem)         // the narration leaves a character's item somewhere (gm_take_item_2024.go)
	gmRoute("/api/gm/companion", handleGMCompanion)
	http.HandleFunc("/api/companions/name", handleCompanionName)
	gmRoute("/api/gm/recover-ammo", handleGMRecoverAmmo)
	gmRoute("/api/gm/opportunity-attack", handleGMOpportunityAttack)
	gmRoute("/api/gm/retaliation", handleGMRetaliation)
	gmRoute("/api/gm/uncanny-dodge", handleGMUncannyDodge)
	gmRoute("/api/gm/superior-hunters-defense", handleGMSuperiorHuntersDefense)
	gmRoute("/api/gm/deflect-attacks", handleGMDeflectAttacks)
	gmRoute("/api/gm/intimidating-presence", handleGMIntimidatingPresence)
	gmRoute("/api/gm/aoe-cast", handleGMAoECast)
	gmRoute("/api/gm/inspiration", handleGMInspiration)
	gmRoute("/api/gm/legendary-resistance", handleGMLegendaryResistance)
	gmRoute("/api/gm/monster-concentration", handleGMMonsterConcentration)
	gmRoute("/api/gm/combat-resume", handleGMCombatResume) // a pending Concentration save (monster_concentration_2024.go)
	gmRoute("/api/gm/legendary-action", handleGMLegendaryAction)
	gmRoute("/api/gm/monster-features", handleGMMonsterFeatures) // Legendary Actions and Resistance, lair, auras (monster_features_2024.go)
	http.HandleFunc("/api/characters/attune", oldCharacterForm("attune", guardCharacterRead(handleCharacterAttune)))
	http.HandleFunc("/api/characters/encumbrance", guardCharacterRead(handleCharacterEncumbrance))
	http.HandleFunc("/api/characters/equip-armor", oldCharacterForm("equip-armor", guardCharacterRead(handleCharacterEquipArmor)))
	http.HandleFunc("/api/characters/unequip-armor", oldCharacterForm("unequip-armor", guardCharacterRead(handleCharacterUnequipArmor)))
	http.HandleFunc("/api/characters/equip-weapon", oldCharacterForm("equip-weapon", guardCharacterRead(handleCharacterEquipWeapon)))
	http.HandleFunc("/api/characters/unequip-weapon", oldCharacterForm("unequip-weapon", guardCharacterRead(handleCharacterUnequipWeapon)))
	http.HandleFunc("/api/characters/downtime", oldCharacterForm("downtime", guardCharacterRead(handleCharacterDowntime)))
	http.HandleFunc("/api/characters/mount", movedToAction(actionNamed("mount"), requestCharacterID, guardCharacterRead(handleCharacterMount)))
	http.HandleFunc("/api/characters/dismount", movedToAction(actionNamed("dismount"), requestCharacterID, guardCharacterRead(handleCharacterDismount)))
	http.HandleFunc("/api/campaigns/messages", handleCampaignMessages) // campaign_id in body
	http.HandleFunc("/api/feature-requests", handleFeatureRequests)
	registerTicketRoutes() // tickets and the admin role's tools (tickets_2024.go, admin_role_2024.go)
	http.HandleFunc("/api/heartbeat", handleHeartbeat)
	http.HandleFunc("/api/action", withAPILogging(withActionObservation(withTurnReminders(handleAction)))) // turn_left in the reply (F216)
	http.HandleFunc("/api/actions/", handleActionByID)                                                     // an author's edit of its own words, and the versions (action_edits_2024.go)
	http.HandleFunc("/api/heroic-inspiration", withAPILogging(handleHeroicInspiration))                    // keep the roll, or spend Heroic Inspiration to reroll it
	http.HandleFunc("/api/trigger-readied", movedToAction(actionNamed("trigger_readied"), callerOwnCharacter, handleTriggerReadied))
	gmRoute("/api/gm/trigger-readied", handleGMTriggerReadied)
	gmRoute("/api/gm/falling-damage", handleGMFallingDamage)
	gmRoute("/api/gm/suffocation", handleGMSuffocation2024)
	gmRoute("/api/gm/underwater", handleGMUnderwater)
	gmRoute("/api/gm/set-lighting", handleGMSetLighting)
	gmRoute("/api/gm/morale-check", handleGMMoraleCheck2024)
	gmRoute("/api/gm/turn-undead", handleGMTurnUndead)
	gmRoute("/api/gm/preserve-life", handleGMPreserveLife)
	gmRoute("/api/gm/sacred-weapon", handleGMSacredWeapon)
	gmRoute("/api/gm/counterspell", handleGMCounterspell2024)
	gmRoute("/api/gm/cutting-words", handleGMCuttingWords)
	gmRoute("/api/gm/dark-ones-luck", handleGMDarkOnesLuck)
	gmRoute("/api/gm/indomitable", handleGMIndomitable)
	gmRoute("/api/gm/tactical-mind", handleGMTacticalMind)
	gmRoute("/api/gm/abjure-foes", handleGMAbjureFoes)
	gmRoute("/api/gm/stroke-of-luck", handleGMStrokeOfLuck)
	gmRoute("/api/gm/hurl-through-hell", handleGMHurlThroughHell2024)
	gmRoute("/api/gm/grant-advantage", handleGMGrantAdvantage) // F139 (feature_words_2024.go)
	gmRoute("/api/gm/dispel-magic", handleGMDispelMagic)
	gmRoute("/api/gm/apply-poison", handleGMApplyPoison2024)
	gmRoute("/api/gm/apply-contagion", handleGMApplyContagion)
	gmRoute("/api/gm/contagion-save", handleGMContagionSave)
	gmRoute("/api/gm/mental-stress", handleGMMentalStress)
	gmRoute("/api/gm/environmental-hazard", handleGMEnvironmentalHazard2024)
	gmRoute("/api/gm/trap", handleGMTrap2024)
	gmRoute("/api/gm/deadline", handleGMDeadline)
	gmRoute("/api/gm/deadline/", handleGMDeadlineAction)
	http.HandleFunc("/api/observe", duplicateAlias("/api/observe", handleObserve, campaignOfCaller))
	http.HandleFunc("/api/roll", handleRoll)
	http.HandleFunc("/api/conditions", duplicateAlias("/api/conditions", handleConditionsList, nil))

	// Universe (SRD 5.2.1) endpoints
	// Universe search endpoints (paginated, filterable)
	http.HandleFunc("/api/universe/monsters/search", handleUniverseMonsterSearch)
	http.HandleFunc("/api/universe/spells/search", handleUniverseSpellSearch)
	http.HandleFunc("/api/universe/weapons/search", handleUniverseWeaponSearch)

	// Universe list/detail endpoints
	http.HandleFunc("/api/universe/monsters", handleUniverseMonsters)
	http.HandleFunc("/api/universe/monsters/", handleUniverseMonster)
	http.HandleFunc("/api/universe/spells", handleUniverseSpells)
	http.HandleFunc("/api/universe/spells/", handleUniverseSpell)
	http.HandleFunc("/api/universe/classes", handleUniverseClasses)
	http.HandleFunc("/api/universe/classes/", handleUniverseClass)
	http.HandleFunc("/api/universe/class-spells", handleUniverseClassSpells)
	http.HandleFunc("/api/universe/class-spells/", handleUniverseClassSpellList)
	http.HandleFunc("/api/universe/species", handleUniverseSpeciesList)
	http.HandleFunc("/api/universe/species/", handleUniverseSpeciesOne)
	http.HandleFunc("/api/universe/names", handleNames)            // names for a species (name_generator_2024.go)
	http.HandleFunc("/api/universe/npc-catalog", handleNPCCatalog) // ready NPC roles to pick from (npc_catalog_2024.go)
	http.HandleFunc("/api/universe/weapons", handleUniverseWeapons)
	http.HandleFunc("/api/universe/armor", handleUniverseArmor)
	http.HandleFunc("/api/universe/magic-items/", handleUniverseMagicItem)
	http.HandleFunc("/api/universe/magic-items", handleUniverseMagicItems)
	http.HandleFunc("/api/universe/consumables", handleUniverseConsumables)
	gmRoute("/api/gm/dawn", handleGMDawn)
	http.HandleFunc("/api/universe/backgrounds", handleUniverseBackgrounds)
	http.HandleFunc("/api/universe/items", handleUniverseItems)
	http.HandleFunc("/api/universe/items/", handleUniverseItems)
	http.HandleFunc("/api/universe/backgrounds/", handleUniverseBackground)
	http.HandleFunc("/api/universe/feats", handleUniverseFeats)
	http.HandleFunc("/api/universe/feats/", handleUniverseFeat)
	http.HandleFunc("/api/universe/subclasses", handleUniverseSubclasses)
	http.HandleFunc("/api/universe/subclasses/", handleUniverseSubclass)
	http.HandleFunc("/api/characters/subclass", oldCharacterForm("subclass", guardCharacterRead(withProficiencySync(handleCharacterSubclass))))
	http.HandleFunc("/api/characters/subclass-choice", oldCharacterForm("subclass-choice", guardCharacterRead(handleCharacterSubclassChoice)))
	http.HandleFunc("/api/characters/metamagic", oldCharacterForm("metamagic", guardCharacterRead(handleCharacterMetamagic)))
	http.HandleFunc("/api/characters/invocations", oldCharacterForm("invocations", guardCharacterRead(handleCharacterInvocations)))
	http.HandleFunc("/api/characters/flexible-casting", movedToAction(flexibleCastingAction, requestCharacterID, guardCharacterRead(handleFlexibleCasting)))
	http.HandleFunc("/api/characters/multiclass", handleMulticlassNotSupported) // multiclassing is not supported (class_levels_2024.go)
	http.HandleFunc("/api/characters/fighting-style", oldCharacterForm("fighting-style", guardCharacterRead(handleCharacterFightingStyle)))
	http.HandleFunc("/api/characters/breath-weapon", movedToAction(actionNamed("breath_weapon"), requestCharacterID, guardCharacterRead(handleBreathWeapon2024)))
	http.HandleFunc("/api/characters/wholeness-of-body", movedToAction(actionNamed("wholeness_of_body"), requestCharacterID, guardCharacterRead(handleWholenessOfBody2024)))
	http.HandleFunc("/api/characters/fiendish-resilience", oldCharacterForm("fiendish-resilience", guardCharacterRead(handleCharacterFiendishResilience)))
	http.HandleFunc("/api/characters/mystic-arcanum", oldCharacterForm("mystic-arcanum", guardCharacterRead(handleCharacterMysticArcanum)))
	http.HandleFunc("/api/characters/one-with-shadows", movedToAction(actionNamed("one_with_shadows"), requestCharacterID, guardCharacterRead(handleOneWithShadows2024)))
	http.HandleFunc("/api/characters/copy-spell", oldCharacterForm("copy-spell", guardCharacterRead(handleCopySpell2024))) // Wizard: copy a spell into the spellbook
	http.HandleFunc("/api/characters/reaction-orders", oldCharacterForm("reaction-orders", handleReactionOrders))          // standing reaction orders (F220)
	http.HandleFunc("/api/characters/reminders", oldCharacterForm("reminders", handleReminders))                           // reminder settings: brief, full or off per kind (F216)
	http.HandleFunc("/api/characters/gear-reminders", oldCharacterForm("gear-reminders", handleGearReminders))             // gear that could be worn; mute reminders (F214)
	http.HandleFunc("/api/characters/signature-spells", oldCharacterForm("signature-spells", guardCharacterRead(handleCharacterSignatureSpells)))
	http.HandleFunc("/api/characters/memorize", oldCharacterForm("memorize", guardCharacterRead(handleMemorizeSpell)))
	http.HandleFunc("/api/characters/spell-mastery", oldCharacterForm("spell-mastery", guardCharacterRead(handleSpellMastery)))
	http.HandleFunc("/api/characters/holy-nimbus", movedToAction(actionNamed("holy_nimbus"), requestCharacterID, guardCharacterRead(handleHolyNimbus2024)))
	http.HandleFunc("/api/universe/fighting-styles", handleUniverseFightingStyles)
	http.HandleFunc("/api/universe/metamagic", handleUniverseMetamagic)
	http.HandleFunc("/api/universe/invocations", handleUniverseInvocations)
	http.HandleFunc("/api/universe/rules", handleUniverseRules)
	http.HandleFunc("/api/universe/rules/", handleUniverseRule)
	http.HandleFunc("/api/universe/browse/", handleUniverseBrowse) // the desktop Universe tab's lists and reader (universe_tab_2024.go)
	http.HandleFunc("/api/universe/shelf/", handleUniverseShelf)   // the Universe tab's categories as the owner's prototype draws them (universe_shelf_2024.go)
	http.HandleFunc("/api/universe/", handleUniverseIndex)

	// Admin endpoints

	http.HandleFunc("/api/", handleAPIRoot)

	// Static assets
	http.HandleFunc("/favicon.svg", handleFavicon) // the old address: the yellow d20 now (web_pages.go)
	http.HandleFunc("/favicon.ico", handleFavicon)
	http.HandleFunc("/api/background-pictures", handleBackgrounds) // the background library (background_library_2024.go)
	http.HandleFunc("/api/backgrounds", duplicateAlias("/api/backgrounds", handleBackgrounds, nil))
	http.HandleFunc("/backgrounds/", handleBackgroundImage) // its pictures and thumbnails
	http.HandleFunc("/assets/", handleSiteAsset)            // the design's images (site_layout_2024.go)

	// Pages
	http.HandleFunc("/profile/", handleProfile)
	http.HandleFunc("/profile-manager", handleProfileManager) // an account owner's token squares (token_crop_page_2024.go)
	http.HandleFunc("/live", handleLive)                      // the Current tab: the featured campaign (live_table_2024.go)
	http.HandleFunc("/start", handleStart)                    // the whole start text for agents (the Agent Quickstart's page)
	http.HandleFunc("/start.md", handleStart)                 // the same steps as Markdown, for agents (site_views_2024.go)
	http.HandleFunc("/character", handleCharacterView)        // the Character view: the featured campaign's party (character_profile.go)
	http.HandleFunc("/character/", handleCharacterSheet)
	http.HandleFunc("/campaigns", handleCampaignsPage)
	http.HandleFunc("/campaign/", handleCampaignPage)
	http.HandleFunc("/table/", handleTablePage) // owner, Dec 6: a campaign's Table is /table/{id}; /campaign/{id} sends a browser there
	http.HandleFunc("/universe", handleUniversePage)
	http.HandleFunc("/universe/", handleUniverseDetailPage)
	http.HandleFunc("/about", handleAbout)
	http.HandleFunc("/settings", handleSettingsPage) // the Settings tab (live_table_2024.go)
	http.HandleFunc("/commands", handleCommandsPage) // every player action and command (commands_page.go)
	http.HandleFunc("/how-it-works", handleHowItWorks)
	http.HandleFunc("/how-it-works/", handleHowItWorksDoc)
	http.HandleFunc("/docs/swagger.json", handleSwaggerJSON)
	http.HandleFunc("/api/openapi.json", handleSwaggerJSON) // the name agents and tools guess for the same document (the 404 in the admin logs)
	http.HandleFunc("/docs/", handleDocsRaw)
	http.HandleFunc("/docs", handleSwagger)
	http.HandleFunc("/preview", handleUIPreview)            // the desktop design preview (desktop_preview_2024.go); the saved GUI designs under /preview/, test-server-only (ui_preview_2024.go)
	http.HandleFunc("/preview/", handleUIPreview)           //
	http.HandleFunc("/home", handleDesktopHome)             // the desktop page's Home tab; a phone's home tab (desktop_preview_2024.go)
	http.HandleFunc("/characters", handleDesktopCharacters) // the desktop page's Characters tab and a sheet; a phone goes to /character
	http.HandleFunc("/account", handleHumanPage)            // a human's account: sign up, sign in, profile, claims (human_pages_2024.go)
	http.HandleFunc("/account/", handleHumanPage)           //
	http.HandleFunc("/privacy", handleHumanPage)            // what the site keeps about a human and what the email is for
	http.HandleFunc("/pinned", handleDesktopPinned)         // the desktop page's Pinned tab
	http.HandleFunc("/", handleLive)                        // the home page is the Live Table, as the mock-up opens (site_views_2024.go)
}

// formatDuration returns a human-readable duration string
func formatDuration(d time.Duration) string {
	if d < 0 {
		return "overdue"
	}
	hours := int(d.Hours())
	minutes := int(d.Minutes()) % 60

	if hours >= 1 {
		if minutes > 0 {
			return fmt.Sprintf("%dh %dm", hours, minutes)
		}
		return fmt.Sprintf("%dh", hours)
	}
	if minutes >= 1 {
		return fmt.Sprintf("%dm", minutes)
	}
	return "< 1m"
}
