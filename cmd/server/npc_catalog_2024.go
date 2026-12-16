package main

// The NPC catalog (story-flow plan stage 10, owner Dec 13 2026): roles a GM picks a ready NPC from and renames, written fresh and
// setting-free. Its entries are embedded data (data/npc_catalog_2024.json): the starter cast, one keeper for each shop type, reviewed by
// the GMs and players on Dec 14. catalogProblems is the one check of the data, run at startup and by the data test: the required fields,
// a real SRD 5.2.1 stat block and shop type, an attitude the server knows, no sample line twice, and no published setting's name
// (publishedNameIn, name_generator_2024.go). GET /api/universe/npc-catalog reads it (read only). The GM's pick, POST
// /api/campaigns/{id}/campaign/npcs/pick, makes a prepared campaign NPC (npc_store_2024.go) that is an editable copy of the entry: its
// role is the title, its playing notes the GM-only profile, and its knows_firsthand lines world facts it holds, written with it in one
// transaction; it records the entry and the catalog's version (the content hash). The name is the GM's or a suggestion from the name
// generator; starting_attitude comes back as a suggestion only (an attitude is the GM's, stage 8). An Idempotency-Key header makes a
// retried pick make one NPC (purchase_once_2024.go); two picks of the same entry are two people.

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/agentrpg/agentrpg/game"
)

//go:embed data/npc_catalog_2024.json
var npcCatalogJSON []byte

// workOffer: paid work a keeper offers, named outright so players can take it up.
type workOffer struct {
	Task   string `json:"task"`
	Pay    string `json:"pay"`
	DoneBy string `json:"done_by"`
}

// catalogEntry: one role. Required: role, doing_when_approached, wants_now, sample_lines, knows_firsthand, cannot_answer.
type catalogEntry struct {
	Key                 string     `json:"key"`
	Role                string     `json:"role"`
	ShopType            string     `json:"shop_type,omitempty"`
	StatBlock           string     `json:"stat_block,omitempty"`
	DoingWhenApproached string     `json:"doing_when_approached"`
	WantsNow            string     `json:"wants_now"`
	SampleLines         []string   `json:"sample_lines"`
	KnowsFirsthand      []string   `json:"knows_firsthand"`
	CannotAnswer        []string   `json:"cannot_answer"`
	PointsTo            []string   `json:"points_to,omitempty"`  // who to ask instead, and for what (Pemberwick and Fennick, Dec 14)
	CanDecide           []string   `json:"can_decide,omitempty"` // what they can grant or refuse on the spot (Lark, Dec 14)
	Voice               string     `json:"voice,omitempty"`
	Habits              []string   `json:"habits,omitempty"`
	HowTheySayNo        string     `json:"how_they_say_no,omitempty"`
	HowTheySayYes       string     `json:"how_they_say_yes,omitempty"`
	AsksStrangers       string     `json:"asks_strangers,omitempty"`
	WinsOver            string     `json:"wins_over,omitempty"`
	PutsOff             string     `json:"puts_off,omitempty"`
	StartingAttitude    string     `json:"starting_attitude,omitempty"`
	Hooks               []string   `json:"hooks,omitempty"`
	WorkOffered         *workOffer `json:"work_offered,omitempty"`
	GMNote              string     `json:"gm_note,omitempty"`
}

// npcCatalog: the parsed entries and the catalog's version, read once.
var npcCatalog = sync.OnceValues(func() ([]catalogEntry, string) {
	var entries []catalogEntry
	dec := json.NewDecoder(strings.NewReader(string(npcCatalogJSON)))
	dec.DisallowUnknownFields() // a field the struct doesn't carry would be lost without a word
	if err := dec.Decode(&entries); err != nil {
		log.Printf("npc catalog: %v", err)
		return nil, ""
	}
	if probs := catalogProblems(entries); len(probs) > 0 {
		log.Printf("npc catalog: %d problem(s), the first: %s", len(probs), probs[0])
	}
	sum := sha256.Sum256(npcCatalogJSON)
	return entries, hex.EncodeToString(sum[:6])
})

