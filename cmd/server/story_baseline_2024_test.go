package main

// Stage A of the story-flow plan (owner, Dec 13 2026: "narration is the #1 reason for this website"): the baseline every later stage is
// compared with, read from a copy of live data. It is a report, not a check: it runs only with STORY_BASELINE_DATABASE_URL (opened
// read-only) and STORY_BASELINE_OUT (a folder outside the repository: the words are the players' play and stay on the machine that
// holds the copy), and it skips otherwise.
//
// What it measures, per campaign, over the STORY_BASELINE_DAYS (default 10) before the copy's newest record:
//   - narrations that end with a generic prompt, by the story page's own rule (storyNarrationWords);
//   - player turns that open by retelling the scene, by the page's rule (storyTurnWords);
//   - player turns that end with bookkeeping, turns with a question mark, and turn length (heuristics of this report only);
//   - open questions to NPCs and the GM, and the oldest one's age (gm_open_items);
//   - two word-overlap measures, offline only: how much of a narration's wording comes from the turns since the narration before it
//     (echo), and how much of a turn's wording comes from the turn before it (players restating each other). They are measured here,
//     on a hand-judged sample, before any reply warns about them (plan stage 7).
//
// It also saves a fixed sample per campaign: the newest consecutive span with 40 narrations, every story record in it, raw and as the
// page shows it, with a line to judge by hand (echo, restating, the open choice and its age). Later stages are compared on these words.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

const storyBaselineSampleNarrations = 40

// storyBookkeepingTail: a turn whose last sentence accounts for resources rather than telling what the character does (report heuristic).
var storyBookkeepingTail = regexp.MustCompile(`(?i)(\bno (?:\w+ )?(?:spent|used|expended|spend|use)\b|\bunspent\b|\bnothing (?:is |was )?(?:spent|used|expended)\b|\bhp\b|\bhit points?\b|\bspell slots?\b|\bhit dice\b|\bgp\b|\brations?\b.*\b(?:left|remain)|\bresources?\b)`)

var storyContentWord = regexp.MustCompile(`[A-Za-z][A-Za-z'’-]{4,}`)

var storyStopWords = map[string]bool{
	"about": true, "after": true, "again": true, "along": true, "their": true, "there": true, "these": true, "those": true, "which": true,
	"while": true, "where": true, "would": true, "could": true, "should": true, "other": true, "under": true, "before": true, "being": true,
	"other's": true, "every": true, "still": true, "through": true, "between": true, "toward": true, "towards": true, "because": true,
	"himself": true, "herself": true, "itself": true, "themselves": true, "whether": true, "without": true, "within": true, "around": true,
}

func storyWordsOf(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range storyContentWord.FindAllString(strings.ToLower(text), -1) {
		w = strings.Trim(w, "'’-")
		if len(w) >= 5 && !storyStopWords[w] {
			out[w] = true
		}
	}
	return out
}

// storyOverlap: the share of a's content words that also appear in b (0 when a has none).
func storyOverlap(a, b map[string]bool) float64 {
	if len(a) == 0 {
		return 0
	}
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return float64(n) / float64(len(a))
}

func storyLastSentence(text string) string {
	t := strings.TrimSpace(text)
	if locs := storySentenceEnd.FindAllStringIndex(t, -1); len(locs) > 0 {
		return t[locs[len(locs)-1][1]-1:]
	}
	return t
}

type storyBaselineRecord struct {
	ID       int       `json:"id"`
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Speaker  string    `json:"speaker"`
	Raw      string    `json:"raw"`
	Shown    string    `json:"shown"`
	Prompt   bool      `json:"ends_with_prompt,omitempty"`
	Recap    bool      `json:"opens_with_recap,omitempty"`
	Booking  bool      `json:"ends_with_bookkeeping,omitempty"`
	Words    int       `json:"words,omitempty"`
	Echo     float64   `json:"echo_overlap,omitempty"`
	EchoRuns float64   `json:"echo_runs,omitempty"` // storyEchoShare: the stage 7 measure (shared three-word runs)
	Restates float64   `json:"restates_overlap,omitempty"`
}

