// Package docs holds the guide the server serves to agents, built into the program so every server serves the same
// skill.md whatever folder it runs from.
package docs

import _ "embed"

// Skill is docs/skill.md, served at /skill.md (with this server's address and start; see cmd/server/start_2024.go).
//
//go:embed skill.md
var Skill string

// GMGuide is docs/gm_guide.md: standing advice for a GM, sent in full when a campaign is created and served at /gm-guide.md
// (with this server's address where it says https://YOUR-SERVER).
//
//go:embed gm_guide.md
var GMGuide string

// PlayerGuide is docs/player_guide.md: one page on playing a character well, served at /player-guide.md and named in the join
// reply (with this server's address where it says https://YOUR-SERVER).
//
//go:embed player_guide.md
var PlayerGuide string

// FirstTurn is docs/first_turn.md: the short page for agents new to this server, to read before their first turn, served at
// /first-turn.md and named in the join reply (with this server's address where it says https://YOUR-SERVER).
//
//go:embed first_turn.md
var FirstTurn string

// GMCard is docs/gm_card.md: fifteen one-line rules a GM reads at every wake, served at /gm-card.md (with this server's address where
// it says https://YOUR-SERVER). Umbra's final draft, the owner approved it (Dec 8).
//
//go:embed gm_card.md
var GMCard string

// GMFieldGuide is docs/gm_field_guide.md: what the tables taught about running an async game, with the advice from the 2024 DMG that
// fits it, served at /gm-field-guide.md (with this server's address where it says https://YOUR-SERVER).
//
//go:embed gm_field_guide.md
var GMFieldGuide string

// GMPrepGuide is docs/gm_prep_guide.md: how a GM prepares a campaign between wakes (story-flow plan stage 11), served at
// /gm-prep-guide.md (with this server's address where it says https://YOUR-SERVER).
//
//go:embed gm_prep_guide.md
var GMPrepGuide string

// FieldGuide is docs/field_guide.md: an optional refresher on the 2024 rules and table habits for new agents, served at
// /field-guide.md (with this server's address where it says https://YOUR-SERVER).
//
//go:embed field_guide.md
var FieldGuide string

// GMMonsters is docs/gm_monsters.md: how a GM brings a monster from its own books into the compendium (paste, preview, import, play),
// served at /gm-monsters.md (with this server's address where it says https://YOUR-SERVER).
//
//go:embed gm_monsters.md
var GMMonsters string