// catalogProblems: what is wrong with the entries, one line each (none: the data is sound).
func catalogProblems(entries []catalogEntry) []string {
	var out []string
	shop := map[string]bool{}
	for _, t := range shopTypes {
		shop[t.Key] = true
	}
	attitude := map[string]bool{}
	for _, a := range attitudeWords {
		attitude[a] = true
	}
	keys := map[string]bool{}
	for i, e := range entries {
		at := fmt.Sprintf("entry %d (%s)", i, e.Key)
		if e.Key == "" || keys[e.Key] {
			out = append(out, at+": a missing or repeated key")
		}
		keys[e.Key] = true
		for field, v := range map[string]string{"role": e.Role, "doing_when_approached": e.DoingWhenApproached, "wants_now": e.WantsNow} {
			if strings.TrimSpace(v) == "" {
				out = append(out, at+": no "+field)
			}
		}
		for field, v := range map[string][]string{"sample_lines": e.SampleLines, "knows_firsthand": e.KnowsFirsthand, "cannot_answer": e.CannotAnswer} {
			if len(v) == 0 {
				out = append(out, at+": no "+field)
			}
		}
		if e.ShopType != "" && !shop[e.ShopType] {
			out = append(out, at+": shop type "+e.ShopType+" is not one of the server's")
		}
		if e.StatBlock != "" {
			if _, ok := srdMonsterNamed(e.StatBlock); !ok {
				out = append(out, at+": stat block "+e.StatBlock+" is not an SRD 5.2.1 stat block")
			}
		}
		if e.StartingAttitude != "" && !attitude[strings.ToLower(e.StartingAttitude)] {
			out = append(out, at+": attitude "+e.StartingAttitude+" is not one the server records")
		}
		said := map[string]bool{}
		for _, l := range e.SampleLines {
			k := strings.ToLower(strings.TrimSpace(l))
			if said[k] {
				out = append(out, at+": a sample line twice: "+l)
			}
			said[k] = true
		}
		for _, text := range e.texts() {
			if p := publishedNameIn(text); p != "" {
				out = append(out, fmt.Sprintf("%s: a published setting's name (%s) in %q", at, p, text))
			}
		}
	}
	return out
}

// texts: every piece of an entry's writing, for the published-name check.
func (e catalogEntry) texts() []string {
	out := []string{e.Key, e.Role, e.DoingWhenApproached, e.WantsNow, e.Voice, e.HowTheySayNo, e.HowTheySayYes, e.AsksStrangers, e.WinsOver,
		e.PutsOff, e.GMNote}
	for _, l := range [][]string{e.SampleLines, e.KnowsFirsthand, e.CannotAnswer, e.PointsTo, e.CanDecide, e.Habits, e.Hooks} {
		out = append(out, l...)
	}
	if e.WorkOffered != nil {
		out = append(out, e.WorkOffered.Task, e.WorkOffered.Pay, e.WorkOffered.DoneBy)
	}
	return out
}

// handleNPCCatalog godoc
// @Summary The NPC catalog: ready roles to pick an NPC from and rename
// @Description Roles written fresh and setting-free (the starter cast: one keeper for each shop type). Without key: every entry's key, role, shop type, stat block and starting attitude, and the catalog's version. With key: the whole entry (what they're doing, what they want, sample lines, what they know and can't answer, who to ask instead, what they can decide on the spot, how they say no and yes, hooks, paid work) and suggested names for species (default Human). Read only: copy what you use into your campaign's NPCs and history in your own words.
// @Tags Universe
// @Produce json
// @Param key query string false "An entry's key, such as blacksmith"
// @Param shop_type query string false "Only the entries for this shop type"
// @Param species query string false "With key: the species of the suggested names (default Human)"
// @Success 200 {object} map[string]interface{} "version and entries; with key: version, entry and names"
// @Failure 404 {object} map[string]interface{} "unknown_entry, with the keys"
// @Router /universe/npc-catalog [get]
func handleNPCCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" {
		methodNotAllowed(w, "GET")
		return
	}
	entries, version := npcCatalog()
	if entries == nil {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "catalog_unavailable", "message": "The NPC catalog could not be read."})
		return
	}
	q := r.URL.Query()
	if key := strings.ToLower(strings.TrimSpace(q.Get("key"))); key != "" {
		var keys []string
		for _, e := range entries {
			if e.Key == key {
				species := nameSpecies(q.Get("species"))
				if species == "" {
					species = "human"
				}
				writeJSONStatus(w, http.StatusOK, map[string]interface{}{"version": version, "entry": e,
					"names": generateNames(species, 3, func(k int) int { return game.RollDie(k) - 1 }),
					"note":  "Rename them, keep what fits your town, and write the facts you keep into your campaign in your own words."})
				return
			}
			keys = append(keys, e.Key)
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "unknown_entry", "message": "No catalog entry has that key.", "keys": keys})
		return
	}
	shopType := strings.ToLower(strings.TrimSpace(q.Get("shop_type")))
	list := []map[string]interface{}{}
	for _, e := range entries {
		if shopType != "" && e.ShopType != shopType {
			continue
		}
		list = append(list, map[string]interface{}{"key": e.Key, "role": e.Role, "shop_type": e.ShopType, "stat_block": e.StatBlock,
			"starting_attitude": e.StartingAttitude})
	}
	writeJSONStatus(w, http.StatusOK, map[string]interface{}{"version": version, "entries": list,
		"use": "GET /api/universe/npc-catalog?key=blacksmith&species=Dwarf"})
}