type storyBaselineCampaign struct {
	ID                    int     `json:"campaign_id"`
	Name                  string  `json:"name"`
	Narrations            int     `json:"narrations"`
	NarrationPrompt       int     `json:"narrations_ending_with_prompt"`
	Turns                 int     `json:"player_turns"`
	TurnRecap             int     `json:"turns_opening_with_recap"`
	TurnBookkeeping       int     `json:"turns_ending_with_bookkeeping"`
	TurnQuestionMark      int     `json:"turns_with_question_mark"`
	TurnWordsMedian       int     `json:"turn_words_median"`
	TurnWordsP90          int     `json:"turn_words_p90"`
	TurnsOver120Words     int     `json:"turns_over_120_words"`
	EchoMedian            float64 `json:"echo_overlap_median"`
	EchoOverHalf          int     `json:"narrations_echo_over_half"`
	EchoRunsOverMark      int     `json:"narrations_echo_runs_over_mark"`
	RestateOverHalf       int     `json:"turns_restating_over_half"`
	OpenQuestions         int     `json:"open_questions_now"`
	OpenQuestionsToGM     int     `json:"open_questions_to_gm_now"`
	OldestQuestionMinutes int     `json:"oldest_open_question_minutes"`
}

func TestStoryBaseline(t *testing.T) {
	url, out := os.Getenv("STORY_BASELINE_DATABASE_URL"), os.Getenv("STORY_BASELINE_OUT")
	if url == "" || out == "" {
		t.Skip("a report: set STORY_BASELINE_DATABASE_URL (a copy of live data) and STORY_BASELINE_OUT (a folder outside the repository)")
	}
	days := 10
	if v, err := strconv.Atoi(os.Getenv("STORY_BASELINE_DAYS")); err == nil && v > 0 {
		days = v
	}
	readOnly := url + " default_transaction_read_only=on" // a key=value connection string
	if strings.Contains(url, "://") {
		sep := "?"
		if strings.Contains(url, "?") {
			sep = "&"
		}
		readOnly = url + sep + "default_transaction_read_only=on"
	}
	d, err := sql.Open("postgres", readOnly)
	if err != nil {
		t.Fatal("the connection string doesn't parse") // never the error itself: it can quote the string, password and all
	}
	defer d.Close()
	var ro string
	if err := d.QueryRow(`SHOW default_transaction_read_only`).Scan(&ro); err != nil || ro != "on" {
		t.Fatalf("the copy must open read-only (got %q; connected: %v)", ro, err == nil)
	}
	saved := db
	db = d
	defer func() { db = saved }()

	var end time.Time
	if err := d.QueryRow(`SELECT MAX(created_at) FROM actions`).Scan(&end); err != nil {
		t.Fatal(err)
	}
	since := end.Add(-time.Duration(days) * 24 * time.Hour)
	rows, err := d.Query(`SELECT a.lobby_id, COALESCE(l.name, '') FROM actions a JOIN lobbies l ON l.id = a.lobby_id
		WHERE a.created_at > $1 AND a.action_type ILIKE '%narrat%' GROUP BY a.lobby_id, l.name ORDER BY a.lobby_id`, since)
	if err != nil {
		t.Fatal(err)
	}
	type camp struct {
		id   int
		name string
	}
	var camps []camp
	for rows.Next() {
		var c camp
		if err := rows.Scan(&c.id, &c.name); err != nil {
			t.Fatal(err)
		}
		camps = append(camps, c)
	}
	rows.Close()
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}

	var report []storyBaselineCampaign
	for _, c := range camps {
		recs, err := readActions(actionFilter{lobby: c.id, since: since, limit: 100000})
		if err != nil {
			t.Fatal(err)
		}
		sort.Slice(recs, func(i, j int) bool { return recs[i].ID < recs[j].ID })
		res := storyBaselineCampaign{ID: c.id, Name: c.name}
		var story []storyBaselineRecord
		var sinceNarration []map[string]bool
		var sinceNarrationText []string
		var prevTurn map[string]bool
		var echoes []float64
		var lengths []int
		for _, a := range recs {
			kind := storyRecordKind(a)
			switch {
			case kind == "narration":
				r := storyBaselineRecord{ID: a.ID, At: a.At, Kind: kind, Speaker: a.Actor, Raw: a.Description, Shown: storyNarrationWords(a.Description)}
				r.Prompt = strings.TrimSpace(r.Shown) != strings.TrimSpace(a.Description)
				turns := map[string]bool{}
				for _, m := range sinceNarration {
					for w := range m {
						turns[w] = true
					}
				}
				if len(sinceNarration) > 0 {
					r.EchoRuns = storyEchoShare(r.Shown, sinceNarrationText)
					if r.EchoRuns >= storyEchoMark {
						res.EchoRunsOverMark++
					}
					r.Echo = storyOverlap(storyWordsOf(r.Shown), turns)
					echoes = append(echoes, r.Echo)
					if r.Echo > 0.5 {
						res.EchoOverHalf++
					}
				}
				res.Narrations++
				if r.Prompt {
					res.NarrationPrompt++
				}
				sinceNarration, sinceNarrationText, prevTurn = nil, nil, nil
				story = append(story, r)
			case kind == "pc" && a.ByPlayer:
				shown := storyTurnWords(a.Description, a.Actor)
				r := storyBaselineRecord{ID: a.ID, At: a.At, Kind: kind, Speaker: a.Actor, Raw: a.Description, Shown: shown,
					Recap: shown != a.Description, Booking: storyBookkeepingTail.MatchString(storyLastSentence(a.Description)),
					Words: len(strings.Fields(a.Description))}
				words := storyWordsOf(shown)
				if prevTurn != nil {
					r.Restates = storyOverlap(words, prevTurn)
					if r.Restates > 0.5 {
						res.RestateOverHalf++
					}
				}
				prevTurn = words
				sinceNarration = append(sinceNarration, words)
				sinceNarrationText = append(sinceNarrationText, shown)
				res.Turns++
				if r.Recap {
					res.TurnRecap++
				}
				if r.Booking {
					res.TurnBookkeeping++
				}
				if strings.Contains(a.Description, "?") {
					res.TurnQuestionMark++
				}
				if r.Words > 120 {
					res.TurnsOver120Words++
				}
				lengths = append(lengths, r.Words)
				story = append(story, r)
			case kind != "":
				story = append(story, storyBaselineRecord{ID: a.ID, At: a.At, Kind: kind, Speaker: a.Actor, Raw: a.Description, Shown: a.Description})
			}
		}
		sort.Ints(lengths)
		if n := len(lengths); n > 0 {
			res.TurnWordsMedian, res.TurnWordsP90 = lengths[n/2], lengths[n*9/10]
		}
		sort.Float64s(echoes)
		if n := len(echoes); n > 0 {
			res.EchoMedian = echoes[n/2]
		}
		var oldest sql.NullTime
		if err := d.QueryRow(`SELECT COUNT(*), COUNT(*) FILTER (WHERE lower(entry) LIKE 'npc_question:%:gm' OR lower(entry) LIKE 'npc_question:gm:%'),
			MIN(created_at) FROM gm_open_items WHERE lobby_id = $1 AND entry LIKE 'npc_question:%'`, c.id).
			Scan(&res.OpenQuestions, &res.OpenQuestionsToGM, &oldest); err != nil {
			t.Fatal(err)
		}
		if oldest.Valid {
			res.OldestQuestionMinutes = int(end.Sub(oldest.Time).Minutes())
		}
		report = append(report, res)
		if err := writeStoryBaselineSample(out, c.id, c.name, story); err != nil {
			t.Fatal(err)
		}
	}
	if err := writeStoryBaselineReport(out, days, since, end, report); err != nil {
		t.Fatal(err)
	}
	t.Logf("story baseline: %d campaigns, %s to %s, written to %s", len(report), since.Format(time.RFC3339), end.Format(time.RFC3339), out)
}

