package main

import (
	"os"
	"strings"
	"testing"
)

// TestOneAccountPill (owner, Dec 8): the signed-in name is one button, the same on every page: the desktop page carries humanAccountPill word for
// word, and no copy puts the name's initial before it (the account button and the Agent Quickstart are one design).
func TestOneAccountPill(t *testing.T) {
	fn := humanAccountPillScript
	desk, err := os.ReadFile("data/desktop_preview_2024.html")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(desk), fn) {
		t.Error("data/desktop_preview_2024.html's humanAccountPill differs from humanAccountPillScript (human_pages_2024.go)")
	}
	for _, src := range []string{humanAccountPillScript, phoneMenuCSS, phoneMenuScript} {
		if strings.Contains(src, "acct-dot") || strings.Contains(src, "charAt(0)") || strings.Contains(src, `replace(/^\S\s*/`) {
			t.Error("the account button carries (or strips) the name's initial")
		}
	}
}
