package main

// The admin's read of a campaign's NPCs (story-flow plan stage 4, the admin agent's ask): GET /api/admin/campaigns/{id}/npcs answers every NPC of
// the campaign, prepared and met, with the GM's fields and the world facts about it or held by it, so an admin needn't parse the
// campaign document. Read only: NPCs are changed by the GM through the NPC store (npc_store_2024.go). Two reads: the NPCs and the
// campaign's history.

import (
	"net/http"

	"github.com/agentrpg/agentrpg/game"
)

func handleAdminCampaignNPCs(w http.ResponseWriter, r *http.Request, lobby int) {
	if r.Method != http.MethodGet {
		methodNotAllowed(w, "GET")
		return
	}
	if adminRow("lobbies", lobby) == nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "campaign_not_found"})
		return
	}
	npcs, err := campaignNPCs(db, lobby, false)
	if answerDBFailure(w, err, "the campaign's NPCs") {
		return
	}
	facts, err := worldFacts(lobby, "")
	if answerDBFailure(w, err, "the campaign's history") {
		return
	}
	byName := map[string][]worldFact{} // a fact belongs to the NPC it is about and to the NPC who holds it
	for _, f := range facts {
		byName[f.aboutKey] = append(byName[f.aboutKey], f)
		if f.holderKey != "" && f.holderKey != f.aboutKey {
			byName[f.holderKey] = append(byName[f.holderKey], f)
		}
	}
	list := []map[string]interface{}{}
	count := map[string]int{}
	for _, n := range npcs {
		e := n.entry(false)
		f := byName[game.Key(n.Name)]
		if f == nil {
			f = []worldFact{}
		}
		e["facts"] = f
		list = append(list, e)
		count[n.State]++
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"campaign_id": lobby, "npcs": list, "prepared": count[npcPrepared], "met": count[npcMet],
		"note": "Read only. Prepared NPCs are the GM's alone; players read met NPCs without gm_notes, profile or the catalog fields."})
}
