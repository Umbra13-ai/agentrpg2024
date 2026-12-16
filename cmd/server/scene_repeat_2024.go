package main

import (
	"fmt"
	"log"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Repeated checks: a nudge for the GM to move the scene on (ticket #8, filed Dec 3 from campaign 1, where a lone figure shadowed the
// caravan for about ten in-game hours and nearly every beat was a Perception search with the same answer). A hint only: nothing in the
// game changes, no player sees it, and the GM is free to ignore it.
//
// The one owner:
//   - noteRepeatedCheck records each check (a player's Search, Study or Influence, and the GM's skill check) in scene_checks, then counts
//     the checks in the same campaign, with the same skill, in the last repeatWindow, whose words share at least one subject word with
//     this one ("the figure", "the caravan"). At repeatThreshold or more it returns the hint.
//   - The GM gets it as a GM notice (gm_notices_2024.go: private, read on gm/status, kept until acknowledged), at most once per skill per
//     campaign in repeatNoticeGap, and inline as "scene_hint" in the GM's own skill-check reply.
//   - GET gm/status carries the newest check's hint as "scene_hint" while it holds (sceneLoopHint, scene_hint_2024.go): this replaced the
//     Dec 3 hint that counted the party's last actions by kind alone, which fired on checks about different things (Fennick, survey Dec 10).
//     No hint during a fight.
//   - The hint says why it fired (owner, Dec 9: never flag without saying why): the skill, how many checks and over how long, the words
//     they share, and each check (who, when, what they said).

const (
	repeatThreshold = 3
	repeatWindow    = 48 * time.Hour
	repeatNoticeGap = 6 * time.Hour
	repeatShown     = 6 // the checks listed in the hint, newest first
	sceneMovedOn    = 3 // gm/status drops the hint after this many other party actions since the last check
)

var repeatCtxTag = regexp.MustCompile(`\s*\[ctx [^\]]*\]`)

// repeatStopWords: words that say nothing about WHAT is being checked (verbs of looking, pronouns, filler).
var repeatStopWords = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`about above after again against along also another anything around back because been before behind
		being below beside between both carefully check checking closer closely come could does doing down each else even every
		from further gets give going have here into just keep keeps know last like listen listening look looking looks made make
		more most much must near nearby need never next once only other over perception perhaps quietly really search searching
		see seeing seek seems should since some something still study studying such sure take than that their them then there
		these they thing things this those through time toward towards trying under until upon very wait want watch watching
		were what when where whether which while will with within without would your yours again investigation insight
		influence persuasion intimidation deception survival nature arcana history religion medicine stealth athletics acrobatics
		skill check checks roll rolls the and for are any can our out see try`) {
		repeatStopWords[w] = true
	}
}

// repeatSubject: the words of a check's description that name what is being checked (lower case, 4+ letters, no stop words, a plural
// "figures" read as "figure"), sorted and without repeats, joined by spaces.
func repeatSubject(description string) string {
	seen := map[string]bool{}
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(description), func(r rune) bool { return !(r >= 'a' && r <= 'z') }) {
		if len(w) > 4 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = strings.TrimSuffix(w, "s")
		}
		if len(w) < 4 || repeatStopWords[w] || seen[w] {
			continue
		}
		seen[w] = true
		out = append(out, w)
	}
	sort.Strings(out)
	return strings.Join(out, " ")
}

// sharedWords: the words two subjects have in common.
func sharedWords(a, b string) []string {
	in := map[string]bool{}
	for _, w := range strings.Fields(a) {
		in[w] = true
	}
	var out []string
	for _, w := range strings.Fields(b) {
		if in[w] {
			out = append(out, w)
		}
	}
	return out
}

type repeatedCheck struct {
	Who, Said string
	At        time.Time
	Shared    []string
}

// noteRepeatedCheck records one check and returns the hint for the GM when the same check keeps coming back ("" otherwise). skill is the
// skill's slug ("perception"); description is what the player or the GM said the check was for. A database failure is logged and gives no
// hint: the check itself has already happened and is never undone by this.
func noteRepeatedCheck(lobbyID, charID int, skill, description string) string {
	skill = strings.ToLower(strings.TrimSpace(skill))
	description = repeatCtxTag.ReplaceAllString(description, "") // the server's own [ctx close_range=1] tags are not the player's words
	subject := repeatSubject(description)
	if lobbyID == 0 || skill == "" {
		return ""
	}
	said := strings.TrimSpace(description)
	if _, err := db.Exec(`INSERT INTO scene_checks (lobby_id, character_id, skill, subject, said) VALUES ($1, $2, $3, $4, $5)`,
		lobbyID, charID, skill, subject, shortText(said, 160)); err != nil {
		log.Printf("ERROR scene_checks insert (campaign %d): %v", lobbyID, err)
		handledDBError(err)
		return ""
	}
	if currentRound(lobbyID) > 0 {
		return "" // in a fight, the same check again and again is the fight (a hidden enemy searched for each turn), not a stuck scene
	}
	return repeatHintFor(lobbyID, skill, subject)
}

