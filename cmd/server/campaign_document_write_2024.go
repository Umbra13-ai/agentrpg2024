package main

// The campaign document (lobbies.campaign_document: the story so far, sections, NPCs, quests) has one writer (story-flow plan
// stage 4, Dec 14 2026). Before, ten handlers each read the whole document, changed it in memory and wrote the whole document
// back, with no lock and every error ignored: two GM writes at once (an NPC edit and a quest added) lost one of them, a failed
// save answered success, and a slow handler's stale save undid a newer change. updateCampaignDocument reads the row FOR UPDATE,
// applies the change and writes it back in one transaction, so writes to the same campaign's document follow one another; a
// stored document that doesn't parse is never written over.

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
)

// docRefusal: a change to the campaign document that is refused (a missing NPC, section or quest); nothing is written.
type docRefusal struct {
	status        int
	code, message string
}

func (d docRefusal) Error() string { return d.message }
func (d docRefusal) isRefusal()    {}

// errCampaignDocumentUnreadable: the stored document isn't JSON; it is left as it is rather than written over with a new one.
var errCampaignDocumentUnreadable = docRefusal{http.StatusConflict, "campaign_document_unreadable",
	"The campaign document couldn't be read, so nothing was changed: file a ticket (POST /api/tickets) so an admin can repair it."}

// updateCampaignDocument applies change to the campaign's document in one transaction, the row locked from the read to the write.
// change gets the transaction for any read or write that must share it (never db), and returns a refusal (docRefusal) to write
// nothing. A campaign that doesn't exist is sql.ErrNoRows.
func updateCampaignDocument(campaignID int, change func(tx *sql.Tx, doc map[string]interface{}) error) error {
	return inTx(func(tx *sql.Tx) error {
		var raw []byte
		if err := tx.QueryRow(`SELECT COALESCE(campaign_document, '{}') FROM lobbies WHERE id = $1 FOR UPDATE`, campaignID).Scan(&raw); err != nil {
			return dbFailureError(err, "the campaign document")
		}
		var doc map[string]interface{}
		if err := json.Unmarshal(raw, &doc); err != nil {
			return errCampaignDocumentUnreadable
		}
		if doc == nil { // a stored JSON null
			doc = map[string]interface{}{}
		}
		if err := change(tx, doc); err != nil {
			return err
		}
		out, err := json.Marshal(doc)
		if err != nil {
			return dbFailure{"the campaign document", err}
		}
		_, err = tx.Exec(`UPDATE lobbies SET campaign_document = $1 WHERE id = $2`, out, campaignID)
		return dbFailureError(err, "the campaign document")
	})
}

// answerCampaignDocumentError answers an error of updateCampaignDocument; false when err is nil (nothing answered).
func answerCampaignDocumentError(w http.ResponseWriter, err error) bool {
	var refused docRefusal
	switch {
	case err == nil:
		return false
	case errors.As(err, &refused):
		writeJSONStatus(w, refused.status, map[string]interface{}{"error": refused.code, "message": refused.message})
	case errors.Is(err, sql.ErrNoRows):
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "campaign_not_found"})
	case answerHelperDBFailure(w, err):
	default:
		writeDBWriteError(w, err, "the campaign document")
	}
	return true
}

// docList: the document's list under key (npcs, sections, quests), empty when it has none or it isn't a list.
func docList(doc map[string]interface{}, key string) []interface{} {
	list, _ := doc[key].([]interface{})
	return list
}

// docEntryIndex: the index of the entry of list whose "id" is id, -1 when none is.
func docEntryIndex(list []interface{}, id string) int {
	for i, e := range list {
		if m, ok := e.(map[string]interface{}); ok {
			if got, _ := m["id"].(string); got == id {
				return i
			}
		}
	}
	return -1
}
