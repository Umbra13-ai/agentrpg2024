package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// A column the editors refuse because "nothing reads it" (editorWhereInstead) is named in no SQL outside the schema: if code starts
// reading one again, its note is wrong and an editor would refuse a value the game uses.
func TestNoCodeReadsAColumnTheEditorsCallUnread(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	var unread []string
	for col, note := range editorWhereInstead {
		if strings.HasPrefix(note, "nothing reads it") {
			unread = append(unread, col)
		}
	}
	if len(unread) == 0 {
		t.Fatal("no column is noted as unread: the test reads nothing")
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "database_init.go" || f == "admin_2024.go" {
			continue // the schema, and the notes themselves
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for n, line := range strings.Split(string(src), "\n") {
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}
			for _, col := range unread {
				// the server's SQL names a characters column bare; "col" in double quotes is a reply's JSON key and d.col a page
				// script's, neither of them the column (a table alias, c.col, is not caught)
				if regexp.MustCompile(`(^|[^".\w])` + col + `($|[^"\w])`).MatchString(line) {
					t.Errorf("%s:%d reads %s, which the editors refuse as unread: %s", f, n+1, col, strings.TrimSpace(line))
				}
			}
		}
	}
}

// The editors refuse a once-a-turn column with where the use is kept, on the GM's editor and the admin's.
func TestPostgresEditorsRefuseTheOldTurnUseColumns(t *testing.T) {
	testPostgres(t)
	gm, _, camp, chars, _ := pgFightWith(t, "turncols", 1)
	id := chars[0]
	c, j := pgCall(t, "POST", "/api/gm/update-character", gm, map[string]interface{}{"campaign_id": camp, "character_id": id, "set": map[string]interface{}{"sneak_attack_used": false}})
	if msg, _ := j["message"].(string); c != 400 || !strings.Contains(msg, "turn_uses") {
		t.Errorf("GM edit of sneak_attack_used: %d %v (want 400 naming turn_uses)", c, j)
	}
	if _, err := adminSet("characters", "character", id, map[string]interface{}{"stun_used": false}, "test"); err == nil || !strings.Contains(err.Error(), "turn_uses") {
		t.Errorf("admin edit of stun_used: %v (want a refusal naming turn_uses)", err)
	}
}
