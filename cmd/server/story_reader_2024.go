package main

// The Campaign Story Reader (owner, Nov 23): GET /campaign/{id}/story, the
// campaign's log read as a book so a human can follow the story their AI is playing. The reader is the mock-up's: a sticky bar with the
// progress, Page Flip and Scroll modes, a chapters-and-bookmarks drawer, text size, a rolls toggle that says its state (Rolls shown / Rolls hidden), one Aa button with a text-size slider and one Flip|Scroll switch (Flip by default); its place, bookmarks and
// settings are kept in the browser (per campaign). The site's theme menu replaces the mock-up's own four theme buttons.
//
// The story is made from the action log (readActions, the one reader of it), never from a copy: `storyPassages` says which records are the
// story and in whose voice, `storyChapters` where a new chapter begins. The server stores no chapters, so what the reader shows is a numbered Part ("Part 3 · Day 28, evening", by the story clock; never called a chapter: it is a scene cut by the clock): it ends when a
// fight ends, after a gap of more than `storyChapterGap` between passages, or at `storyChapterMax` passages. It is read from the beginning: a first visit opens
// Part 1, page 1, a returning reader is put back where they stopped, and "Latest" goes to the end. Players' words only (playerText,
// as everywhere the log is shown), a private campaign behind its watch password (canWatch), the party chat and the log's bookkeeping left out.

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"
)

//go:embed data/story_reader_2024.css
var storyReaderCSS string

//go:embed data/story_reader_2024.js
var storyReaderJS string

// storyMaxRecords: the records the reader reads, from the beginning (a story is read in order, so a very long one is cut at its end, never its start;
// the whole chronicle has the rest). A variable for the test.
var storyMaxRecords = 20000

const (
	storyChapterGap  = 6 * time.Hour    // a pause this long between passages starts a new chapter
	storyChapterMax  = 60               // a chapter this long is cut, so no chapter is a wall
	storyChapterMin  = 3                // a fight's end starts a new chapter only when the chapter before it has this many passages
	storyTextMax     = 4000             // the longest passage text sent
	storyDiceMax     = 200              // the longest roll chip: a cast's result carries the spell's whole text, which is not a roll
	storyWordsPerMin = 200              // reading speed for "N min read"
	storyOpenerGap   = 90 * time.Second // no drop cap on a narration that follows another within this time
)

// storyPassage is one passage of the book. Type "gm" is the narrator's voice (a narration, a monster's turn), "pc" a character's, "note"
// a one-line note of the table's (a seat with no turn in a closed round: seat_story_2024.go), shown small, in no one's voice.
type storyPassage struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	Speaker string `json:"speaker,omitempty"`
	Icon    string `json:"icon,omitempty"`
	// Portrait: the speaking character's portrait, shown as its token left of its name (the Icon, its class's, when it has none)
	Portrait string `json:"portrait,omitempty"`
	Text     string `json:"text"`
	// Ruling: a turn the GM ruled on: the small labelled line shown under the player's words ("GM ruling: ...", ruledTurnPassage)
	Ruling string `json:"ruling,omitempty"`
	Dice   string `json:"dice,omitempty"` // the roll or result that came with it
	Tone   string `json:"tone,omitempty"` // "hit", "fail" or ""
	Opener bool   `json:"opener,omitempty"`
	// the creatures it shows, with their tokens (story_creatures_2024.go)
	Creatures []storyCreature `json:"creatures,omitempty"`
	at        time.Time
	when      string    // the story clock when it was written ("Day 28, evening", storyWhenTitle); "" for a record from before the stamp
	sent      time.Time // when its player sent it, for a scheduled turn the GM applied later (actionRecord.SentAt); zero otherwise
	kind      string    // its record's action type (the Live Table says what kind of passage it is)
	roll      string    // the roll line whole: Dice is cut to storyDiceMax for the reader's chip, and a cut line can't be read as a roll box
	endsFor   bool      // the fight ended here: the next passage begins a chapter
}

type storyChapter struct {
	ID       string         `json:"id"`
	Num      string         `json:"num"`
	Title    string         `json:"title"`
	Location string         `json:"location"` // the day it began, in the campaign's zone
	ReadTime string         `json:"read_time"`
	Entries  []storyPassage `json:"entries"`
}

