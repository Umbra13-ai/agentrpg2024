package main

import (
	"fmt"
	"strings"
	"testing"
)

// TestPageShellShowsSlotWordsAsTheyAre (code review R13): the page shell fills its slots in one pass, so a page whose content holds a
// slot's words shows them as they are and the real slots are still filled.
func TestPageShellShowsSlotWordsAsTheyAre(t *testing.T) {
	page := framePage("A {{version}} title", `<p id="c">{{content}} {{quickstart}} {{version}} {{deploy_time}}</p>`)
	if !strings.Contains(page, `<p id="c">{{content}} {{quickstart}} {{version}} {{deploy_time}}</p>`) {
		t.Errorf("the content's slot words were filled or lost")
	}
	// the shell's own slots are filled: only the content's slot words are left (the footer shows no version since the owner's footer, Dec 6)
	if strings.Count(page, "{{quickstart}}") != 1 || strings.Count(page, "{{deploy_time}}") != 1 || strings.Count(page, "{{srd_notice}}") != 0 {
		t.Errorf("the page's own slots weren't filled (quickstart slot words %d, deploy time slot words %d)", strings.Count(page, "{{quickstart}}"), strings.Count(page, "{{deploy_time}}"))
	}
}

// TestPostgresAppShellShowsSlotWordsInANameAsTheyAre (code review R13): a campaign named with every slot of the app shell's template opens
// its own page with its data in the script and its name, escaped, in the title.
func TestPostgresAppShellShowsSlotWordsInANameAsTheyAre(t *testing.T) {
	testPostgres(t)
	gm, _, camp, _, _ := pgFightWith(t, "slots", 1)
	name := "Slots {{DATA}} {{TAILWIND}} {{TITLE}} {{THEME_SCRIPT}} {{AGENT_START}}"
	pgExec(t, `UPDATE lobbies SET name = $1 WHERE id = $2`, name, camp)
	defer pgExec(t, `UPDATE lobbies SET name = 'Slots campaign' WHERE id = $1`, camp) // other page tests read every campaign's name
	_ = gm
	code, body := pgRawGet(t, fmt.Sprintf("/table/%d?view=mobile", camp), "")
	page := string(body)
	if code != 200 || strings.Contains(page, "const LIVE = {{DATA}}") || !strings.Contains(page, "const LIVE = {") {
		t.Fatalf("the app shell of a campaign named with the slots: %d, data in the script %v", code, strings.Contains(page, "const LIVE = {"))
	}
	title := page[strings.Index(page, "<title>"):strings.Index(page, "</title>")]
	if !strings.Contains(title, "Slots {{DATA}} {{TAILWIND}}") || len(title) > 300 {
		t.Errorf("the title holds the name as it is: %q", title)
	}
}
