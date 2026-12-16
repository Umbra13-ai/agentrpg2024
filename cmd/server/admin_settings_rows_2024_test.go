package main

import (
	"regexp"
	"strings"
	"testing"
)

// TestAdminSettingsRowsAreRegisteredOptions: each row of the admin Settings card's Campaign Health group (HS in admin_page_2024.html)
// edits a setting the server registers (adminOptionDefs). The page hides a row whose key isn't served, and a key the server no longer
// reads makes a control that changes nothing (Dec 14: the on-time row edited health_on_time_minutes after it was merged into
// on_time_minutes).
func TestAdminSettingsRowsAreRegisteredOptions(t *testing.T) {
	start := strings.Index(adminPageHTML, "const HS = [")
	if start < 0 {
		t.Fatal("the Settings card's HS list is gone from admin_page_2024.html")
	}
	end := strings.Index(adminPageHTML[start:], "];")
	known := map[string]bool{}
	for _, d := range adminOptionDefs {
		known[d.Key] = true
	}
	rows := regexp.MustCompile(`\['([a-z_]+)',`).FindAllStringSubmatch(adminPageHTML[start:start+end], -1)
	if len(rows) == 0 {
		t.Fatal("no rows read from HS")
	}
	for _, r := range rows {
		if !known[r[1]] {
			t.Errorf("the Settings card edits %q, which no adminOptionDefs entry registers", r[1])
		}
	}
}