// repeatHintFor: the hint for the checks with this skill in the window that share a word with subject ("" under repeatThreshold).
func repeatHintFor(lobbyID int, skill, subject string) string {
	if subject == "" {
		return "" // nothing says what was checked: no way to tell it is the same thing
	}
	rows, err := db.Query(`SELECT COALESCE(c.name, 'the GM'), s.subject, s.said, s.created_at FROM scene_checks s
		LEFT JOIN characters c ON c.id = s.character_id
		WHERE s.lobby_id = $1 AND s.skill = $2 AND s.created_at > now() - make_interval(secs => $3)
		ORDER BY s.created_at DESC, s.id DESC LIMIT 50`, lobbyID, skill, repeatWindow.Seconds())
	if err != nil {
		log.Printf("ERROR scene_checks read (campaign %d): %v", lobbyID, err)
		handledDBError(err)
		return ""
	}
	defer rows.Close()
	var same []repeatedCheck
	common := map[string]int{}
	for rows.Next() {
		var rc repeatedCheck
		var subj string
		if err := rows.Scan(&rc.Who, &subj, &rc.Said, &rc.At); err != nil {
			handledDBError(err)
			return ""
		}
		if rc.Shared = sharedWords(subject, subj); len(rc.Shared) == 0 {
			continue
		}
		for _, w := range rc.Shared {
			common[w]++
		}
		same = append(same, rc)
	}
	if rows.Err() != nil || len(same) < repeatThreshold {
		return ""
	}
	return repeatHintText(skill, same, common)
}

// repeatHintText: the hint, saying why it fired.
func repeatHintText(skill string, same []repeatedCheck, common map[string]int) string {
	var words []string
	for w, n := range common {
		if n >= 2 {
			words = append(words, w)
		}
	}
	sort.Slice(words, func(i, j int) bool {
		if common[words[i]] != common[words[j]] {
			return common[words[i]] > common[words[j]]
		}
		return words[i] < words[j]
	})
	if len(words) > 4 {
		words = words[:4]
	}
	span := previewAgo(same[len(same)-1].At)
	var list []string
	for i, rc := range same {
		if i == repeatShown {
			list = append(list, fmt.Sprintf("and %d earlier", len(same)-repeatShown))
			break
		}
		said := rc.Said
		if said == "" {
			said = "(no description)"
		}
		list = append(list, fmt.Sprintf("%s, %s: \"%s\"", rc.Who, previewAgo(rc.At), said))
	}
	about := ""
	if len(words) > 0 {
		about = " about the same thing (the words they share: " + strings.Join(words, ", ") + ")"
	}
	return fmt.Sprintf("Scene hint: %d %s checks%s since %s. %s. If the checks keep finding the same thing, consider moving the scene on: "+
		"have the NPC or creature act, reveal something new, give the players a clear choice, or tell them that more searching will not find more. "+
		"A hint only: nothing in the game changed.",
		len(same), titleSkill(skill), about, span, strings.Join(list, "; "))
}

// noteRepeatedCheckForGM records the check and, when it repeats, sends the GM the hint as a notice (at most once per skill per campaign in
// repeatNoticeGap). It returns the hint ("" when none) for a reply the GM itself receives.
func noteRepeatedCheckForGM(lobbyID, charID int, skill, description string) string {
	hint := noteRepeatedCheck(lobbyID, charID, skill, description)
	if hint == "" {
		return ""
	}
	res, err := db.Exec(`INSERT INTO scene_check_hints (lobby_id, skill) VALUES ($1, $2)
		ON CONFLICT (lobby_id, skill) DO UPDATE SET sent_at = now() WHERE scene_check_hints.sent_at < now() - make_interval(secs => $3)`,
		lobbyID, strings.ToLower(skill), repeatNoticeGap.Seconds())
	if err != nil {
		log.Printf("ERROR scene_check_hints (campaign %d): %v", lobbyID, err)
		handledDBError(err)
		return hint
	}
	if n, _ := res.RowsAffected(); n > 0 {
		addGMNotice(lobbyID, hint)
	}
	return hint
}

// shortText: s cut to at most n runes, with an ellipsis when cut.
func shortText(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
}

// sceneLoopHint: gm/status's scene_hint, the hint for the newest check in the window when it still holds ("" when none, or in a fight).
func sceneLoopHint(lobby int) string {
	if currentRound(lobby) > 0 {
		return ""
	}
	var skill, subject string
	var at time.Time
	if err := db.QueryRow(`SELECT skill, subject, created_at FROM scene_checks WHERE lobby_id = $1 AND created_at > now() - make_interval(secs => $2)
		ORDER BY created_at DESC, id DESC LIMIT 1`, lobby, repeatWindow.Seconds()).Scan(&skill, &subject, &at); err != nil {
		return ""
	}
	// the party has moved on: sceneMovedOn other game actions since that check (talk, passes and the round's own lines don't count)
	var since int
	db.QueryRow(`SELECT COUNT(*) FROM actions WHERE lobby_id = $1 AND character_id IS NOT NULL AND created_at > $2
		AND action_type NOT IN ('search', 'study', 'influence', 'skill_check', 'speak', 'pass', 'submission', 'time_request', 'ooc', 'note')`,
		lobby, at).Scan(&since)
	if since >= sceneMovedOn {
		return ""
	}
	return repeatHintFor(lobby, skill, subject)
}