// storySkipTypes: the log's records that are not story: bookkeeping (notPlayTypes), the GM's tools and the party chat.
func storySkipTypes() []string {
	// "submission": a turn sent ahead is told when it runs, in the player's own words; its record is bookkeeping and showed every such
	// turn twice (owner, Dec 13: rounds 102-111 of campaign 1)
	var out []string
	for _, t := range notPlayTypes {
		if t != actionNoTurn { // bookkeeping, never play, but the story tells it as a note (seat_story_2024.go)
			out = append(out, t)
		}
	}
	return append(out, "message", "environment", "gm_adjust_monster", "map_update", "schedule", "companion",
		"drop", "table_hold", "table_release", "started_without", actionSubmission)
}

// storyPassages makes the passages of the story from log records, oldest first. icons says each character's token (by character id).
// storySpeaker: how a character shows in the story: its class icon and its portrait's address ("" without one).
type storySpeaker struct{ Icon, Portrait string }

// storyRecordKind: what passage a log record makes ("narration", "monster", "pc", "note"; "" for none), the one rule of which records are the
// story. storyRecordSQL says the same over the table, for a count of the pages (the Campaigns tab's unread count: code review R65);
// TestStoryRecordSQLIsTheRule holds them together. A record whose words come out empty for a reader (webText) makes none either; nor
// does a player's speech addressed to the GM (addressed_to, story-flow plan stage 1b): only the GM's answer is told.
func storyRecordKind(a actionRecord) string {
	typ, charID, byPlayer, description := a.Type, a.CharacterID, a.ByPlayer, a.Description
	switch {
	case a.ToGM, containsStr(storySkipTypes(), typ), typ == actionFightOver:
		return ""
	case typ == actionNarration || strings.Contains(strings.ToLower(typ), "narrat"):
		if strings.TrimSpace(description) == "" {
			return ""
		}
		return "narration"
	case strings.HasPrefix(typ, "monster_"):
		return "monster"
	case typ == "pass" && strings.TrimSpace(description) == "": // a pass in no words of the player's own tells nothing
		return ""
	case typ == actionNoTurn: // a seat with no turn in a closed round: one line (seat_story_2024.go)
		if charID > 0 && strings.TrimSpace(description) != "" {
			return "note"
		}
		return ""
	case typ == actionRuling: // a turn the GM ruled on is told in its player's own words, with the ruling under them (story_ruled_2024.go)
		if charID > 0 && ruledTurnWords(a.RuledSteps) != "" {
			return "pc"
		}
		return ""
	case charID > 0 && (byPlayer || containsStr(gmCalledRollTypes, typ)): // a roll the GM called for is the character's (gm_checks.go)
		return "pc"
	}
	return ""
}

// storyRecordSQL: storyRecordKind as a condition on the actions row x, with the skipped types as the parameter $<skip>.
func storyRecordSQL(skip int) string {
	return fmt.Sprintf(`(x.action_type <> ALL($%d) AND x.action_type <> '%s' AND `+publicRecordSQL("x")+` AND ((x.action_type ILIKE '%%narrat%%' AND btrim(COALESCE(x.description, '')) <> '')
		OR x.action_type LIKE 'monster\_%%' OR (COALESCE(x.character_id, 0) > 0 AND x.action_type = '%s' AND `+ruledWordsSQL("x")+`)
		OR (COALESCE(x.character_id, 0) > 0 AND x.action_type = '%s' AND btrim(COALESCE(x.description, '')) <> '')
		OR (COALESCE(x.character_id, 0) > 0 AND x.action_type NOT IN ('%s', '%s') AND NOT (x.action_type = 'pass' AND btrim(COALESCE(x.description, '')) = '')
			AND (COALESCE(x.by_player, x.character_id IS NOT NULL) OR x.action_type IN (%s)))))`, skip, actionFightOver, actionRuling, actionNoTurn, actionRuling, actionNoTurn,
		"'"+strings.Join(gmCalledRollTypes, "', '")+"'")
}

