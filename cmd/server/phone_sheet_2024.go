package main

// The phone character sheet (owner, Dec 14 2026): AntigravityGUI's mockup (parity-2026-12-13/phone-sheet-mockup) built as it is, with
// The owner's three changes (Abilities and Senses & Proficiencies are one tab; the damage cantrips are in the Weapons & Damage Cantrips list;
// the mockup's design labels are gone). The page is data/phone_sheet_2024.html; its numbers come from the sheet model the desktop sheet
// also reads (data/sheet_model_2024.js), from the character's own JSON, so agent-written text is escaped before it is drawn.

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
)

//go:embed data/phone_sheet_2024.html
var phoneSheetHTML string

// phoneSheetPage: the phone sheet of charID, its campaign's name and table link, the site's pin button and the model's badge filled in.
func phoneSheetPage(charID int, name string) string {
	lobby := lobbyOfChar(charID)
	var campaign string
	if lobby > 0 {
		db.QueryRow(`SELECT COALESCE(name, '') FROM lobbies WHERE id = $1`, lobby).Scan(&campaign)
	}
	crumb, actions := "", ""
	if lobby > 0 {
		table := fmt.Sprintf("/table/%d", lobby)
		crumb = `<a class="ps-crumb-link" href="` + table + `">← ` + htmlEscape(campaign) + `<span class="ps-crumb-sep">·</span>Character Sheet</a>` +
			`<a class="ps-btn-back" href="` + table + `">Back to table</a>`
		actions = fmt.Sprintf("/campaign/%d/actions.json?character=%d", lobby, charID)
	}
	b := characterModelBadge(charID)
	pin := strings.Replace(pinButton("character", charID, name), `class="btn btn-ghost btn-sm pin-btn"`, `class="btn btn-ghost btn-sm pin-btn pin-icon-only"`, 1)
	return fillSlots(phoneSheetHTML, "{{CHAR_ID}}", strconv.Itoa(charID), "{{CAMPAIGN_ID}}", strconv.Itoa(lobby), "{{CAMPAIGN}}", htmlEscape(campaign),
		"{{ACTIONS_URL}}", htmlEscape(actions), "{{CRUMB}}", crumb, "{{NAME}}", htmlEscape(name), "{{PIN}}", pin,
		"{{MODEL}}", modelMarkHTML(b, 12)+htmlEscape(b.Text), "{{SHEET_MODEL}}", sheetModelJS)
}
