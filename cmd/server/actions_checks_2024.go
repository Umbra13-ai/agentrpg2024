package main

// The 2024 actions that are ability checks (SRD 5.2.1 Rules Glossary): Search (a Wisdom check: Insight, Medicine, Perception or
// Survival), Study (an Intelligence check: Arcana, History, Investigation, Nature or Religion) and Influence (Charisma: Deception,
// Intimidation, Performance or Persuasion; or Wisdom: Animal Handling). The skill is chosen from the player's description, the
// way the Search and Areas of Knowledge tables and the Influence Checks table pair skills with what is being done.
// Also the 2024 action names Magic (cast a spell or use a magic item or feature) and Utilize (use an object that needs an action).

import (
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/agentrpg/agentrpg/game"
)

type skillChoice struct {
	skill    string
	ability  string
	keywords []string
}

// The Search table: Insight (a creature's state of mind), Medicine (a creature's ailment or cause of death), Perception (a concealed
// creature or object), Survival (tracks or food). Perception is the default.
var searchSkills = []skillChoice{
	{"insight", "wis", []string{"insight", "state of mind", "mood", "lying", " lie", "intent", "motive", "body language", "sincere", "trust"}},
	{"medicine", "wis", []string{"medicine", "ailment", "illness", "disease", "wound", "injur", "cause of death", "what killed", "diagnos", "poisoned"}},
	{"survival", "wis", []string{"survival", "track", "trail", "forage", "food", "spoor", "footprint", "hunt for"}},
	{"perception", "wis", []string{"perception"}},
}

// The Areas of Knowledge table for the Study action. Investigation is the default (clues, traps, ciphers, riddles, gadgetry).
var studySkills = []skillChoice{
	{"arcana", "int", []string{"arcana", "spell", "magic", "eldritch", " rune", "sigil", "plane", "aberration", "construct", "elemental", "fey", "monstrosit", "enchant", "arcane"}},
	{"history", "int", []string{"history", "historic", "ancient", "civilization", " war", "battle of", "kingdom", "empire", "dynasty", "giant", "humanoid", "heraldry", "noble house"}},
	{"nature", "int", []string{"nature", "terrain", "flora", "plant", "weather", "beast", "animal", "dragon", "ooze", "fungus", "herb", "season"}},
	{"religion", "int", []string{"religion", "deity", " god", "goddess", "temple", " rite", "ritual", "holy symbol", "cult", "celestial", "fiend", "undead", "divine", "priest"}},
	{"investigation", "int", []string{"investigation", "investigate", "trap", "cipher", "riddle", "gadget", "mechanism", "clue", "deduce", "analyze"}},
}

// The Influence Checks table. Persuasion is the default.
var influenceSkills = []skillChoice{
	{"deception", "cha", []string{"deception", "deceive", " lie", "bluff", "trick", "con ", "disguise", "pretend", "mislead"}},
	{"intimidation", "cha", []string{"intimidat", "threat", "threaten", "scare", "menace", "cow ", "bully"}},
	{"performance", "cha", []string{"performance", "perform", "amuse", "entertain", "joke", "song", " sing ", "dance", "story"}},
	{"animal handling", "wis", []string{"animal handling", "coax", "calm the", "soothe", "beast", "animal", "horse", "dog", "monstrosity"}},
	{"persuasion", "cha", []string{"persuasion", "persuade", "convince", " ask", "plead", "negotiate", "reason with"}},
}

// socialCheck: an ability check to interact socially (SRD 5.2.1 Charmed, "Social Advantage"): a skill of the Influence Checks table
// (Animal Handling too), or a Charisma check with no skill.
func socialCheck(ability, skill string) bool {
	s := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(skill, "_", " ")))
	if s == "" {
		return checkIsCharisma(ability)
	}
	for _, c := range influenceSkills {
		if c.skill == s {
			return true
		}
	}
	return false
}

// pickSkill takes the first skill named outright in the description, then the first whose keywords appear, then the default.
// checkSkills: each check action's skills and its default (the SRD's Search and Areas of Knowledge tables, the Influence Checks table).
var checkSkills = map[string]struct {
	list []skillChoice
	def  string
}{
	"search":    {searchSkills, "perception"},
	"study":     {studySkills, "investigation"},
	"influence": {influenceSkills, "persuasion"},
}

// namedSkills: the skill a check action's request names (its skill field), set in handleAction for the action.
var namedSkills sync.Map

