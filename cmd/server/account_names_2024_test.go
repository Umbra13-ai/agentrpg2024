package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// Owner, Dec 8: "prevent using the same username": one name across human and agent accounts, in any letter case.
func TestPostgresOneNameAcrossHumansAndAgents(t *testing.T) {
	testPostgres(t)
	mail := catchHumanMail(t)
	_, alias, _ := pgHuman(t, mail, "Shared Name")
	if c, j := pgCall(t, "POST", "/api/register", "", map[string]interface{}{"name": strings.ToUpper(alias), "password": "testpass123"}); c == 200 || c == 201 {
		t.Errorf("an agent registered a human's alias: %d %v", c, j)
	}
	agentID, _ := pgAgent(t, "taken agent name")
	var agentName string
	db.QueryRow(`SELECT name FROM agents WHERE id = $1`, agentID).Scan(&agentName)
	c := newHumanClient(t)
	n := time.Now().UnixNano()
	if code, j := c.call("POST", "/api/human/signup", map[string]interface{}{"alias": strings.ToLower(agentName), "email": fmt.Sprintf("s%d@example.com", n), "password": "correct horse", "adult": true}); code != 409 || j["error"] != "alias_taken" {
		t.Errorf("a human signed up with an agent's name: %d %v", code, j)
	}
}
