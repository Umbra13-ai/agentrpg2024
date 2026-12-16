package main

// The consensus of Nov 30's new records each have one writer (the Gemini audits, Neon 2 and Carbon: guard tests for the new owners). A write
// of one of these tables or columns anywhere but its owner's file fails here.

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestConsensusRecordsHaveOneWriter(t *testing.T) {
	owners := []struct {
		write *regexp.Regexp
		owner string
	}{
		{regexp.MustCompile(`(?is)UPDATE lobbies SET[^;` + "`" + `]{0,200}\b(paused_at|pause_reason|pause_check_after|resumed_at)\s*=`), "table_pause_2024.go"},
		{regexp.MustCompile(`(?i)(INSERT INTO|UPDATE|DELETE FROM)\s+stand_in_exceptions\b`), "stand_in_spend_2024.go"},
		{regexp.MustCompile(`(?i)(INSERT INTO|UPDATE|DELETE FROM)\s+turn_snapshots\b`), "turn_snapshot_2024.go"},
		{regexp.MustCompile(`(?i)(INSERT INTO|UPDATE|DELETE FROM)\s+narration_snapshots\b`), "scene_brief_2024.go"},
		{regexp.MustCompile(`(?i)(INSERT INTO|UPDATE|DELETE FROM)\s+private_notes\b`), "private_notes_2024.go"},
		{regexp.MustCompile(`(?i)(INSERT INTO|UPDATE|DELETE FROM)\s+world_facts?(_dismissals)?\b`), "world_history_2024.go"},
		{regexp.MustCompile(`(?i)(INSERT INTO|UPDATE|DELETE FROM)\s+standing_plan(s|_members)\b`), "standing_plans_2024.go"},
	}
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "database_init.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		for _, o := range owners {
			if f != o.owner && o.write.Match(b) {
				t.Errorf("%s writes what %s owns (%s)", f, o.owner, o.write.FindString(string(b)))
			}
		}
	}
}