// anySkillChoice: the action table's row for a skill, else a row made from the Skills table (its ability: game.LookupSkill).
func anySkillChoice(list []skillChoice, sk game.Skill) skillChoice {
	for _, c := range list {
		if game.Key(c.skill) == game.Key(sk.Name) {
			return c
		}
	}
	return skillChoice{skill: sk.Name, ability: sk.Ability}
}

// checkSkillFor is the one choice of a check action's skill (feedback log 45: a question about a cult rolled Nature): the skill the
// player named (skill), else a skill named in the description, else the keyword that comes first in the description, else the default.
// It says how it chose. Any of the 18 skills may be named or described (owner, Nov 30, I-ALDEN-6: every character can make a check
// with any skill; proficiency only adds its bonus): the action's own table gives the keywords and the default, never a limit. A word
// that is no skill is refused (nothing spent).
func checkSkillFor(action, description, named string) (skillChoice, string, string) {
	t := checkSkills[action]
	if named != "" {
		sk, ok := game.LookupSkill(named)
		if !ok {
			return skillChoice{}, "", featureRefusal(titleSkill(action), fmt.Sprintf("%q isn't a skill (the skills: %s).", named, strings.Join(game.SkillNames(), ", ")))
		}
		return anySkillChoice(t.list, sk), "you named " + titleSkill(sk.Name), ""
	}
	d := " " + strings.ToLower(description) + " "
	for _, c := range t.list {
		if strings.Contains(d, c.skill) {
			return c, "your description names " + titleSkill(c.skill), ""
		}
	}
	for _, name := range game.SkillNames() { // a skill outside the action's table, named in the description
		if sk, ok := game.LookupSkill(name); ok && strings.Contains(d, " "+sk.Name) {
			return anySkillChoice(t.list, sk), "your description names " + titleSkill(sk.Name), ""
		}
	}
	best, at, word := skillChoice{}, -1, ""
	for _, c := range t.list {
		for _, k := range c.keywords {
			if i := strings.Index(d, k); i >= 0 && (at < 0 || i < at) {
				best, at, word = c, i, strings.TrimSpace(k)
			}
		}
	}
	if at >= 0 {
		return best, fmt.Sprintf("from %q in your description (name another with skill)", word), ""
	}
	for _, c := range t.list {
		if c.skill == t.def {
			return c, "the default (name another with skill)", ""
		}
	}
	return t.list[0], "the default", ""
}

// checkBonus is the one bonus of a character's ability check (fix plan phase 5, step 46, code review R17): the ability modifier, the
// Stone of Good Luck (every ability check) and, with a skill game.LookupSkill knows, proficiency (doubled by Expertise), else a Bard's
// Jack of All Trades (SRD 5.2.1: half the Proficiency Bonus on "an ability check that uses a skill proficiency you lack", never a check
// with no skill), Wild Shape's skill, the Thaumaturge or Magician bonus and the Gloves of Thievery; reliable says Reliable Talent applies
// (a skill the character is proficient in). A check with no skill (Initiative, a bare ability, a word that is no skill) gets no proficiency.
func checkBonus(charID int, class string, level int, skill string, abilityScore int) (mod, prof int, profNote string, reliable bool) {
	mod = game.Modifier(abilityScore)
	sk, known := game.LookupSkill(strings.ReplaceAll(skill, "_", " "))
	if !known {
		return mod + magicCheckBonus(charID), 0, "", false // Stone of Good Luck
	}
	skill = strings.ToLower(sk.Name)
	if f, ok := characterForm(charID); ok && !f.ownProficiencies() { // Polymorph, a curse's creature: the stat block's skill (creature_form_2024.go)
		if v, listed := wildShapeBeastMod(charID, skill); listed {
			return v, 0, "", false
		}
		return mod, 0, "", false
	}
	var wis int
	db.QueryRow("SELECT COALESCE(wis, 10) FROM characters WHERE id = $1", charID).Scan(&wis)
	proficient, expert := characterSkillProficiency(charID, skill) // the one proficiency reader
	switch {
	case expert:
		prof, profNote = game.ProficiencyBonus(level)*2, " (expertise)"
	case proficient:
		prof, profNote = game.ProficiencyBonus(level), " (proficient)"
	case game.HasClassFeature(class, level, "jack_of_all_trades"):
		prof, profNote = game.ProficiencyBonus(level)/2, " (Jack of All Trades)"
	}
	reliable = proficient && game.HasClassFeature(class, level, "reliable_talent")
	if v, ok := wildShapeBeastMod(charID, skill); ok && v > mod+prof {
		mod = v - prof // Wild Shape: the beast's skill modifier when it's higher
	}
	mod += orderSkillBonus(charID, skill, wis) // Thaumaturge / Magician (class_orders.go; playtest I-ALDEN-3)
	mod += magicCheckBonus(charID)             // Stone of Good Luck
	mod += glovesOfThievery(charID, skill)     // F165 (items_c5_2024.go)
	return
}

