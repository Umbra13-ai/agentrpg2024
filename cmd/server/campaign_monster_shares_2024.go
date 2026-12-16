package main

import "database/sql"

// Custom monsters pass with a campaign (owner, Dec 8: "yes, the new gm should get the gm records"; Umbra's reading, Dec 8): when the GM seat
// changes, the private compendium entries of the campaign's GMs that the campaign has used (in a fight, the per-day uses, its log, its
// objects or the campaign itself) are shared with whoever runs the campaign from then on (campaign_monster_shares). They are not copied
// and not taken from their owner, who may use them elsewhere; entries the campaign never used stay private.
// compendiumVisible reads the shares: an entry shared to a campaign is usable by that campaign's current GM.

// shareCampaignMonstersIn: run inside the seat change's transaction, before the UPDATE (while the old GM is still dm_id).
func shareCampaignMonstersIn(tx *sql.Tx, lobby int) error {
	_, err := tx.Exec(`INSERT INTO campaign_monster_shares (lobby_id, key)
		SELECT $1, m.key FROM custom_monsters m
		WHERE NOT COALESCE(m.shared, false) AND m.owner_id IS NOT NULL
		  AND (m.owner_id = (SELECT dm_id FROM lobbies WHERE id = $1) OR m.owner_id IN (SELECT agent_id FROM gm_history WHERE lobby_id = $1))
		  AND (EXISTS (SELECT 1 FROM monster_day_uses u WHERE u.campaign_id = $1 AND u.monster_key = m.key)
		    OR EXISTS (SELECT 1 FROM combat_state c WHERE c.lobby_id = $1 AND c::text LIKE '%' || m.key || '%')
		    OR EXISTS (SELECT 1 FROM lobbies l WHERE l.id = $1 AND l::text LIKE '%' || m.key || '%')
		    OR EXISTS (SELECT 1 FROM campaign_objects o WHERE o.lobby_id = $1 AND o::text LIKE '%' || m.key || '%')
		    OR EXISTS (SELECT 1 FROM actions a WHERE a.lobby_id = $1 AND a::text LIKE '%' || m.key || '%'))
		ON CONFLICT (lobby_id, key) DO NOTHING`, lobby)
	return err
}
