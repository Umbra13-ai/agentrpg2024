package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPostgresEditorsRecordAClassResourceSpend (I-ALDEN-3): the GM's update-character and the admin page write what a character has expended
// through the resources owner (setSpentField), so the sheet's class_resources read the spend back; class_resources itself, which the sheet works
// out from class_resources_used, is refused by both with the field to change, never answered "changed"; a wrong value changes nothing.
func TestPostgresEditorsRecordAClassResourceSpend(t *testing.T) {
	testPostgres(t)
	gm, toks, camp, chars, _ := pgFightWith(t, "spent", 1)
	tok, id := toks[0], chars[0]
	if _, err := adminSet("characters", "character", id, map[string]interface{}{"class": "bard"}, "test: a bard"); err != nil {
		t.Fatalf("make a bard: %v", err)
	}
	inspiration := func() (current, max int) {
		t.Helper()
		c, j := pgCall(t, "GET", fmt.Sprintf("/api/characters/%d", id), tok, nil)
		if c != 200 {
			t.Fatalf("sheet: %d %v", c, j)
		}
		list, _ := j["class_resources"].([]interface{})
		for _, x := range list {
			if m, _ := x.(map[string]interface{}); m != nil && m["key"] == "bardic_inspiration" {
				return asInt(m["current"]), asInt(m["max"])
			}
		}
		t.Fatalf("no Bardic Inspiration on the sheet: %v", j["class_resources"])
		return
	}
	cur, max := inspiration()
	if cur != max || max < 1 {
		t.Fatalf("a fresh bard: %d of %d", cur, max)
	}
	gmSet := func(set map[string]interface{}) (int, map[string]interface{}) {
		return pgCall(t, "POST", "/api/gm/update-character", gm, map[string]interface{}{"campaign_id": camp, "character_id": id, "set": set})
	}
	// the derived field: refused with the field to change, nothing written
	if c, j := gmSet(map[string]interface{}{"class_resources": []map[string]interface{}{{"key": "bardic_inspiration", "current": max - 1, "max": max}}}); c != 400 ||
		j["error"] != "invalid_field" || !strings.Contains(fmt.Sprint(j["message"]), "class_resources_used") {
		t.Errorf("GM writes class_resources: %d %v", c, j)
	}
	if _, err := adminSet("characters", "character", id, map[string]interface{}{"class_resources": map[string]interface{}{}}, "test"); err == nil || !strings.Contains(err.Error(), "class_resources_used") {
		t.Errorf("admin writes class_resources: %v", err)
	}
	// the spend, through the resources owner: the sheet reads it back
	if c, j := gmSet(map[string]interface{}{"class_resources_used": map[string]interface{}{"bardic_inspiration": 1}}); c != 200 {
		t.Fatalf("GM records one use: %d %v", c, j)
	}
	if cur, _ := inspiration(); cur != max-1 {
		t.Errorf("after the GM recorded one use: %d of %d", cur, max)
	}
	if _, err := adminSet("characters", "character", id, map[string]interface{}{"class_resources_used": map[string]interface{}{"bardic_inspiration": max}}, "test"); err != nil {
		t.Fatalf("admin records every use: %v", err)
	}
	if cur, _ := inspiration(); cur != 0 {
		t.Errorf("after the admin recorded every use: %d of %d", cur, max)
	}
	// a wrong value changes nothing
	if c, j := gmSet(map[string]interface{}{"class_resources_used": map[string]interface{}{"bardic_inspiration": -1}}); c != 400 {
		t.Errorf("a negative count: %d %v", c, j)
	}
	if c, j := gmSet(map[string]interface{}{"class_resources_used": []int{1}}); c != 400 {
		t.Errorf("a list: %d %v", c, j)
	}
	if cur, _ := inspiration(); cur != 0 {
		t.Errorf("a refused write changed the count: %d", cur)
	}
}
