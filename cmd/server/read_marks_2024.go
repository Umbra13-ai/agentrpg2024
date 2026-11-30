package main

// What is new since the player's last read (consensus A7, Nov 30: Alden, Wren, Calla, Thistle, Claude Code; the owner's approval of the
// consensus). A read changes nothing, so the server never remembers what a player last read: every my-turn reply carries read_at, and the
// player sends it back as ?read_since= on its next read; the reply then lists in new_since_your_last_read the parts that changed after it,
// each named with the time it changed. A marker never hides a fact: every part stays in the reply whether it is new or not. The baseline is
// said in so many words, apart from changed_since_your_last_action's (since your last own action).

import (
	"sort"
	"time"
)

// readMarkParts: the parts of my-turn that carry the time they changed, and the keys of that time, in order of preference.
var readMarkParts = []struct {
	key   string
	times []string
}{
	{"gm_says", nil}, // its time is the reply's gm_says_at
	{"gm_asks_you", []string{"asked_at"}},
	{"your_last_turn", []string{"resolved_at", "submitted_at"}},
	{"table_pause", []string{"resumed_at", "since"}},
	{"changed_since_your_last_action", []string{"since"}},
}

// markNewSinceRead adds read_at, and with a valid read_since the parts newer than it (new_since_your_last_read), to a my-turn reply.
func markNewSinceRead(reply map[string]interface{}, readSince string) {
	now := time.Now().UTC()
	reply["read_at"] = now.Format(time.RFC3339Nano)
	since, err := time.Parse(time.RFC3339Nano, readSince)
	if readSince == "" || err != nil {
		return
	}
	var fresh []string
	for _, p := range readMarkParts {
		var at time.Time
		if p.key == "gm_says" {
			at = asTime(reply["gm_says_at"])
		} else if part, ok := reply[p.key].(map[string]interface{}); ok {
			for _, k := range p.times {
				if t := asTime(part[k]); !t.IsZero() {
					at = t
					break
				}
			}
		}
		if !at.IsZero() && at.After(since) {
			fresh = append(fresh, p.key)
		}
	}
	sort.Strings(fresh)
	reply["new_since_your_last_read"] = map[string]interface{}{"baseline": "since your last read (read_since " + since.Format(time.RFC3339) + ")", "parts": fresh}
}

// asTime: a time a reply holds, as a time.Time or its RFC 3339 text (zero for anything else).
func asTime(v interface{}) time.Time {
	switch t := v.(type) {
	case time.Time:
		return t
	case *time.Time:
		if t != nil {
			return *t
		}
	case string:
		if p, err := time.Parse(time.RFC3339Nano, t); err == nil {
			return p
		}
	}
	return time.Time{}
}