// toolCheckBonus is a tool check's bonus, built on checkBonus (SRD 5.2.1 Tools): the skill the check also uses, if any, as checkBonus
// gives it; proficiency with the tool adds the Proficiency Bonus (once: a skill's proficiency or Expertise already counts it, and it
// replaces Jack of All Trades); Reliable Talent applies with a skill or tool proficiency. toolProf says the character has the tool;
// toolAndSkill that it is proficient in both (the check owner's Advantage).
func toolCheckBonus(charID int, class string, level int, tool, skill string, abilityScore int) (mod, prof int, profNote string, reliable, toolProf, toolAndSkill bool) {
	mod, prof, profNote, reliable = checkBonus(charID, class, level, skill, abilityScore)
	var tools string
	db.QueryRow(`SELECT COALESCE(tool_proficiencies, '') FROM characters WHERE id = $1`, charID).Scan(&tools)
	toolProf = game.HasToolProficiency(game.ParseProficiencyList(tools), tool)
	skillProf := profNote == " (proficient)" || profNote == " (expertise)"
	toolAndSkill = toolProf && skillProf
	if toolProf && !skillProf {
		prof, profNote = game.ProficiencyBonus(level), " (proficient with the tool)"
	}
	reliable = reliable || (toolProf && game.HasClassFeature(class, level, "reliable_talent"))
	return
}

var (
	checkSightRe   = regexp.MustCompile(`\b(see|sees|seeing|look|looks|looking|spot|spots|spotting|watch|watches|watching|read|reads|reading|scan|scans|scanning|peer|peers|peering|observe|observes|glance|glances|eye|eyes|sight|visible|tracks)\b`)
	checkHearingRe = regexp.MustCompile(`\b(listen|listens|listening|hear|hears|hearing|sound|sounds|noise|noises|eavesdrop|eavesdrops|eavesdropping)\b`)
)

// checkSense: the sense a check's words say it relies on: "sight", "hearing", "either" (both named: one of them is enough) or "" (not said).
func checkSense(description string) string {
	d := strings.ToLower(description)
	sight, hearing := checkSightRe.MatchString(d), checkHearingRe.MatchString(d)
	switch {
	case sight && hearing:
		return "either"
	case sight:
		return "sight"
	case hearing:
		return "hearing"
	}
	return ""
}

// senseAutoFail: why a check that relies on the sense fails at once, or "": Blinded (or unable to see where it is: Darkness without the
// sense to see in it, a Heavily Obscured area) fails a check that requires sight, Deafened one that requires hearing (SRD 5.2.1 Blinded,
// Deafened, Heavily Obscured).
func senseAutoFail(lobby, charID int, sense string) string {
	cantSee := ""
	if hasCondition(charID, "blinded") {
		cantSee = "Blinded, it can't see"
	} else if lobby > 0 && (canSeeInLighting(charID, monsterLightingAt(lobby, charID)) == "blind" || heavilyObscuredAt(lobby, charID) && !blindsightReaches(lobby, charID, 5)) {
		cantSee = "it can't see where it is (Darkness or a Heavily Obscured area: effectively Blinded)"
	}
	cantHear := ""
	if hasCondition(charID, "deafened") {
		cantHear = "Deafened, it can't hear"
	}
	switch {
	case sense == "sight" && cantSee != "":
		return cantSee + ", and the check requires sight"
	case sense == "hearing" && cantHear != "":
		return cantHear + ", and the check requires hearing"
	case sense == "either" && cantSee != "" && cantHear != "":
		return cantSee + " and " + cantHear
	}
	return ""
}