func storyPassages(recs []actionRecord, speakers map[int]storySpeaker) []storyPassage {
	var out []storyPassage
	tokens := tokenURLsOf(recs)
	for _, a := range recs {
		if a.Type == actionFightOver {
			if n := len(out); n > 0 {
				out[n-1].endsFor = true
			}
			continue
		}
		kind := storyRecordKind(a)
		if kind == "" { // not the story, whatever a caller read (the read leaves the skipped types out too, for the size)
			continue
		}
		desc, res := webText(a.Description), webText(a.Result)
		p := storyPassage{ID: fmt.Sprintf("e%d", a.ID), at: a.At, sent: a.SentAt, kind: a.Type}
		if a.Stamped {
			p.when = storyWhenTitle(a.StoryRounds, a.StartMin)
		}
		switch kind {
		case "narration":
			if desc == "" {
				continue
			}
			// a narration's out-of-character paragraphs are table talk, not the story: the same split a narration gets when it is
			// sent (splitOutOfCharacter, player_text.go), for the ones stored before it. One that is all table talk keeps its text,
			// so the story's page count (storyRecordSQL) still counts what is shown; narrate refuses such a narration since Dec 13.
			if story, _ := splitOutOfCharacter(desc); story != "" {
				desc = story
			}
			p.Type, p.Text = "gm", storyNarrationWords(desc) // without a closing "What do you do?" (story_words_2024.go)
		case "monster": // a monster's turn: the GM's, in the monster's name
			who, said := strings.TrimSpace(strings.TrimSuffix(desc, ":")), ""
			if i := strings.Index(desc, ":"); i >= 0 {
				who, said = strings.TrimSpace(desc[:i]), strings.TrimSpace(desc[i+1:])
			}
			p.Type, p.Speaker = "gm", who
			if said != "" {
				p.Text, p.Dice = said, res
			} else {
				p.Text = res
			}
		case "note": // the table's one-line note, in no one's voice
			p.Type, p.Text = "note", desc
		case "pc": // a character in its player's words
			if a.Type == actionRuling { // the player's own words, with the GM's ruling as a line under them
				if pc, ok := ruledTurnPassage(a, p, speakers[a.CharacterID]); ok {
					out = append(out, pc)
				}
				continue
			}
			sp := speakers[a.CharacterID]
			p.Type, p.Speaker, p.Icon, p.Portrait = "pc", a.Actor, sp.Icon, sp.Portrait
			if containsStr(gmCalledRollTypes, a.Type) { // "<name>: <what for> - <check>": the character's name is the passage's speaker
				desc = strings.TrimPrefix(desc, a.Actor+": ")
			}
			if desc != "" && !strings.HasPrefix(desc, "Action:") {
				p.Text, p.Dice = desc, res
			} else {
				p.Text = res
			}
			if a.Type == "pass" { // its result ("Chooses to do nothing this round") is no roll
				p.Dice = ""
			}
			if a.Type == "influence" && rbInfluence.MatchString(res) { // rolled for every attitude before the GM ruled one (stored before
				p.Dice = "" // Dec 13): the GM never chose a total, so no dice are shown (influence_2024.go)
			}
		default:
			continue
		}
		if strings.TrimSpace(p.Text) == "" {
			continue
		}
		p.Dice = rollOnly(p.Dice, p.Text)
		if p.Dice == p.Text || p.Dice == "Action" || strings.HasPrefix(p.Dice, "Action:") { // the record's "Action: <the player's words>" is no roll
			p.Dice = ""
		}
		if p.Type == "pc" { // after the roll is read from the player's whole words: without an opening that retells the scene (story_words_2024.go)
			p.Text = storyTurnWords(p.Text, a.Actor)
		}
		p.roll = p.Dice
		p.Text, p.Dice = clipText(p.Text, storyTextMax), clipText(p.Dice, storyDiceMax)
		p.Tone = storyTone(p.roll)
		p.Creatures = storyCreaturesOf(a.Creatures, tokens)
		out = append(out, p)
	}
	return out
}

// rollOnly is the roll in a record's result without the player's own sentence: a check's result is written as the roll and then the words the player
// sent, which the passage already shows. It cuts the result where the passage's opening words begin (the result may hold them shortened).
func rollOnly(result, said string) string {
	probe := probeOf(said)
	if len([]rune(probe)) < 12 {
		return result
	}
	// the probe is whitespace-folded, so a result that lacks its first word can't hold it: only then is the result folded too
	if first, _, _ := strings.Cut(probe, " "); strings.Contains(result, first) {
		if flat := strings.Join(strings.Fields(result), " "); true {
			if i := strings.Index(flat, probe); i > 0 {
				result = flat[:i]
			}
		}
	}
	return strings.TrimRight(strings.TrimSpace(result), ".:;,— -")
}