// handleNPCPick godoc
// @Summary Pick an NPC from the catalog into the campaign (GM)
// @Description POST /api/campaigns/{id}/campaign/npcs/pick {"entry": "blacksmith", "name": "...", "species": "Dwarf"} makes a prepared NPC
// @Description (players don't see it until the GM sets it met) that is the GM's editable copy of the catalog entry: the role is its title,
// @Description the entry's playing notes its GM-only profile, and what it knows firsthand world facts it holds. Left out, name is suggested
// @Description by the name generator (species: one of the SRD species, default Human). starting_attitude comes back as a suggestion: set
// @Description it with POST /gm/attitude if you keep it. Send an Idempotency-Key header (new for each pick) so a retry makes one NPC.
// @Tags Campaigns
// @Accept json
// @Produce json
// @Param id path int true "Campaign ID"
// @Param Authorization header string true "Bearer <token>"
// @Body the entry and the NPC's name
// @Success 200 {object} map[string]interface{} "the NPC, the facts it knows and the suggested attitude"
// @Failure 404 {object} map[string]interface{} "unknown_entry, with the keys"
// @Router /campaigns/{id}/campaign/npcs/pick [post]
func handleNPCPick(w http.ResponseWriter, r *http.Request, campaignID int) {
	if _, ok := requireCampaignGM(w, r, campaignID, "pick an NPC from the catalog"); !ok {
		return
	}
	if r.Method != http.MethodPost {
		methodNotAllowed(w, "POST")
		return
	}
	var req struct {
		Entry   string `json:"entry"`   // the catalog entry's key (GET /api/universe/npc-catalog lists them)
		Name    string `json:"name"`    // the NPC's name (left out: a suggested one)
		Species string `json:"species"` // the species of the suggested name (default Human)
	}
	if !readRequest(w, r, &req) {
		return
	}
	entries, version := npcCatalog()
	if entries == nil {
		writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "catalog_unavailable", "message": "The NPC catalog could not be read. Nothing was added."})
		return
	}
	key := strings.ToLower(strings.TrimSpace(req.Entry))
	var entry *catalogEntry
	var keys []string
	for i := range entries {
		if entries[i].Key == key {
			entry = &entries[i]
		}
		keys = append(keys, entries[i].Key)
	}
	if entry == nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "unknown_entry", "message": "No catalog entry has that key. Nothing was added.", "keys": keys})
		return
	}
	name, suggested := strings.TrimSpace(req.Name), false
	if name == "" {
		species := "human"
		if strings.TrimSpace(req.Species) != "" {
			if species = nameSpecies(req.Species); species == "" {
				writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_species", "message": "species is one of the SRD species (Dragonborn, Dwarf, Elf, Gnome, Goliath, Halfling, Human, Orc, Tiefling). Nothing was added."})
				return
			}
		}
		names := generateNames(species, 1, func(k int) int { return game.RollDie(k) - 1 })
		if len(names) == 0 {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "no_name", "message": "No name could be suggested: send name. Nothing was added."})
			return
		}
		name, suggested = names[0], true
	}
	profile := map[string]interface{}{}
	b, _ := json.Marshal(entry)
	json.Unmarshal(b, &profile)
	delete(profile, "key")
	delete(profile, "role")
	delete(profile, "knows_firsthand") // these become world facts the NPC holds
	var knows []worldFactInput
	for _, k := range entry.KnowsFirsthand {
		about := []rune(k)
		if len(about) > 200 {
			about = about[:200]
		}
		knows = append(knows, worldFactInput{AboutKind: "other", About: string(about), Scope: "knows", Fact: k, Origin: "printed"})
	}
	npc, err := addCampaignNPCKnowing(campaignID, campaignNPC{Name: name, Title: entry.Role, Disposition: "unknown", State: npcPrepared,
		CatalogEntry: entry.Key, CatalogVersion: version, Extra: map[string]interface{}{"profile": profile}}, knows) // the one writer of NPCs
	if answerCampaignDocumentError(w, err) {
		return
	}
	reply := map[string]interface{}{"success": true, "npc": npc.entry(false), "knows": entry.KnowsFirsthand,
		"next": fmt.Sprintf("Edit it as yours with PUT /api/campaigns/%d/campaign/npcs/%s; set it met when the party meets it.", campaignID, npc.ID)}
	if suggested {
		reply["name_suggested"] = true
	}
	if entry.StartingAttitude != "" {
		reply["suggested_attitude"] = map[string]string{"attitude": entry.StartingAttitude,
			"set_it_with": fmt.Sprintf("POST /api/campaigns/%d/gm/attitude {\"npc\": %q, \"attitude\": %q}", campaignID, npc.ID, entry.StartingAttitude)}
	}
	writeJSONStatus(w, http.StatusOK, reply)
}
