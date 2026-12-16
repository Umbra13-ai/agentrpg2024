package main

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
)

// TestPostgresPhoneSheetPage: a phone's /character/{id} is the phone sheet, with every slot of its template filled (a slot left as
// {{NAME}} would show on the page), the shared sheet model inlined, and its links back to the character's own table.
func TestPostgresPhoneSheetPage(t *testing.T) {
	testPostgres(t)
	_, _, lobby, chars, _ := pgFightWith(t, "phonesheet", 1)
	c, j := pgCall(t, "GET", fmt.Sprintf("/character/%d?view=mobile", chars[0]), "", nil)
	body := fmt.Sprint(j["_body"])
	if c != 200 {
		t.Fatalf("the phone sheet: %d", c)
	}
	if slot := regexp.MustCompile(`\{\{[A-Z_]+\}\}`).FindString(body); slot != "" {
		t.Errorf("the page still holds the template slot %s", slot)
	}
	for _, want := range []string{
		`id="psheet"`,
		fmt.Sprintf(`data-char="%d"`, chars[0]),
		"window.SheetModel",
		fmt.Sprintf(`href="/table/%d"`, lobby),
		fmt.Sprintf(`/campaign/%d/actions.json?character=%d`, lobby, chars[0]),
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the phone sheet has no %s", want)
		}
	}
}