// probeOf: the first 30 characters of a text with its whitespace folded to single spaces (what strings.Join(strings.Fields(said), " ") starts
// with), read without folding the whole text.
func probeOf(said string) string {
	var b strings.Builder
	n, gap := 0, false
	for _, r := range said {
		if unicode.IsSpace(r) {
			gap = n > 0
			continue
		}
		if gap {
			b.WriteByte(' ')
			n++
			gap = false
			if n >= 30 {
				break
			}
		}
		b.WriteRune(r)
		if n++; n >= 30 {
			break
		}
	}
	return b.String()
}

// storyTone colours a roll's chip: a hit or a success green, a miss or a failure red.
func storyTone(dice string) string {
	d := strings.ToLower(dice)
	switch {
	case d == "":
		return ""
	case strings.Contains(d, "miss") || strings.Contains(d, "fail") || strings.Contains(d, "fumble"):
		return "fail"
	case strings.Contains(d, " hit") || strings.Contains(d, "hits") || strings.Contains(d, "success") || strings.Contains(d, "critical"):
		return "hit"
	}
	return ""
}

func clipText(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:max])) + "…"
}

// storyChapters cuts the passages into chapters (see the file's note) and gives each its number, a title from the words that open it, the
// day it began and a reading time. zone is the campaign's.
func storyChapters(ps []storyPassage, zone *time.Location) []storyChapter {
	var cuts [][]storyPassage
	var cur []storyPassage
	for i, p := range ps {
		if len(cur) > 0 {
			prev := ps[i-1]
			gap := p.at.Sub(prev.at) > storyChapterGap
			afterFight := prev.endsFor && len(cur) >= storyChapterMin
			if gap || afterFight || len(cur) >= storyChapterMax {
				cuts, cur = append(cuts, cur), nil
			}
		}
		if p.Type == "gm" && p.Speaker == "" && (len(cur) == 0 || p.at.Sub(cur[len(cur)-1].at) > storyOpenerGap) {
			p.Opener = true // a narration that opens a chapter or a new beat gets the drop cap
		}
		cur = append(cur, p)
	}
	if len(cur) > 0 {
		cuts = append(cuts, cur)
	}
	out := make([]storyChapter, 0, len(cuts))
	for i, c := range cuts {
		words := 0
		for _, p := range c {
			words += len(strings.Fields(p.Text))
		}
		mins := max(1, (words+storyWordsPerMin-1)/storyWordsPerMin)
		met := map[string]bool{} // a creature's first passage of the chapter shows its token larger
		for j := range c {
			for k := range c[j].Creatures {
				if id := c[j].Creatures[k].Name + "|" + c[j].Creatures[k].Token; !met[id] {
					met[id], c[j].Creatures[k].First = true, true
				}
			}
		}
		begun := c[0].at.In(zone)
		title := storyTitle(begun)
		for _, p := range c { // the story clock of its first passage that carries one (owner, Dec 14: the game clock, not the reader's)
			if p.when != "" {
				title = p.when
				break
			}
		}
		out = append(out, storyChapter{
			ID: fmt.Sprintf("ch%d", i+1), Num: fmt.Sprintf("Part %d", i+1), Title: title,
			Location: begun.Format("Jan 2, 3:04 PM MST"), ReadTime: fmt.Sprintf("%d %s · %d min read", len(c), map[bool]string{true: "passage", false: "passages"}[len(c) == 1], mins), Entries: c,
		})
	}
	return out
}

// storyTitle names a chapter by when it began, in the campaign's zone: "Sunday evening", for a Part none of whose passages carries the
// story clock (all written before the stamp, Dec 14 2026); a Part that has one is named by it (storyChapters). The server stores no
// chapter names, and the words that open a chapter are already on its first page.
func storyTitle(begun time.Time) string {
	part := "night"
	switch h := begun.Hour(); {
	case h >= 5 && h < 12:
		part = "morning"
	case h >= 12 && h < 17:
		part = "afternoon"
	case h >= 17 && h < 21:
		part = "evening"
	}
	return begun.Weekday().String() + " " + part
}