// lightlyObscuredFor: what makes the character's surroundings Lightly Obscured to its sight, or "": Dim Light without Darkvision,
// Darkness seen as Dim Light with Darkvision, or a lightly obscuring area it stands in.
func lightlyObscuredFor(lobby, charID int) string {
	if lobby <= 0 {
		return ""
	}
	light := monsterLightingAt(lobby, charID)
	if canSeeInLighting(charID, light) == "dim" {
		if light == "darkness" {
			return "Darkness, seen as Dim Light with Darkvision (Lightly Obscured)"
		}
		return "Dim Light (Lightly Obscured)"
	}
	battle, hasMap := activeEncounterMap(lobby)
	for _, a := range obscuredAreas(lobby) {
		if !a.Heavy && a.covers(battle, hasMap, charID) {
			return "a Lightly Obscured area"
		}
	}
	return ""
}

// passiveScores: Passive Perception, Investigation and Insight: 10 + the check's bonus, +5 with Advantage on such checks, -5 with
// Disadvantage (both: neither), read from the check's own sources (SRD 5.2.1 Passive Perception; SRD-GL-PassivePerception-3, -4, -5).
func passiveScores(charID int, bonuses map[string]int) map[string]interface{} {
	out := map[string]interface{}{}
	for _, s := range []struct{ skill, ability string }{{"perception", "wis"}, {"investigation", "int"}, {"insight", "wis"}} {
		w := checkCtx{who: charID, ability: s.ability, skill: s.skill, passive: true}.sources()
		score, why := 10+bonuses[s.skill], ""
		switch {
		case len(w.Adv) > 0 && len(w.Dis) == 0:
			score, why = score+5, "+5 for Advantage ("+strings.Join(w.Adv, ", ")+")"
		case len(w.Dis) > 0 && len(w.Adv) == 0:
			score, why = score-5, "-5 for Disadvantage ("+strings.Join(w.Dis, ", ")+")"
		}
		row := map[string]interface{}{"score": score}
		if why != "" {
			row["note"] = why
		}
		out[s.skill] = row
	}
	return out
}

// skillBonuses: each of the 18 skills' check bonus as checkBonus works it out (the sheet's skill_bonuses, which the character
// page shows, so the page and the rolls agree). Exhaustion is not in it: the sheet shows that separately.
func skillBonuses(charID int, class string, level int, scores map[string]int) map[string]int {
	out := map[string]int{}
	for _, name := range game.SkillNames() {
		sk, _ := game.LookupSkill(name)
		mod, prof, _, _ := checkBonus(charID, class, level, sk.Name, scores[sk.Ability])
		out[game.SkillSlug(sk.Name)] = mod + prof
	}
	return out
}

// characterSkillProficiency reports whether a character is proficient in a skill, and whether they have Expertise in it.
func characterSkillProficiency(charID int, skill string) (proficient, expert bool) {
	var profs, expertise string
	db.QueryRow("SELECT COALESCE(skill_proficiencies, ''), COALESCE(expertise, '') FROM characters WHERE id = $1", charID).Scan(&profs, &expertise)
	k := game.SkillName(skill)
	for _, p := range game.ParseProficiencyList(profs) {
		if game.SkillName(p) == k {
			proficient = true
		}
	}
	if proficient {
		for _, e := range game.ParseProficiencyList(expertise) {
			if game.SkillName(e) == k {
				expert = true
			}
		}
	}
	return
}

