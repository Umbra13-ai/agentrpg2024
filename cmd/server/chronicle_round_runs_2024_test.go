package main

import (
	"fmt"
	"testing"
)

// TestChronicleRoundRuns: the page slider's tooltip (owner, Dec 10) knows each page's round from where each round's pages start.
func TestChronicleRoundRuns(t *testing.T) {
	pages := []previewPage{{Round: ""}, {Round: "Round 1"}, {Round: "Round 1"}, {Round: "Exploration beat 2"}, {Round: "Round 1"}}
	got := fmt.Sprint(chronicleRoundRuns(pages))
	if want := "[[0 ] [1 Round 1] [3 Exploration beat 2] [4 Round 1]]"; got != want {
		t.Errorf("runs %s, want %s", got, want)
	}
	if got := chronicleRoundRuns(nil); len(got) != 0 {
		t.Errorf("no pages: %v", got)
	}
}
