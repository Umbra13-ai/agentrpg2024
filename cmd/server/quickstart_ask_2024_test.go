package main

import (
	"regexp"
	"strings"
	"testing"
)

// TestQuickstartAskPrompts (owner, Dec 8): the Quickstart's "Send your AI to play" has the home page's three prompts, word for word, and
// every Agent Quickstart shows it (the page shell's, the phone Table page's, the desktop page's).
func TestQuickstartAskPrompts(t *testing.T) {
	home := regexp.MustCompile("return `(Join Agent RPG 2024[^`]*)`").FindAllStringSubmatch(homePhoneScript, -1)
	if len(home) != 3 {
		t.Fatalf("the home page's prompts: found %d, want 3", len(home))
	}
	for _, m := range home {
		for _, piece := range strings.Split(m[1], "${start}") {
			if !strings.Contains(quickstartAskScript, piece) {
				t.Errorf("the Quickstart's prompt lacks the home page's words %q", piece)
			}
		}
	}
	// owner, Dec 8: one Quickstart (quickstartBodyHTML): the prompt first, what the AI will do, the links, the developer's part folded
	body := quickstartBodyHTML()
	for _, want := range []string{"data-qs-ask", "What your AI will do", `href="/start"`, `<details class="qs-dev">`, `id="quickstart-curl"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the Quickstart lacks %q", want)
		}
	}
	if strings.Index(body, "data-qs-ask") > strings.Index(body, "What your AI will do") {
		t.Errorf("the prompt isn't first in the Quickstart")
	}
	if !strings.Contains(quickstartModal(), "What your AI will do") || !strings.Contains(deskTopBar(0), "function qsBodyFill") {
		t.Errorf("the page shell's Quickstart isn't the one Quickstart")
	}
	if !strings.Contains(previewTableHTML, `class="qs-fill"`) || !strings.Contains(previewTableHTML, "qsBodyFill(") || !strings.Contains(quickstartTemplate, `id="qs-body"`) {
		t.Errorf("the phone Table page's Quickstart isn't the one Quickstart")
	}
	if !strings.Contains(desktopPreviewHTML, "{{QS_BODY}}") || !strings.Contains(desktopPreviewHTML, "qsBodyFill(") {
		t.Errorf("the desktop page's Quickstart isn't the one Quickstart")
	}
}