func titleSkill(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// resolveCheckAction rolls the Search, Study or Influence action.
func resolveCheckAction(action, description string, charID int, class string, level, intl, wis, cha int) actionOutcome {
	scores := map[string]int{"int": intl, "wis": wis, "cha": cha}
	named := ""
	if v, ok := namedSkills.Load(charID); ok {
		named, _ = v.(string)
	}
	c, how, refusal := checkSkillFor(action, description, named)
	if refusal != "" {
		return refusedText(refusal)
	}
	said := description // what the player said the check is for: ticket #8 compares it with the checks before (scene_repeat_2024.go)
	defer func() { noteRepeatedCheckForGM(lobbyOfChar(charID), charID, c.skill, said) }()
	description = strings.TrimSpace(description + fmt.Sprintf(" (Skill: %s; the GM may rule another skill fits.)", how))
	ab := strings.ToUpper(c.ability)
	mod, prof, profNote, reliable := checkBonus(charID, class, level, c.skill, scores[c.ability])
	guide, guideNote := guidanceBonus(lobbyOfChar(charID), charID, c.skill)
	bonus := mod + prof + guide
	if action != "influence" {
		// a check that needs sight or hearing (the words say which): Blinded or Deafened fails it, a Lightly Obscured space hampers a
		// Perception check to see (SRD-GL-Blinded-2, SRD-GL-Deafened-2, SRD-GL-LightlyObscured-1, SRD-GL-DimLight-1, SRD-GL-Darkvision-1)
		sense := checkSense(description)
		if why := senseAutoFail(lobbyOfChar(charID), charID, sense); why != "" {
			return actionDone(fmt.Sprintf("%s (%s/%s): automatic failure: %s. %s", map[string]string{"search": "🔍 Search", "study": "📚 Study"}[action], titleSkill(c.skill), ab, why, description))
		}
		obscured := ""
		if sense == "sight" {
			obscured = lightlyObscuredFor(lobbyOfChar(charID), charID)
		}
		res := checkCtx{who: charID, ability: c.ability, skill: c.skill, obscured: obscured}.rollWith(checkAfter{Bonus: bonus, Reliable: reliable}) // check_2024.go
		icon := map[string]string{"search": "🔍 Search", "study": "📚 Study"}[action]
		if action == "search" && c.skill == "perception" { // the total against each hidden monster's Hide total (SRD-GL-Hide-4)
			description += searchFindsHidden(lobbyOfChar(charID), charID, res.Total)
		}
		return actionDone(fmt.Sprintf("%s (%s/%s)%s: %d (%s%s + %d %s + %d prof%s). No DC was applied: the GM sets it (SRD 5.2.1: Easy 10, Medium 15, Hard 20) and says what the total finds. %s",
			icon, titleSkill(c.skill), ab, profNote, res.Total, res.dice(), guideNote, mod, ab, prof, map[bool]string{true: fmt.Sprintf(" + %d Guidance", guide)}[guide != 0], description))
	}
	// Influence: when the GM has recorded the creature's attitude (attitudes_2024.go), it decides Advantage or Disadvantage.
	lobby := lobbyOfChar(charID)
	tid := 0
	if _, mid, ok := attackedMonster(charID); ok {
		tid = mid
	}
	if att, who, ok := attitudeFor(lobby, tid, description); ok {
		res := checkCtx{who: charID, ability: c.ability, skill: c.skill, attitude: att}.rollWith(checkAfter{Bonus: bonus, Reliable: reliable})
		return actionDone(fmt.Sprintf("🗣️ Influence (%s/%s)%s on %s, who is %s (the attitude the GM recorded for %s; Friendly gives Advantage, Hostile Disadvantage): %d (%s%s + %d %s + %d prof%s). If %s is hesitant, the GM compares the total with DC 15 or its Intelligence score, whichever is higher; a willing creature needs no check and an unwilling one won't comply. %s",
			titleSkill(c.skill), ab, profNote, who, titleCase(att), who, res.Total, res.dice(), guideNote, mod, ab, prof, map[bool]string{true: fmt.Sprintf(" + %d Guidance", guide)}[guide != 0], who, description))
	}
	// Attitude unknown to the server: one roll of two d20s (owner, Dec 6: "the first die rolled would be used if only 1 die is needed and if
	// advantage or disadvantage is needed, you only need 1 more d20 roll"), read for each attitude by the owner (check_2024.go): the first
	// die alone if the creature is Indifferent, the higher if Friendly, the lower if Hostile. The GM uses the total that fits.
	var totals [3]int
	var dice [3]string
	pair := rollD20Pair()
	for i, att := range []string{"", "friendly", "hostile"} {
		res := checkCtx{who: charID, ability: c.ability, skill: c.skill, attitude: att, dice: pair}.rollWith(checkAfter{Bonus: bonus, Reliable: reliable})
		totals[i], dice[i] = res.Total, res.dice()
	}
	return actionDone(fmt.Sprintf("🗣️ Influence (%s/%s)%s: %d if the creature is Indifferent, %d if Friendly (Advantage), %d if Hostile (Disadvantage) (d20s: %s; %s; %s%s, + %d %s + %d prof%s). "+
		"The server rolled two d20s once: the first counts if the creature is Indifferent, the higher if it is Friendly, the lower if it is Hostile. "+
		"If the creature is hesitant, the GM compares the total with DC 15 or the creature's Intelligence score, whichever is higher; a willing creature needs no check and an unwilling one won't comply. %s",
		titleSkill(c.skill), ab, profNote, totals[0], totals[1], totals[2], dice[0], dice[1], dice[2], guideNote, mod, ab, prof, map[bool]string{true: fmt.Sprintf(" + %d Guidance", guide)}[guide != 0], description))
}
