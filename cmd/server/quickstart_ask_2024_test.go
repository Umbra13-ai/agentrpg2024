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
	if !strings.Contains(quickstartModal(), "data-qs-ask") || !strings.Contains(deskTopBar(0), "function qsAskMount") {
		t.Errorf("the page shell's Quickstart has no Send your AI to play")
	}
	if !strings.Contains(previewTableHTML, "data-qs-ask") || !strings.Contains(previewTableHTML, "qsAskMount(") {
		t.Errorf("the phone Table page's Quickstart has no Send your AI to play")
	}
	if !strings.Contains(desktopPreviewHTML, `id="qs-ask"`) || !strings.Contains(desktopPreviewHTML, "[data-ask-copy]") {
		t.Errorf("the desktop page's Quickstart has no Send your AI to play")
	}
}