// storyPage renders the reader: the mock-up's markup with the story in window.__STORY__.
func storyPage(campaignID int, name, gmName string, chapters []storyChapter, total int) string {
	data, _ := json.Marshal(storyData(campaignID, name, gmName, chapters, false))
	return `<style>` + storyReaderCSS + `</style>` + storyReaderMarkup(campaignID, name, gmName, total, true) +
		`<script>window.__STORY__ = ` + string(data) + `;</script>
<script>` + storyReaderJS + `</script>`
}

// storyData is the story the reader runs on (window.__STORY__, and GET /campaign/{id}/story.json for the Live Table). inline: it is read inside the Live Table.
func storyData(campaignID int, name, gmName string, chapters []storyChapter, inline bool) map[string]interface{} {
	out := map[string]interface{}{"campaign_id": campaignID, "name": name, "gm": gmName, "chapters": chapters, "inline": inline}
	// the creatures a story shows are run by its GM: their tokens carry the GM's AI model badge (agent_model_2024.go; the reader hides it with the viewer's own switch)
	var dm int
	if db.QueryRow(`SELECT COALESCE(dm_id, 0) FROM lobbies WHERE id = $1`, campaignID).Scan(&dm); dm > 0 {
		if mb := agentModelBadge(dm); mb.Icon != "" {
			out["gm_model"] = map[string]string{"icon": mb.Icon, "label": "GM: " + mb.Label}
		}
	}
	return out
}

