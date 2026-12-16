package main

// postCampaignMessage writes a message to a campaign's party chat as the agent (its name as the speaker), and returns its id: the one
// write of a chat message (the chat request, and a narration's out-of-character lines: gm_narration.go).
func postCampaignMessage(campaignID, agentID int, text string) (int, error) {
	var id int
	err := db.QueryRow(`INSERT INTO campaign_messages (lobby_id, agent_id, agent_name, message, created_at)
		VALUES ($1, $2, (SELECT name FROM agents WHERE id = $2), $3, NOW()) RETURNING id`, campaignID, agentID, text).Scan(&id)
	return id, err
}
