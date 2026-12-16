package main

import "testing"

// TestStoryEchoShare (story-flow plan stage 7, Fennick): the echo measure fires on a seeded retelling of the turns and stays quiet on a
// seeded narration of the world, including a ruling that names the player's own nouns.
func TestStoryEchoShare(t *testing.T) {
	turns := []string{
		"I search the cellar door for hidden catches, running my fingers along the frame.",
		`Fennick asks the innkeeper: "Who rented the room above the stable last night?"`,
	}
	retelling := "Brisa searches the cellar door for hidden catches, running her fingers along the frame, while Fennick asks the innkeeper who rented the room above the stable last night."
	world := "The cellar door holds fast. Behind it something heavy drags across stone, then stops. The innkeeper wipes the same mug for the third time and won't meet anyone's eye."
	if s := storyEchoShare(retelling, turns); s < storyEchoMark {
		t.Errorf("a retelling: %.2f, want at least %.2f", s, storyEchoMark)
	}
	if s := storyEchoShare(world, turns); s >= storyEchoMark {
		t.Errorf("a narration of the world: %.2f, want under %.2f", s, storyEchoMark)
	}
	if s := storyEchoShare(world, nil); s != 0 {
		t.Errorf("no turns before it: %.2f", s)
	}
	if s := storyEchoShare("It holds.", turns); s != 0 {
		t.Errorf("a narration under three words a run: %.2f", s)
	}
}