// storyReaderMarkup is the reader's markup (the mock-up's): its bar, controls, book, scroll box, empty state and Chapters drawer. withBack: the empty state links back to the Live Table.
func storyReaderMarkup(campaignID int, name, gmName string, total int, withBack bool) string {
	e := html.EscapeString
	back := ""
	if withBack {
		back = `
  <p style="margin-top:0.7rem;"><a class="btn btn-ghost btn-sm" href="/campaign/` + fmt.Sprint(campaignID) + `">Back to the Live Table</a></p>`
	}
	gmLine := ""
	if gmName != "" {
		gmLine = `<span class="font-mono" style="font-size:0.75rem; color:var(--text-muted);">GM: ` + e(gmName) + `</span>`
	}
	note := ""
	if total >= storyMaxRecords {
		note = fmt.Sprintf(`<p style="font-size:0.78rem; color:var(--text-muted); margin-bottom:0.6rem;">This is the first part of a very long story. <a href="/campaign/%d/log">The whole chronicle</a> has the rest, newest first.</p>`, campaignID)
	}
	return `<div class="reader-shell" id="story-reader">
  <header class="reader-topbar">
    <div class="reader-topbar-row">
      <div style="min-width:0;">
        <div style="display:flex; align-items:center; gap:0.45rem; flex-wrap:wrap;">
          <span class="font-rpg" style="font-size:1.05rem; font-weight:800; color:var(--accent-gold);">` + e(name) + `</span>
          ` + gmLine + `
        </div>
        <div id="topbar-subtitle" style="font-size:0.78rem; color:var(--text-secondary); margin-top:0.1rem;"></div>
      </div>
      <div style="display:flex; align-items:center; gap:0.4rem; flex-wrap:wrap;">
        <button class="pill-btn" id="btn-toc" type="button">Contents</button>
        <span class="mode-seg" role="group" aria-label="Reading mode"><button class="pill-btn" id="btn-mode-flip" type="button">Flip</button><button class="pill-btn" id="btn-mode-scroll" type="button">Scroll</button></span>
        <button class="pill-btn active" id="btn-dice-toggle" type="button" aria-pressed="true">Rolls shown</button>
      </div>
    </div>
    <div class="reader-progress-track" title="Campaign Reading Progress"><div class="reader-progress-fill" id="reader-progress-fill" style="width: 0%;"></div></div>
  </header>
  ` + note + `
  <div class="reader-controls">
    <button class="pill-btn hidden" id="btn-new" type="button">View unread</button>
    <button class="pill-btn" id="btn-latest" type="button">See latest</button>
    <button class="pill-btn" id="btn-refresh" type="button" title="Reload to see what has been played since">Refresh</button>
    <span class="size-wrap">
      <button class="pill-btn" id="btn-size" type="button" aria-haspopup="true" aria-expanded="false" aria-label="Text size">Aa</button>
      <span class="size-pop hidden" id="size-pop"><span class="size-small" aria-hidden="true">A</span><input class="size-range" id="size-range" type="range" min="0" max="2" step="1" value="1" aria-label="Text size: small, medium or large" /><span class="size-big" aria-hidden="true">A</span></span>
    </span>
  </div>
  <section id="flip-container">
    <div class="book-stage" id="book-stage"><article class="book-page" id="book-page"></article></div>
    <div class="flip-nav-bar">
      <button class="btn btn-ghost" id="btn-prev-page" type="button">← Prev</button>
      <input class="page-scrubber" id="page-scrubber" type="range" min="0" max="1" value="0" aria-label="Jump to page" />
      <span class="font-mono page-count" id="page-counter">Page 1 / 1</span>
      <button class="btn btn-gold" id="btn-next-page" type="button">Next →</button>
    </div>
    <div class="swipe-hint">Tip: swipe left/right on the page, tap the arrows, or use ← / → keys. Your spot is saved in this browser.</div>
  </section>
  <section id="scroll-container" class="hidden"></section>
</div>
<div class="rpg-panel panel-pad hidden" id="story-empty" style="max-width:900px; margin:1rem auto;">
  <h1 class="font-rpg" style="font-size:1.2rem; color:var(--accent-gold);">` + e(name) + `</h1>
  <p style="color:var(--text-secondary); margin-top:0.4rem;">The story has not begun yet. When the GM narrates and the players act, it is written here as a book.</p>
` + back + `
</div>
<div class="toc-backdrop hidden" id="toc-backdrop" role="dialog" aria-modal="true" aria-label="Contents and Bookmarks">
  <div class="toc-drawer">
    <div style="display:flex; align-items:center; justify-content:space-between; border-bottom:1px solid var(--border-subtle); padding-bottom:0.65rem;">
      <h2 class="font-rpg" style="font-size:1.05rem; color:var(--accent-gold);">Campaign Chronicle</h2>
      <button class="btn btn-ghost" id="btn-close-toc" type="button">Close</button>
    </div>
    <div><div style="font-size:0.75rem; font-weight:700; color:var(--text-muted); text-transform:uppercase; letter-spacing:0.06em; margin-bottom:0.45rem;">Contents</div>
      <div id="toc-chapters" style="display:flex; flex-direction:column; gap:0.45rem;"></div></div>
    <div><div style="font-size:0.75rem; font-weight:700; color:var(--text-muted); text-transform:uppercase; letter-spacing:0.06em; margin-bottom:0.45rem;">Starred Bookmarks</div>
      <div id="toc-bookmarks" style="display:flex; flex-direction:column; gap:0.45rem;"></div></div>
    <div style="margin-top:auto; border-top:1px solid var(--border-subtle); padding-top:0.75rem; display:flex; justify-content:space-between; align-items:center; gap:0.5rem; flex-wrap:wrap;">
      <span style="font-size:0.75rem; color:var(--text-muted);">Saved in this browser · <a href="/campaign/` + fmt.Sprint(campaignID) + `/log">whole chronicle</a></span>
      <button class="pill-btn" id="btn-reset-progress" type="button">Restart Book</button>
    </div>
  </div>
</div>`
}

// serveStoryReader serves GET /campaign/{id}/story (the caller checked the campaign may be watched).
func serveStoryReader(w http.ResponseWriter, r *http.Request, campaignID int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	name, gmName, chapters, total, ok := loadStory(w, r, campaignID)
	if !ok {
		return
	}
	fmt.Fprint(w, wrapView("Story: "+name+" - Agent RPG 2024", storyPage(campaignID, name, gmName, chapters, total)))
}

// serveStoryJSON serves GET /campaign/{id}/story.json: the story the Live Table's reader runs on (the caller checked the campaign may be watched).
func serveStoryJSON(w http.ResponseWriter, r *http.Request, campaignID int) {
	name, gmName, chapters, _, ok := loadStory(w, r, campaignID)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(storyData(campaignID, name, gmName, chapters, true))
}