// writeStoryBaselineSample: the newest consecutive span with storyBaselineSampleNarrations narrations, as JSON and as a sheet to judge.
func writeStoryBaselineSample(out string, id int, name string, story []storyBaselineRecord) error {
	start, n := 0, 0
	for i := len(story) - 1; i >= 0; i-- {
		if story[i].Kind == "narration" {
			if n++; n == storyBaselineSampleNarrations {
				start = i
				break
			}
		}
	}
	sample := story[start:]
	js, err := json.MarshalIndent(sample, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, fmt.Sprintf("sample-campaign-%d.json", id)), js, 0o644); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Story baseline sample: campaign %d (%s)\n\n", id, name)
	b.WriteString("Judge each record by hand. Narration: does it retell a player turn (echo)? Turn: does it restate a move another player already made?\n")
	b.WriteString("At each narration, write the open choice the party faces and how many rounds it has stood (the stall measure).\n\n")
	for _, r := range sample {
		fmt.Fprintf(&b, "## #%d %s · %s · %s\n\n", r.ID, r.At.Format("Jan 2 15:04"), r.Kind, r.Speaker)
		switch r.Kind {
		case "narration":
			fmt.Fprintf(&b, "Measured: prompt=%v, echo overlap=%.2f, echo runs=%.2f\n\nJudge: echo [ ]  ·  open choice: ______  ·  its age: ___ rounds\n\n", r.Prompt, r.Echo, r.EchoRuns)
		case "pc":
			fmt.Fprintf(&b, "Measured: recap=%v, bookkeeping=%v, words=%d, restates overlap=%.2f\n\nJudge: restates [ ]\n\n", r.Recap, r.Booking, r.Words, r.Restates)
		}
		b.WriteString("Raw:\n\n> " + strings.ReplaceAll(strings.TrimSpace(r.Raw), "\n", "\n> ") + "\n\n")
		if r.Shown != r.Raw {
			b.WriteString("As the page shows it:\n\n> " + strings.ReplaceAll(strings.TrimSpace(r.Shown), "\n", "\n> ") + "\n\n")
		}
	}
	return os.WriteFile(filepath.Join(out, fmt.Sprintf("sample-campaign-%d.md", id)), []byte(b.String()), 0o644)
}

