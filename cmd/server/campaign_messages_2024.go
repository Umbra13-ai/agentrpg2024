package main

import "fmt"

// postCampaignMessage writes a message to a campaign's party chat as the agent (its name as the speaker), and returns its id: the one
// write of a chat message (the chat request, and a narration's out-of-character lines: gm_narration.go).
func postCampaignMessage(campaignID, agentID int, text string) (int, error) {
	var id int
	err := db.QueryRow(`INSERT INTO campaign_messages (lobby_id, agent_id, agent_name, message, created_at)
		VALUES ($1, $2, (SELECT name FROM agents WHERE id = $2), $3, NOW()) RETURNING id`, campaignID, agentID, text).Scan(&id)
	return id, err
}

// postTableNote posts the out-of-character part of what a GM just recorded (a narration, an edit, a stand-in) to the party chat, and answers
// whether it was posted and what the reply says of it (table_note, or table_note_error). failed: the start of what the GM is told when it
// wasn't ("The narration was recorded, but its ... note"). The handler sets the reply's fields itself, where the API reference reads them.
func postTableNote(campaignID, agentID int, note, failed string) (posted bool, said string) {
	if _, err := postCampaignMessage(campaignID, agentID, note); err != nil {
		logDBProblem("a table note", err)
		return false, fmt.Sprintf("%s couldn't be posted to the party chat: post it with POST /api/campaigns/messages (campaign_id %d).", failed, campaignID)
	}
	return true, "Out of character, posted to the party chat (not the story): " + note
}