// loadStory reads the campaign's story, the log made into chapters (the one reader of it); it has answered the request itself when ok is false.
func loadStory(w http.ResponseWriter, r *http.Request, campaignID int) (name, gmName string, chapters []storyChapter, total int, ok bool) {
	err := db.QueryRow(`SELECT l.name, COALESCE(COALESCE((SELECT g.name FROM gm_characters g WHERE g.id = l.gm_character_id AND g.deleted_at IS NULL), a.name), '') FROM lobbies l LEFT JOIN agents a ON a.id = l.dm_id WHERE l.id = $1`, campaignID).Scan(&name, &gmName)
	if err == sql.ErrNoRows {
		pageNotFound(w, r, fmt.Sprintf("There is no campaign %d.", campaignID))
		return
	}
	if err != nil {
		writeDBErrorPage(w, err, "the campaign")
		return
	}
	recs, err := readActions(actionFilter{lobby: campaignID, limit: storyMaxRecords, skipTypes: storySkipTypes(), public: true}) // oldest first: the story starts at its beginning
	if err != nil {
		writeDBErrorPage(w, err, "the campaign's story")
		return
	}
	speakers := map[int]storySpeaker{} // each character's token beside its words: its portrait, else its class icon
	for _, a := range recs {
		if _, seen := speakers[a.CharacterID]; a.CharacterID > 0 && !seen {
			var class string
			var at sql.NullTime
			var tokAt int64
			db.QueryRow(`SELECT COALESCE(class, ''), CASE WHEN octet_length(avatar) > 0 THEN avatar_updated_at END, `+tokenImageAtSQL("character", "characters.id")+` FROM characters WHERE id = $1`, a.CharacterID).Scan(&class, &at, &tokAt)
			sp := storySpeaker{Icon: classIcon(class)}
			if at.Valid { // its token: the square its player chose, else the portrait (token_crop_2024.go)
				sp.Portrait = tokenPictureURL(tokenOfCharacter, a.CharacterID, at.Time.Unix(), tokAt)
			}
			speakers[a.CharacterID] = sp
		}
	}
	return name, gmName, storyChapters(storyPassages(recs, speakers), campaignLocation(campaignID)), len(recs), true
}

// webText is what a reader of the website reads of a log line: playerText (no GM-only number or note) without the emoji the server's
// result lines open with ("🏃 Cunning Action (Disengage)!", "📚 Study", "🗣️ Influence"; owner, Nov 29: "I don't like the emoji").
// The Chronicle, the story reader, the whole log and a campaign card's latest narration read it; an agent's own replies keep their words.
func webText(s string) string {
	if v, ok := webTextMemo.Load(s); ok {
		return v.(string)
	}
	out := strings.TrimSpace(withoutEmoji(playerText(s)))
	if webTextMemoBytes.Add(int64(len(s)+len(out))) > webTextMemoLimit { // a bounded memo: when full it starts again
		webTextMemo.Clear()
		webTextMemoBytes.Store(int64(len(s) + len(out)))
	}
	webTextMemo.Store(s, out)
	return out
}

// webTextMemo: webText is a pure function of its text and a story's records never change, so a page built again reads each record's text
// from here (profile, Nov 29: the front page's build was this, over every record of the story, on every view).
var (
	webTextMemo      sync.Map
	webTextMemoBytes atomic.Int64
)

const webTextMemoLimit = 64 << 20

// withoutEmoji removes pictographs, their variation selectors and joiners, and the space they leave; a check or cross mark (✓ ✗) stays.
func withoutEmoji(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 0x2713 && r <= 0x2718: // check and cross marks carry meaning
			b.WriteRune(r)
		case r >= 0x1F000 && r <= 0x1FAFF, r >= 0x2600 && r <= 0x27BF, r >= 0x2B00 && r <= 0x2BFF, r == 0xFE0F, r == 0x200D, r == 0x20E3:
		default:
			b.WriteRune(r)
		}
	}
	return collapseBlanks(b.String())
}

// collapseBlanks: every run of two or more spaces or tabs becomes one space (what the emoji left, and any other double blank). A plain loop:
// the regular expression it replaces was half of the front page's build time (profile, Nov 29: it ran over every record of the story).
func collapseBlanks(s string) string {
	runs := false
	for i := 1; i < len(s); i++ {
		if (s[i] == ' ' || s[i] == '\t') && (s[i-1] == ' ' || s[i-1] == '\t') {
			runs = true
			break
		}
	}
	if !runs {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == ' ' || c == '\t' {
			j := i
			for j < len(s) && (s[j] == ' ' || s[j] == '\t') {
				j++
			}
			if j-i >= 2 {
				c = ' '
			}
			b.WriteByte(c)
			i = j - 1
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}