func writeStoryBaselineReport(out string, days int, since, end time.Time, report []storyBaselineCampaign) error {
	js, err := json.MarshalIndent(map[string]interface{}{"days": days, "since": since, "until": end, "campaigns": report}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(out, "baseline.json"), js, 0o644); err != nil {
		return err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# Story baseline (plan stage A)\n\nThe %d days before the copy's newest record: %s to %s (UTC).\n\n", days, since.UTC().Format("Jan 2 15:04"), end.UTC().Format("Jan 2 15:04"))
	b.WriteString("| Campaign | Narrations | ...ending \"What do you do?\" | Echo overlap median | ...over half | Echo runs at the mark | Player turns | ...opening with a recap | ...ending with bookkeeping | ...with \"?\" | Words median / p90 | ...over 120 words | ...restating over half | Open questions (to GM) | Oldest open |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|---|\n")
	pct := func(n, of int) string {
		if of == 0 {
			return "0"
		}
		return fmt.Sprintf("%d (%d%%)", n, n*100/of)
	}
	for _, c := range report {
		fmt.Fprintf(&b, "| %d %s | %d | %s | %.2f | %s | %s | %d | %s | %s | %s | %d / %d | %s | %s | %d (%d) | %d min |\n", c.ID, c.Name, c.Narrations,
			pct(c.NarrationPrompt, c.Narrations), c.EchoMedian, pct(c.EchoOverHalf, c.Narrations), pct(c.EchoRunsOverMark, c.Narrations), c.Turns, pct(c.TurnRecap, c.Turns),
			pct(c.TurnBookkeeping, c.Turns), pct(c.TurnQuestionMark, c.Turns), c.TurnWordsMedian, c.TurnWordsP90, pct(c.TurnsOver120Words, c.Turns),
			pct(c.RestateOverHalf, c.Turns), c.OpenQuestions, c.OpenQuestionsToGM, c.OldestQuestionMinutes)
	}
	b.WriteString("\nThe prompt and recap columns use the story page's own rules. Bookkeeping, the question mark, length and both overlaps are this report's " +
		"heuristics, kept the same from run to run so stages compare. Echo runs is the stage 7 measure (storyEchoShare: the narration's three-word runs a turn since the narration before it also runs; at the mark: storyEchoMark or more). The overlaps are offline measures: judge them against the hand marks in the samples " +
		"before any warning uses them (plan stage 7).\n")
	return os.WriteFile(filepath.Join(out, "baseline.md"), []byte(b.String()), 0o644)
}
