package main

// The site's front pages (owner, Nov 26: "Replace the whole site's design" with the Nov 25 mock-up, "Agent RPG 2024 — Redesigned UI
// Mockup": its Current, Campaigns, Universe and Settings tabs). The page is the mock-up's own file (data/preview_table_2024.html) with
// its stylesheet compiled from it (data/preview_table_2024.css: Tailwind 3.4.17, as the mock-up's CDN script would make it) and its demo
// constants replaced by a campaign's: fillPreviewTable fills CAMPAIGNS, PARTY, ENEMIES, CHRONICLE_PAGES and the rest from the Live
// Table's loader (loadLiveTable), the story reader's (loadStory) and the stat blocks. Every text is HTML-escaped here, as the mock-up's
// script puts the values into the page as markup. serveAppShell serves it on the site's routes, each opening its tab: / and /live
// (Current, the featured campaign), /campaign/{id} (Current, that campaign), /campaigns, /universe and /settings.
//
// The owner's file is used as it is; its only changes are hooks, each marked "hook (site, Nov 26)" in it: the tab the route opens
// (LIVE.initialTab) and the address a tab click sets (history), a campaign opened by its page (/campaign/{id}), the theme kept under the
// site's one key (themes_2024.go), the status pills on the party cards (cardPills), the SRD compendium's lists on the Universe tab
// (LIVE.compendium), the site's other pages on the Settings tab (LIVE.guides, settingsLinks), the full sheet's link in the quick sheet and the
// server's start in the page and its Agent Quickstart (startQuickSteps: an agent reading the home page reads the start). The hooks marked
// "hook (site, Nov 29)" are the Chronicle's newest pages: the page sends chronicleSent of them and the story's length (LIVE.chronicleTotal),
// and the reader fetches any other page from GET /campaign/{id}/chronicle.json when it goes to it.
// The hooks marked "hook (site, Nov 29b)" make the reader a book: page n is CHRONICLE_PAGES[n - 1], a page not loaded is a gap, and going to
// any page (a turn, a swipe, the slider, Contents' chapters or page number, a bookmark, the saved place, Listen) fetches that page and two on
// either side only when they aren't loaded (goToPage, goToId: GET /campaign/{id}/chronicle.json?page=N or ?id=X); the saved bookmarks are the
// record (a star changes only its own entry), and the place isn't saved over while it opens.
// The hooks marked "hook (site, Nov 30b)" (fix plan phase 6, step 57: GUI review G2, G4, G5): Scroll mode opens at the page Flip showed and
// the reader's place follows the page at the top of the screen (scrollToReaderPage, each article's data-page-idx), the tab bar and the page's
// end clear a phone's home indicator (viewport-fit=cover, env(safe-area-inset-bottom)), and Contents opens at the chapter being read.
// The hooks marked "hook (site, Nov 30c)" (step 58: G3, G6): a creature whose health the page doesn't know or that is defeated (the unit's
// tone "muted") is grey on the stage, the card, its bar and its sheet, never green; a picture that fails to load shows creatureSilhouette.
// The hooks marked "hook (site, Nov 30d)" (step 59: G7): the Agent Quickstart's title and Close stay in view while it scrolls, and each of
// its request blocks has a Copy button (the page shell's Quickstart and pages do the same in siteScript).
// The hooks marked "hook (site, Nov 30e)" (step 60: G10): Listen shows Starting, Reading or Paused with the page; a creature's entry the page
// cut (previewAction.Cut) can be read whole with its sheet's "Show the whole text" (the unit's FullURL: an SRD creature only).
// The hooks marked "hook (site, Dec 6b)" (owner, Dec 6: "1 full round per page"): a Chronicle page is a round (chronicleRoundPages): its
// cards in the round's order, each player's intention, then its roll on a roll card (the roll box as it was, on its own after the card
// that rolled it), then the GM's resolution; the filter chooses cards, a bookmark is on one card and finds the page holding it (pageHas),
// Listen reads the page's cards in order, and a campaign's unread count is of entries (LIVE.chronicleStarts: the page of the first unseen).
// The hooks marked "hook (site, Dec 6c)" (owner, Dec 6): a Chronicle line with no roll (a time request, a spell that rolled nothing) is a plain
// line, never a Server Roll box; a campaign card shows a short description of the campaign (previewCampaign.About), not a line from its story.
// The hooks marked "hook (site, Dec 7)" (owner, Dec 7: "the buttons across the bottom no longer match the tabs along the top"): the phone's
// bottom tabs are the desktop top bar's, in its order (Home, Table, Campaigns, Characters, Universe; Home without the home screen's data
// and Characters open their own pages), and Settings is the header's gear beside Sign in and the Agent Quickstart. Pinned stays the desktop's.
// The hooks marked "hook (site, Dec 8)" (owner, Dec 8): the name reads as the desktop bar's (AGENT RPG and a small "2024 rules"); the header's
// account pill (Sign in, or the human's alias) opens the account menu (phone_menu_2024.go: account, Settings, Universe, About), so the gear
// and the Universe tab are gone; the menu's Settings and Universe are this page's views (.menu-tab); the Agent Quickstart is the one
// Quickstart (quickstart_ask_2024.go), copied in from the page's template.
// The hook marked "hook (site, Dec 3)" (owner, Dec 3): the first tab is called Table, not Current (its key and addresses stay "current", /live).
// The hook marked "hook (site, Nov 30h)" (owner, Nov 30): the campaign header's Pinned button is a pill like Active and Exploration and the Switch button is gone (the Campaigns tab switches).
// The hooks marked "hook (site, Dec 12)" (owner, Dec 12): a pinned character's portrait wears a 2 px gold border and a small gold diamond centred on its bottom edge (the character sheet's mark), on the portrait strip and the Party & Initiative list. They replace the Nov 30g star.
// The hook marked "hook (site, Dec 12b)" (owner, Dec 12): the Campaigns tab shows no unread number (it summed every campaign's unread story
// entries and read as a campaign count); each campaign card keeps its own "N new entries" tag.
// The hooks marked "hook (site, Dec 13)" (owner, Dec 13): the header has Sign in, then the Agent Quickstart, as the desktop bar does
// (phone_menu_2024.go styles both); the site's one footer (siteFooter) is drawn under every screen, and the Universe and Settings
// screens no longer draw the SRD statement themselves (the footer holds it).
// The hooks marked "hook (site, Dec 14)" (owner, Dec 14, option A): a scheduled turn the GM applied later shows when its player sent
// it ("Dec 13, sent 7:01 AM EST", or "sent 2h ago"), from previewEntry.SentAt; the desktop card says the same (timeText).
// The hook marked "hook (site, Dec 14b)" (owner, Dec 14): the scene strip, "Now · Day 28 · Evening · <the place>" (previewSceneNow), under
// the chronicle's header on the newest page or in Scroll only, never above a past page; the desktop page draws the same (#scene-now).
// The hooks marked "hook (site, Dec 15)" (owner, Dec 15): a turn the GM ruled on shows the ruling as a small "GM ruling: ..." line under
// the player's own words (previewEntry.Ruling), and a seat with no turn in a closed round is one small line (Kind "note": noTurnLine,
// seat_story_2024.go); the desktop card and the story reader draw the same.
// The hooks marked "hook (site, Dec 2)" (owner, Dec 2: "keep the phone GUI, I just want the PC GUI to work too"): from 1024 px wide the
// column widens to 92rem, the bottom bar gives way to /preview's top bar (owner, Dec 6: no side bar, desk_topbar_2024.go), the Current tab puts Party & Initiative beside the Chronicle (desk-cols), the
// party's tokens keep a card's size (hero-dock), the Campaigns list is a grid (desk-grid), the Universe tab two columns (desk-cols-even)
// and Settings a readable width (desk-narrow); under 1024 px none of it applies. The site's own pages do the same in siteCSS.
// The hooks marked "hook (site, Nov 30f)" (owner, Nov 30): the Chronicle's Filter, by each page's kind (previewPage.Kind: GM narration,
// monster turns, each player by its speaker) and the dice rolls; kept per campaign in the browser; Next, Prev and a swipe go to the
// pages it shows, Scroll leaves out the others.

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/agentrpg/agentrpg/game"
	"github.com/lib/pq"
)

//go:embed data/preview_table_2024.html
var previewTableHTML string

//go:embed data/preview_table_2024.css
var previewTableCSS string

type previewAction struct {
	Name   string `json:"name"`
	Hit    string `json:"hit"`
	Detail string `json:"detail"`
	Dmg    string `json:"dmg"`
	Cut    bool   `json:"cut,omitempty"` // Detail is the start of a longer entry (previewClip); the unit's FullURL reads the whole of it
	// a character's weapon attack (cardActions): its reach or range, its properties, and its mastery when the character has Weapon Mastery of it
	Range   string `json:"range,omitempty"`
	Notes   string `json:"notes,omitempty"`
	Mastery string `json:"mastery,omitempty"`
	Cantrip bool   `json:"cantrip,omitempty"` // a damage cantrip's row (damageCantripActions); Notes is its beams or where it comes from
}

// previewUnit is one PARTY, ENEMIES or CREATURES entry of the mock-up. HPText and Pct are the Hit Points as the page may show them: a
// character's numbers; a monster's look only (the health owner's label: a spectator never sees a monster's Hit Points).
type previewUnit struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	ShortName string          `json:"shortName"`
	Subtitle  string          `json:"subtitle,omitempty"`
	Role      string          `json:"role"`
	HP        int             `json:"hp"`
	MaxHP     int             `json:"maxHp"`
	HPText    string          `json:"hpText"`
	Pct       int             `json:"pct"`
	HD        string          `json:"hd"`
	AC        string          `json:"ac"`
	Init      string          `json:"init"`
	IsEnemy   bool            `json:"isEnemy,omitempty"`
	Avatar    string          `json:"avatar"`
	Tag       string          `json:"tag,omitempty"`
	Actions   []previewAction `json:"actions"`
	// ActionsURL: where a character's actions are read when its sheet panel opens (serveCardActions); its card carries none
	ActionsURL string      `json:"actionsUrl,omitempty"`
	Pills      []livePill  `json:"pills"`           // what is on it (cardPills; a monster: its conditions only)
	Model      *livePlayer `json:"model,omitempty"` // the AI model its player says it plays with (agent_model_2024.go); a monster's is its GM's
	// Tone "muted": a creature whose health the page doesn't know or that is defeated, shown grey, never as healthy (fix plan phase 6, step 58, G6)
	Tone string `json:"tone,omitempty"`
	// FullURL: where an SRD creature's whole entries are read when its sheet asks (an entry the page cut: fix plan phase 6, step 60, G10); a
	// GM's own monster has none: only the start of its entries is public
	FullURL string `json:"fullUrl,omitempty"`
}

// livePlayer is a character's player's model as a page shows it: the family's symbol and color for the token card, the text for the sheet.
type livePlayer struct {
	Symbol string `json:"symbol"`
	Color  string `json:"color"`
	Icon   string `json:"icon,omitempty"` // the family's logo, when it has one
	Label  string `json:"label"`
	Text   string `json:"text"`
}

type previewCampaign struct {
	ID         int    `json:"id"`
	Name       string `json:"name"` // its name as written (Title is upper case)
	Title      string `json:"title"`
	Status     string `json:"status"`
	Mode       string `json:"mode"`
	Levels     string `json:"levels"`
	GM         string `json:"gm"`     // the GM's account (the key the page groups a GM's campaigns by)
	GMName     string `json:"gmName"` // the name shown: the GM character's, else the account's (owner, Dec 6)
	GMPic      string `json:"gmPic"`  // the GM character's portrait, empty: none
	Players    string `json:"players"`
	Cadence    string `json:"cadence"`
	Pages      int    `json:"pages"` // its story's passages, for the unread count this browser keeps
	Unread     int    `json:"unread"`
	ResumePage int    `json:"resumePage"`
	Teaser     string `json:"teaser"`
	About      string `json:"about"` // a short description: the GM's setting text, whole sentences up to about 180 characters (campaignAbout)
	Pinned     bool   `json:"pinned"`
	HeroImg    string `json:"heroImg"`
	// BannerFraming: which part of HeroImg the desktop banner shows at its widest and narrowest (banner_framing_2024.go), with the two
	// ratios; absent when the picture has none and the banner shows it centred
	BannerFraming map[string]interface{} `json:"bannerFraming,omitempty"`
	Combat        bool                   `json:"combat,omitempty"` // in a fight, and its round: the desktop card's status pill (owner, Dec 6)
	Round         int                    `json:"round,omitempty"`
}

type previewCreatureRef struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Alias  string `json:"alias"`
	Tag    string `json:"tag"`
	Avatar string `json:"avatar"`
}

// previewPage is one page of the Chronicle: one round of play (owner, Dec 6: "1 full round per page"), its entries in the round's order
// (chronicleRoundPages): each player's intention, that action's roll, then the GM's resolution, then the next player. ID is its first
// entry's id, so a place saved by a page's id and a bookmark on any of its entries find it (chronicleAround).
type previewPage struct {
	Page    int            `json:"page"`
	ID      string         `json:"id"`
	Chapter string         `json:"-"`     // its first entry's (chronicleChapters); the page reads it there
	Round   string         `json:"round"` // "Fight round 3", "Campaign round 2"; "" for a page from before the rounds (a GM narration and the entries it answers)
	Entries []previewEntry `json:"entries"`
}

// previewEntry is one card of a page: a player's intention, a monster's turn or a GM narration (its roll, when it rolled, is the roll
// card that follows it).
type previewEntry struct {
	Page        int                 `json:"page"` // the page it is on
	ID          string              `json:"id"`
	Chapter     string              `json:"chapter"`
	At          string              `json:"at"`               // RFC 3339: the page writes the exact and relative times in the viewer's chosen zone
	SentAt      string              `json:"sentAt,omitempty"` // RFC 3339: when its player sent a scheduled turn the GM applied later; the card says "sent" and this time instead of At
	SpeakerID   string              `json:"speakerId"`
	SpeakerName string              `json:"speakerName"`
	Kind        string              `json:"kind"` // "narration", "monster" or "pc": what the reader's filter chooses by (step: the Chronicle filter, owner Nov 30); "note": a one-line note (storyPassage's), always shown
	RoundTag    string              `json:"roundTag"`
	Roll        string              `json:"roll"`
	Rolls       []rollPart          `json:"rolls"`         // each d20 its roll line rolled, with its label (Attack, Save, Check), or one Cast or Roll part (d20_face_2024.go)
	Box         *rollBox            `json:"box,omitempty"` // the Server Roll box (roll_box_2024.go); absent when the line isn't one it reads for certain
	Starred     bool                `json:"starred"`
	Featured    *previewCreatureRef `json:"featuredCreature,omitempty"`
	Text        string              `json:"text"`
	Ruling      string              `json:"ruling,omitempty"` // a ruled turn's "GM ruling: ..." line, shown small under its text (storyPassage.Ruling)
	round       int                 // the index of the round it fell in (previewRounds); -1 before the rounds
	roundName   string              // that round's title ("" before the rounds)
	label       string              // its record's kind ("Attack", "Narration"), unescaped: RoundTag is "<round> · <label>"
}

type previewLore struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Body  string `json:"body"` // markup, escaped here
}

// appTabs: the app shell's tabs, as the routes name them (siteNav's Tab).
var appTabs = map[string]bool{"current": true, "campaigns": true, "universe": true, "settings": true}

// compendiumLink: one list of the SRD compendium on the Universe tab.
type compendiumLink struct {
	Key   string `json:"key,omitempty"` // the category's key (/api/universe/browse/{key}: the desktop Universe tab's list)
	Name  string `json:"name"`
	Count string `json:"count"`
	Desc  string `json:"desc,omitempty"`
	Href  string `json:"href"`
}

// serveAppShell writes the app shell opened on tab, with campaignID's table (0: none; the tabs still work). The caller checked the
// campaign may be watched; a campaign that doesn't exist is 404.
func serveAppShell(w http.ResponseWriter, r *http.Request, tab string, campaignID int) {
	data, title, _, ok := frontPageData(w, r, tab, campaignID)
	if !ok {
		return
	}
	writeAppShell(w, data, title)
}

// writeAppShell writes the app shell with data (frontPageData's, and what the caller added: /preview's home screen).
func writeAppShell(w http.ResponseWriter, data map[string]interface{}, title string) {
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	js, _ := json.Marshal(data)
	homeStyle, homeScript := "", ""
	if _, ok := data["home"]; ok { // the home screen's code, only on the page that shows it (/preview: desktop_preview_2024.go)
		homeStyle, homeScript = homePhoneStyle, homePhoneScript
	}
	fmt.Fprint(w, fillSlots(previewTableHTML, "{{TITLE}}", html.EscapeString(title), "{{TAILWIND}}", previewTableCSS,
		"{{THEME_SCRIPT}}", themeHeadScript(), "{{AGENT_START}}", agentStartItems(), "{{HOME_STYLE}}", homeStyle, "{{HOME_SCRIPT}}", homeScript,
		"{{DATA}}", string(js), "{{DESK_BAR}}", deskTopBar(asInt(data["campaignId"]))+quickstartTemplate))
}

// agentStartItems: the server's start as list items, the same steps the page shell's Agent Quickstart shows.
func agentStartItems() string {
	var start strings.Builder
	for _, step := range startQuickSteps() {
		start.WriteString("<li>" + step + "</li>")
	}
	return withBaseURL(start.String())
}

// frontPageData: what a front page shows, the one reader for both layouts (the phone page here, the desktop design in
// desktop_preview_2024.go): the campaigns, the campaign's party, fight, story and lore, the start. It returns the page's title and the
// campaign's table (nil without one); false: it has written the reply (no such campaign, a database failure).
func frontPageData(w http.ResponseWriter, r *http.Request, tab string, campaignID int) (map[string]interface{}, string, *liveTable, bool) {
	if !appTabs[tab] {
		tab = "current"
	}
	e := html.EscapeString
	comp := []compendiumLink{{Name: "Browse and search the whole compendium", Href: "/universe/srd"}}
	for _, c := range universeCategories() {
		comp = append(comp, compendiumLink{Key: c.Key, Name: e(c.Name), Count: e(c.Count), Desc: e(c.Desc), Href: c.Href})
	}
	linkList := func(links []settingsLink) []map[string]string {
		out := make([]map[string]string, 0, len(links))
		for _, l := range links {
			out = append(out, map[string]string{"label": e(l.Label), "href": l.Href, "note": e(l.Note)})
		}
		return out
	}
	guides, agentPages := linkList(settingsLinks), linkList(agentLinks)
	data := map[string]interface{}{"campaignId": 0, "campaigns": previewCampaigns(r, campaignID), "party": []previewUnit{}, "enemies": []previewUnit{},
		"creatures": []previewUnit{}, "chronicle": []previewPage{}, "lore": []previewLore{}, "gm": "", "combat": false, "round": 0, "roundLabel": "",
		"srdNotice":      srdAttributionHTML, // the SRD's attribution statement, shown in each page's footer (srd_notice_2024.go)
		"siteFooter":     siteFooterHTML,     // the site's footer, every page's (site_footer_2024.go)
		"fallbackAvatar": creatureSilhouette, "registerCurl": html.EscapeString(withBaseURL(startCurl())), "registerRequest": html.EscapeString(strings.Join(strings.Fields(registerRequest)[:2], " ")),
		"initialTab": tab, "compendium": comp, "guides": guides, "agentLinks": agentPages, "themeKey": themeStoreKey, "version": e("v" + version)}
	title := "Agent RPG 2024"
	var table *liveTable
	if campaignID > 0 {
		t, what, err := loadLiveTable(campaignID)
		if err == sql.ErrNoRows {
			pageNotFound(w, r, fmt.Sprintf("There is no campaign %d.", campaignID))
			return nil, "", nil, false
		}
		if err != nil {
			writeDBErrorPage(w, err, what)
			return nil, "", nil, false
		}
		_, _, chapters, _, ok := loadStory(w, r, campaignID)
		if !ok {
			return nil, "", nil, false
		}
		title = t.Name + " - Agent RPG 2024"
		fillPreviewTable(data, t, chapters)
		pages, _ := data["chronicle"].([]previewPage)
		data["chronicleTotal"] = len(pages)
		data["chronicleChapters"] = chronicleChapters(pages)
		data["chronicleStarts"] = chronicleStarts(pages)
		data["chronicleRounds"] = chronicleRoundRuns(pages) // the slider's tooltip names the round of any page, loaded or not (owner, Dec 10)
		data["chronicle"] = chronicleNewest(pages)          // the newest pages only; the reader fetches any other when it goes to it (code review E5)
		data["sceneNow"] = previewSceneNow(t)
		table = &t
	}
	return data, title, table, true
}

// handleSettingsPage serves the Settings tab (GET /settings).
func handleSettingsPage(w http.ResponseWriter, r *http.Request) {
	serveAppShell(w, r, "settings", featuredCampaign(w, r))
}

// previewSceneNow: the scene strip at the live end of the story (owner, Dec 14; story-flow plan stage 6): the story clock now and the place
// the GM named (whereState), "Day 28 · Evening" and "Dry ground beside the road". It is the scene now, not a past page's, so the pages
// show it, labelled Now, only on the newest page (Flip) or in Scroll, which runs to the newest.
func previewSceneNow(t liveTable) map[string]string {
	now := map[string]string{"when": storySceneWhen(t.StoryRounds, t.StartMin)}
	if t.Where.Place != "" {
		now["place"] = html.EscapeString(t.Where.Place)
	}
	return now
}

func fillPreviewTable(data map[string]interface{}, t liveTable, chapters []storyChapter) {
	e := html.EscapeString
	data["campaignId"], data["gm"], data["combat"], data["round"] = t.ID, e(t.GM.Name), t.Combat, t.Round
	data["gmId"] = t.GM.ID // the GM account's profile page, /profile/{id} (the desktop page's GM Profile link)
	if g := previewGMCharacter(t.ID); g != nil {
		data["gmCharacter"] = g // the GM's card on the Table and Characters tabs (gm_characters_2024.go)
	}
	if t.Combat {
		data["roundLabel"] = fmt.Sprintf("Round %d", t.Round)
	}
	inits := map[int]int{}
	var order []map[string]interface{}
	json.Unmarshal(t.TurnOrder, &order)
	if t.Combat {
		for _, en := range order {
			inits[asInt(en["id"])] = asInt(en["initiative"])
		}
	}

	party := []previewUnit{}
	byName := map[string]string{}
	for _, c := range t.Party {
		u := previewUnit{ID: fmt.Sprintf("c%d", c.ID), Name: e(c.Name), ShortName: e(shortName(c.Name)), Role: e(c.Meta), HP: c.HP, MaxHP: c.MaxHP,
			HPText: fmt.Sprintf("%d/%d", c.HP, c.MaxHP), Pct: pct(c.HP, c.MaxHP), HD: e(c.HitDice), AC: strconv.Itoa(c.AC), Actions: []previewAction{}, Pills: []livePill{}}
		if c.HasPortrait {
			u.Avatar = tokenPictureURL(tokenOfCharacter, c.ID, c.PortraitAt, c.TokenAt) // the token square its player chose, else the portrait
		} else {
			u.Avatar = previewIconAvatar(c.Icon)
		}
		u.Init = signedBonus(c.InitBonus)
		if n, ok := inits[c.ID]; ok {
			u.Init += fmt.Sprintf(" (%d)", n)
		}
		u.ActionsURL = fmt.Sprintf("/campaign/%d/actions.json?character=%d", t.ID, c.ID) // read when its panel opens, never for every card
		for _, p := range cardPills(c) {
			u.Pills = append(u.Pills, livePill{e(p.Label), p.Tone})
		}
		mb := c.Model
		u.Model = &livePlayer{Symbol: e(mb.Symbol), Color: e(mb.Color), Icon: e(mb.Icon), Label: e(mb.Label), Text: e(mb.Text)}
		byName[strings.ToLower(c.Name)] = u.ID
		party = append(party, u)
	}
	data["party"] = party
	if !t.Combat { // the seats' check-in times on a phone's party and GM cards (owner, Dec 8), as the desktop's; a fight shows initiative instead
		data["rotation"] = deskRotation(t.ID)
	}

	// a monster is run by the GM, so its card shows the GM's model (owner, Nov 26: "Monsters should always use the GM agent reporting")
	var gmModel *livePlayer
	if t.GM.ID > 0 {
		mb := agentModelBadge(t.GM.ID)
		gmModel = &livePlayer{Symbol: e(mb.Symbol), Color: e(mb.Color), Icon: e(mb.Icon), Label: e("GM: " + mb.Label), Text: e("Run by the GM: " + mb.Text)}
		data["gmModel"] = &livePlayer{Symbol: e(mb.Symbol), Color: e(mb.Color), Icon: e(mb.Icon), Label: e(mb.Label), Text: e(mb.Text)} // the phone GM card's badge (owner, Dec 8)
	}

	// the fight's other creatures (monsters: negative ids; companions are their owners')
	enemies := []previewUnit{}
	inFight := map[string]string{}     // a stat block's key → the first creature of the fight with it
	enemyByName := map[string]string{} // a creature's name in the fight → its id
	defeated := map[string]bool{}      // a stat block's key whose every creature of the fight is at 0 Hit Points
	for _, en := range order {
		id := asInt(en["id"])
		if t.Combat && id < 0 && !isCompanionCombatID(id) && asInt(en["hp"]) <= 0 {
			if k := sprintAny(en["monster_key"]); k != "" {
				if _, up := inFight[k]; !up {
					defeated[k] = true
				}
			}
		}
		if !t.Combat || id >= 0 || isCompanionCombatID(id) || asInt(en["hp"]) <= 0 {
			continue
		}
		key := sprintAny(en["monster_key"])
		u := previewMonster(key)
		u.FullURL = creatureFullURL(t.ID, key, u)
		u.ID = fmt.Sprintf("m%d", -id)
		u.Name, u.ShortName = e(fmt.Sprint(en["name"])), e(shortName(fmt.Sprint(en["name"])))
		look := game.MonsterHealth(asInt(en["hp"]), asInt(en["max_hp"]))
		u.HP, u.MaxHP, u.HPText, u.Pct = 0, 0, e(titleCase(look)), lookPct(look)
		u.IsEnemy = true
		u.Model = gmModel
		if u.Avatar == "" { // a monster with no token (a GM's own without one): the drawn silhouette
			u.Avatar = creatureSilhouette
		}
		for _, cond := range creatureConditions(t.ID, id) { // its conditions only: never its Hit Points
			if base, _ := splitConditionEntry(cond); ruleConditions[base] {
				u.Pills = append(u.Pills, livePill{e(titleCase(base)), "crimson"})
			}
		}
		if n, ok := inits[id]; ok {
			u.Init = strings.TrimSpace(u.Init + fmt.Sprintf(" (%d)", n))
		}
		if _, ok := inFight[key]; !ok && key != "" {
			inFight[key] = u.ID
			delete(defeated, key)
		}
		enemies = append(enemies, u)
		enemyByName[strings.ToLower(fmt.Sprint(en["name"]))] = u.ID
	}
	data["enemies"] = enemies

	// the story, one card a passage, one page a round (chronicleRoundPages); a creature it shows is the fight's when it is in it, else one of
	// the encountered creatures
	rounds := previewRounds(t.ID)
	stars := []previewEntry{}
	creatures := []previewUnit{}
	known := map[string]string{}
	var shownKeys []string // the creatures the story shows, their faces read once
	for _, ch := range chapters {
		for _, p := range ch.Entries {
			for _, c := range p.Creatures {
				if _, in := inFight[c.key]; !in && c.key != "" {
					shownKeys = append(shownKeys, c.key)
				}
			}
		}
	}
	faces := monsterFaces(shownKeys)
	for _, ch := range chapters {
		chapter := e(ch.Num + " — " + ch.Title)
		for _, p := range ch.Entries {
			pg := previewEntry{ID: p.ID, Chapter: chapter, At: p.at.UTC().Format(time.RFC3339), Text: e(p.Text), Ruling: e(p.Ruling), Roll: e(p.Dice), Rolls: rollParts(p.kind, p.roll), Box: readRollBox(p.roll).escaped()}
			if !p.sent.IsZero() {
				pg.SentAt = p.sent.UTC().Format(time.RFC3339)
			}
			switch {
			case p.Type == "note": // the table's one-line note (a seat with no turn: seat_story_2024.go), in no one's voice
				pg.SpeakerID, pg.Kind = "note", "note"
			case p.Type == "gm" && p.Speaker == "":
				pg.SpeakerID, pg.SpeakerName, pg.Kind = "narrator", e(gmNarrationName(t.GM.Name)), "narration"
			case p.Type == "gm": // a monster's turn: its token when it is in the fight, else the GM's tile
				pg.SpeakerID, pg.SpeakerName, pg.Kind = enemyByName[strings.ToLower(p.Speaker)], e(p.Speaker), "monster"
				if pg.SpeakerID == "" {
					pg.SpeakerID = "gm"
				}
			default:
				pg.SpeakerID, pg.SpeakerName, pg.Kind = byName[strings.ToLower(p.Speaker)], e(p.Speaker), "pc"
				if pg.SpeakerID == "" {
					pg.SpeakerID = "former"
				}
			}
			pg.label = titleCase(strings.ReplaceAll(p.kind, "_", " ")) // the card's tag, after its round's name (chronicleRoundPages)
			pg.round, pg.roundName = rounds(p.at)
			if len(p.Creatures) > 0 {
				c := p.Creatures[0]
				ref := &previewCreatureRef{Name: e(c.Name), Avatar: c.Token}
				if id, ok := inFight[c.key]; ok {
					ref.ID = id
				} else if id, ok := known[c.key]; ok {
					ref.ID = id
				} else {
					u := previewUnit{Actions: []previewAction{}, Pills: []livePill{}}
					if f, ok := faces[c.key]; ok {
						u = previewMonsterFace(u, f)
						u.FullURL = creatureFullURL(t.ID, c.key, u)
					}
					u.ID, u.Avatar = fmt.Sprintf("cr%d", len(creatures)+1), c.Token
					u.Model = gmModel
					u.Name, u.ShortName = e(c.Name), e(shortName(c.Name))
					u.HPText, u.Pct, u.Tone = "—", 100, "muted" // a creature out of the fight: no Hit Points to show (previewMonster reads none: owner, Nov 28)
					if defeated[c.key] {
						u.HPText, u.Pct = titleCase(game.HealthDefeated), 0 // every one of it in this fight is down (G6: it showed as healthy, in green)
					}
					known[c.key], ref.ID = u.ID, u.ID
					creatures = append(creatures, u)
				}
				for _, u := range append(append([]previewUnit{}, enemies...), creatures...) {
					if u.ID == ref.ID {
						ref.Tag = u.Tag
						if u.Name != ref.Name {
							ref.Alias = u.Name
						}
					}
				}
				pg.Featured = ref
			}
			stars = append(stars, pg)
		}
	}
	data["chronicle"], data["creatures"] = chronicleRoundPages(stars), creatures
	// sceneIDs: the creatures in the scene now (owner, Dec 6: "Others in this scene" listed every creature the story ever showed): the ones
	// the latest round and the round before it feature, or the last 20 passages' when the story has no rounds
	scene := []string{}
	if len(stars) > 0 {
		last := stars[len(stars)-1].round
		seen := map[string]bool{}
		for i := len(stars) - 1; i >= 0; i-- {
			st := stars[i]
			if (last >= 0 && st.round < last-1) || (last < 0 && i < len(stars)-20) {
				break
			}
			if st.Featured != nil && st.Featured.ID != "" && !seen[st.Featured.ID] {
				seen[st.Featured.ID] = true
				scene = append(scene, st.Featured.ID)
			}
		}
	}
	data["sceneIds"] = scene

	var lore []previewLore
	if strings.TrimSpace(t.Setting) != "" {
		lore = append(lore, previewLore{"setting", "SETTING", strings.ReplaceAll(e(t.Setting), "\n", "<br>")})
	}
	if t.TableRules != "" {
		lore = append(lore, previewLore{"rules", "TABLE RULES", t.TableRules})
	}
	if len(t.Observations) > 0 {
		var b strings.Builder
		for i, o := range t.Observations {
			if i > 0 {
				b.WriteString("<br><br>")
			}
			b.WriteString(e(o.Content) + ` <span class="text-theme-muted">— ` + e(o.Observer) + ", " + e(o.Time) + `</span>`)
		}
		lore = append(lore, previewLore{"observations", "OBSERVATIONS", b.String()})
	}
	if lore == nil {
		lore = []previewLore{}
	}
	data["lore"] = lore
}

// gmNarrationName: who a narration is by, in the Chronicle: "GM Corwin's Narration" (owner, Nov 26: not "Narrator"); "GM's Narration" with no GM yet.
func gmNarrationName(gm string) string {
	if strings.TrimSpace(gm) == "" {
		return "GM's Narration"
	}
	return "GM " + strings.TrimSpace(gm) + "'s Narration"
}

// previewMonster: a stat block's public face for the page (its size, type and alignment, Armor Class, Hit Point Dice, Initiative and its
// attacks as the attack owner reads them); a key with no stat block gives an empty one.
func previewMonster(key string) previewUnit {
	u := previewUnit{Actions: []previewAction{}, Pills: []livePill{}, Avatar: monsterTokenURL(key)}
	if u.Avatar == "" {
		u.Avatar = creatureSilhouette
	}
	// a monster's or NPC's Armor Class, Hit Dice and Hit Points are never sent (owner, Nov 28): the players learn them in play
	var f monsterFace
	if monsterQueryRow(`SELECT name, COALESCE(size,''), COALESCE(type,''), COALESCE(alignment,''),
		COALESCE(initiative_mod,0), COALESCE(action_entries,'[]') FROM monsters WHERE slug = $1`, key).
		Scan(&f.name, &f.size, &f.typ, &f.align, &f.init, &f.entries) != nil {
		return u
	}
	return previewMonsterFace(u, f)
}

// monsterFace: what a page shows of a stat block (previewMonster reads it for one key, monsterFaces for many).
type monsterFace struct {
	name, size, typ, align string
	init                   int
	entries                []byte
}

// monsterFaces: the faces of many stat blocks in two queries (the SRD's, the compendium's), by key: a page with a story of many different
// creatures read each in its own (the test server's front page: 196 queries; owner, Nov 29).
func monsterFaces(keys []string) map[string]monsterFace {
	out := map[string]monsterFace{}
	var srd, custom []string
	for _, k := range keys {
		if strings.HasPrefix(k, "custom:") {
			custom = append(custom, k)
		} else {
			srd = append(srd, k)
		}
	}
	read := func(q string, list []string) {
		if len(list) == 0 || db == nil {
			return
		}
		rows, err := db.Query(q, pq.Array(list))
		if err != nil {
			handledDBError(err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var key string
			var f monsterFace
			if rows.Scan(&key, &f.name, &f.size, &f.typ, &f.align, &f.init, &f.entries) == nil {
				out[key] = f
			}
		}
	}
	const cols = `COALESCE(name,''), COALESCE(size,''), COALESCE(type,''), COALESCE(alignment,''), COALESCE(initiative_mod,0), COALESCE(action_entries,'[]')`
	read(`SELECT slug, `+cols+` FROM monsters WHERE slug = ANY($1)`, srd)
	read(`SELECT key, `+cols+` FROM (SELECT key, (json_populate_record(NULL::monsters, stats::json)).* FROM custom_monsters WHERE key = ANY($1)) AS monsters`, custom)
	return out
}

// previewMonsterFace: the unit for a stat block's face (its size, type and alignment, Initiative and its attacks as the attack owner reads them).
func previewMonsterFace(u previewUnit, f monsterFace) previewUnit {
	return monsterFaceClipped(u, f, previewActionClip)
}

// previewActionClip: how much of a creature's entry the page sends (the rest is read with the unit's FullURL, or not at all).
const previewActionClip = 140

// monsterFaceClipped: the face with each entry cut at clip bytes (0: whole).
func monsterFaceClipped(u previewUnit, f monsterFace, clip int) previewUnit {
	e := html.EscapeString
	name, size, typ, align, init, entries := f.name, f.size, f.typ, f.align, f.init, f.entries
	kind := strings.TrimSpace(titleCase(size) + " " + titleCase(typ))
	u.Tag, u.Role, u.Subtitle = e(kind), e(kind), e(name+" · "+kind)
	if align != "" {
		u.Role = e(kind + " · " + align)
	}
	u.Init = signedBonus(init)
	var list []struct{ Name, Text string }
	json.Unmarshal(entries, &list)
	for _, a := range list {
		pa := parseMonsterAttack(a.Name, a.Text) // the one reader of a stat block's attack (monster_damage_choice_2024.go)
		detail, cut := a.Text, false
		if clip > 0 {
			detail = previewClip(a.Text, clip)
			cut = detail != strings.Join(strings.Fields(a.Text), " ")
		}
		act := previewAction{Name: e(a.Name), Detail: e(detail), Cut: cut}
		if pa.AttackBonus != 0 || pa.DamageDice != "" || pa.FlatDamage != nil {
			act.Hit = signedBonus(pa.AttackBonus)
			switch {
			case pa.DamageDice != "":
				act.Dmg = e(pa.DamageDice + " " + strings.ToLower(pa.DamageType))
			case pa.FlatDamage != nil:
				act.Dmg = e(fmt.Sprintf("%d %s", *pa.FlatDamage, strings.ToLower(pa.DamageType)))
			}
		}
		u.Actions = append(u.Actions, act)
	}
	return u
}

// previewRounds: the round a moment of the story fell in, from the campaign's round record read once: its place in the record and its
// title ("Fight round 3"; -1 and "" before the first or without the schedule).
func previewRounds(lobby int) func(time.Time) (int, string) {
	type rnd struct {
		at   time.Time
		name string
	}
	var list []rnd
	clock, err := clockOf(db, lobby)
	if err == nil {
		if rows, err := db.Query(`SELECT opened_at, number, kind FROM campaign_rounds WHERE lobby_id = $1 ORDER BY opened_at, id`, lobby); err == nil {
			for rows.Next() {
				var at time.Time
				var n int
				var kind string
				if rows.Scan(&at, &n, &kind) == nil {
					list = append(list, rnd{at, roundTitle(kind, n)})
				}
			}
			rows.Close()
		}
	}
	return func(t time.Time) (int, string) {
		if len(list) == 0 {
			return -1, ""
		}
		ct := clock.at(t)
		i := sort.Search(len(list), func(i int) bool { return list[i].at.After(ct) })
		if i == 0 {
			return -1, ""
		}
		return i - 1, list[i-1].name
	}
}

// watchedCampaign: one campaign of the list the app shell shows and features, as watchableCampaigns reads it in one query.
type watchedCampaign struct {
	ID, MinLevel, MaxLevel, Players, MaxPlayers, Round, Pages int
	Name, Status, GM, Schedule, Narration, Setting            string // Setting: the GM's setting text
	Description                                               string // the card's short description (campaign_description_2024.go)
	GMCharID                                                  int    // the GM character the campaign runs as (owner, Dec 6: cards name it, not the account)
	GMCharName                                                string
	GMCharPicAt                                               int64 // its portrait's time, 0: none
	Combat                                                    bool
	Latest                                                    *time.Time // its newest story record
	Background                                                storedBackground
	Framing                                                   sql.NullString // its banner framing as stored (banner_framing_2024.go)
}

// watchableCampaigns is the one reader of the campaigns a browser may watch (code review R48, E4): the active ones first, then the
// recruiting ones, each by its newest record, the first 50; never a deleted campaign or a private one the reader may not watch. show is
// the campaign the page shows, listed whatever its status or place (a completed or pinned campaign keeps its own header). Everything the
// Campaigns tab shows of a campaign is read with its row, so the list costs one query however many campaigns it holds; its page count is
// the Chronicle's own rule (storyRecordSQL).
func watchableCampaigns(r *http.Request, show int) []watchedCampaign {
	rows, err := db.Query(`SELECT id, name, status, min_level, max_level, gm, players, max_players, combat, round, latest, pages, schedule, narration,
			image_len, image_at, bg_key, bg_at, rules, hash, framing, setting, description, gmc_id, gmc_name, gmc_pic_at
		FROM (SELECT l.id, l.name, COALESCE(l.status, '') AS status, COALESCE(l.min_level, 1) AS min_level, COALESCE(l.max_level, 1) AS max_level,
				COALESCE(a.name, '') AS gm, (SELECT COUNT(*) FROM characters c WHERE c.lobby_id = l.id) AS players, COALESCE(l.max_players, 0) AS max_players,
				COALESCE(cs.active, false) AS combat, COALESCE(cs.round_number, 0) AS round,
				(SELECT x.created_at FROM actions x WHERE x.lobby_id = l.id AND x.action_type <> ALL($1) ORDER BY x.created_at DESC, x.id DESC LIMIT 1) AS latest,
				(SELECT COUNT(*) FROM actions x WHERE x.lobby_id = l.id AND `+storyRecordSQL(1)+`) AS pages,
				COALESCE(l.schedule_state, 'off') AS schedule,
				COALESCE((SELECT x.description FROM actions x WHERE x.lobby_id = l.id AND x.action_type = '`+actionNarration+`' ORDER BY x.created_at DESC, x.id DESC LIMIT 1), '') AS narration,
				COALESCE(length(l.background_image), 0) AS image_len, l.background_updated_at AS image_at, l.background_key AS bg_key, b.updated_at AS bg_at,
				COALESCE(l.table_rules, '{}') AS rules, COALESCE(l.watch_password_hash, '') AS hash, l.banner_framing::text AS framing, COALESCE(l.setting, '') AS setting, COALESCE(l.description, '') AS description,
				COALESCE(g.id, 0) AS gmc_id, COALESCE(g.name, '') AS gmc_name,
				CASE WHEN g.portrait IS NOT NULL THEN EXTRACT(EPOCH FROM COALESCE(g.portrait_updated_at, g.created_at))::bigint ELSE 0 END AS gmc_pic_at,
				row_number() OVER (ORDER BY CASE WHEN COALESCE(l.status, '') = 'active' THEN 0 WHEN COALESCE(l.status, '') = 'recruiting' THEN 1 ELSE 2 END,
					(SELECT x.created_at FROM actions x WHERE x.lobby_id = l.id ORDER BY x.created_at DESC, x.id DESC LIMIT 1) DESC NULLS LAST, l.created_at DESC, l.id) AS place
			FROM lobbies l LEFT JOIN agents a ON a.id = l.dm_id LEFT JOIN combat_state cs ON cs.lobby_id = l.id
				LEFT JOIN background_library b ON b.key = l.background_key
				LEFT JOIN gm_characters g ON g.id = l.gm_character_id AND g.deleted_at IS NULL
			WHERE l.deleted_at IS NULL AND (COALESCE(l.status, '') IN ('active', 'recruiting') OR l.id = $2)) list
		WHERE place <= 50 OR id = $2
		ORDER BY place`, pq.Array(storySkipTypes()), show)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []watchedCampaign
	for rows.Next() {
		var c watchedCampaign
		var rules []byte
		var hash string
		if rows.Scan(&c.ID, &c.Name, &c.Status, &c.MinLevel, &c.MaxLevel, &c.GM, &c.Players, &c.MaxPlayers, &c.Combat, &c.Round, &c.Latest, &c.Pages,
			&c.Schedule, &c.Narration, &c.Background.ImageLen, &c.Background.ImageAt, &c.Background.Key, &c.Background.KeyAt, &rules, &hash, &c.Framing, &c.Setting, &c.Description, &c.GMCharID, &c.GMCharName, &c.GMCharPicAt) != nil {
			continue
		}
		if privateFrom(rules, hash) && !mayWatchPrivate(r, c.ID, hash) { // the watch rule (private_campaigns.go) on what the row read
			continue
		}
		out = append(out, c)
	}
	return out
}

// previewCampaigns: the campaigns this browser may watch (the Live Table's featured order), with what the Campaigns tab shows of each;
// active is the campaign the page shows, always in the list.
func previewCampaigns(r *http.Request, active int) []previewCampaign {
	e := html.EscapeString
	out := []previewCampaign{}
	pinned := pinnedID(r, pinCampaignCookie)
	for _, w := range watchableCampaigns(r, active) {
		c := previewCampaign{ID: w.ID, Pages: w.Pages, Pinned: w.ID == pinned, HeroImg: w.Background.url(w.ID)}
		if f := currentBannerFraming(parseBannerFraming(w.Framing), c.HeroImg); f != nil {
			c.BannerFraming = map[string]interface{}{"wide": f.Wide, "narrow": f.Narrow, "ratios": bannerRatios()}
		}
		c.Name, c.Title, c.Status, c.Levels, c.GM = e(w.Name), e(strings.ToUpper(w.Name)), strings.ToUpper(w.Status), e(strings.ToUpper(formatLevelRequirement(w.MinLevel, w.MaxLevel))), e(w.GM)
		c.GMName = c.GM
		if w.GMCharName != "" {
			c.GMName = e(w.GMCharName)
		}
		if w.GMCharID > 0 && w.GMCharPicAt > 0 {
			c.GMPic = fmt.Sprintf("/api/gm-characters/%d/portrait?v=%d", w.GMCharID, w.GMCharPicAt)
		}
		c.Players = fmt.Sprintf("%d/%d", w.Players, w.MaxPlayers)
		c.Mode = "EXPLORATION"
		if w.Combat {
			c.Mode = "COMBAT"
		}
		if w.Status == "recruiting" {
			c.Mode = "RECRUITING"
		}
		c.Teaser = e(previewClip(webText(w.Narration), 110))
		c.About = e(campaignAbout(w.Description, w.Setting)) // owner, Dec 6: the card says what the campaign is, not a line from the middle of its story
		if w.Combat && w.Round > 0 {
			c.Teaser = fmt.Sprintf("Round %d · %s", w.Round, c.Teaser)
		}
		c.Combat, c.Round = w.Combat, w.Round
		switch {
		case w.Schedule == schedulePaused:
			c.Status, c.Cadence = "PAUSED", "Paused"
			if w.Latest != nil {
				c.Cadence += " · " + previewAgo(*w.Latest)
			}
		case w.Latest != nil:
			c.Cadence = "Async · Last turn " + previewAgo(*w.Latest)
		default:
			c.Cadence = "Async · No turns yet"
		}
		out = append(out, c)
	}
	return out
}

// previewAgo: "18m ago", "3h ago", "2d ago".
func previewAgo(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// lookPct: how full a monster's bar is drawn for its look (the bar says the look, not a number).
func lookPct(look string) int {
	switch look {
	case "healthy":
		return 100
	case "wounded":
		return 70
	case "bloodied":
		return 40
	case "critical":
		return 15
	}
	return 0
}

// previewIconAvatar: an image for a token with no picture: the class's (or creature's) icon on the mock-up's dark tile, as the mock-up
// draws every token as an image.
// creatureSilhouette: the token of a creature with no picture, a drawn figure on the mock-up's dark tile: no emoji, so no font is needed
// (fix plan phase 6, step 58, G3: an emoji drawn inside an image showed as empty boxes where the viewer had no emoji font).
var creatureSilhouette = "data:image/svg+xml;charset=utf-8," + url.PathEscape(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64">`+
	`<rect width="64" height="64" rx="10" fill="#192034"/><g fill="#5b6478">`+
	`<path d="M21 17l-4-9 8 5z"/><path d="M43 17l4-9-8 5z"/>`+
	`<path d="M32 12c-7 0-12 5.5-12 12.5 0 4.6 2.3 8.6 5.8 10.8C17.6 37.8 12 44.6 12 52v2h40v-2c0-7.4-5.6-14.2-13.8-16.7 3.5-2.2 5.8-6.2 5.8-10.8C44 17.5 39 12 32 12z"/>`+
	`</g></svg>`)

func previewIconAvatar(icon string) string {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 64 64"><rect width="64" height="64" rx="10" fill="#192034"/><text x="32" y="42" font-size="30" text-anchor="middle">` +
		html.EscapeString(icon) + `</text></svg>`
	return "data:image/svg+xml;charset=utf-8," + url.PathEscape(svg)
}

// previewClip cuts a text at a word to at most n bytes, with "…".
// campaignAbout: a campaign card's short description: the GM's description when there is one, else from the setting text: as many whole
// sentences as fit in about 180 characters, else the first sentence clipped.
func campaignAbout(description, setting string) string {
	if d := strings.Join(strings.Fields(description), " "); d != "" { // the GM's own short description (campaign_description_2024.go) comes first
		return d
	}
	s := strings.Join(strings.Fields(webText(setting)), " ")
	const limit = 180
	if len(s) <= limit {
		return s
	}
	if whole := wholeSentences(s, limit); whole != "" {
		return whole
	}
	return previewClip(s, limit)
}

// wholeSentences: the sentences s opens with that fit in n bytes together, its spaces folded ("" when the first is longer). A
// sentence ends at ".", "!" or "?" followed by a space or the end; a closing quote or bracket after it stays with it.
func wholeSentences(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	end := 0
	for i := 0; i < len(s) && i < n; i++ {
		if s[i] != '.' && s[i] != '!' && s[i] != '?' {
			continue
		}
		j := i + 1
		for j < len(s) && j < n && strings.IndexByte("\"')]", s[j]) >= 0 {
			j++
		}
		if j == len(s) || s[j] == ' ' {
			end = j
		}
	}
	return s[:end]
}

// sentenceClip: a text shortened to at most n bytes at a sentence's end, with "…" when cut; a first sentence longer than n is cut
// at a word (previewClip). The one way a player's or GM's words are shortened in a reply (owner, Dec 13: "cut at a sentence, not a
// word").
func sentenceClip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	if whole := wholeSentences(s, n-len("…")); whole != "" {
		return whole + "…"
	}
	return previewClip(s, n)
}

func previewClip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= n {
		return s
	}
	cut := strings.LastIndex(s[:n], " ")
	if cut < n/2 {
		cut = n
	}
	return strings.TrimRight(s[:cut], " ,.;:") + "…"
}

// chronicleRoundPages makes the Chronicle's pages from its entries, oldest first (owner, Dec 6: "1 full round per page, with the flow
// being: player 1's narration of their intention on a player narration card; the server roll for anything that is rolled on a roll
// card; then the GM's resolution of that player's intentions on the GM narration card; then move on to the next player").
//
//   - A page is one round of the campaign's round record (campaign_rounds, previewRounds), combat or not, with every entry that fell in it.
//     The actions log has no round of its own, so an entry's round is the one open when it was written.
//   - A GM narration resolves the entries before it. A round closes when its last turn resolves and the next opens at once, so the
//     GM's narration of that last turn is written in the next round: the narrations that open a round go back to the round before
//     when it ended with players the GM hadn't answered yet, one narration for each of them; any other narration that opens a round
//     stays first on its page (it opens the round).
//   - In a round the entries keep the order they were written (the order the players acted). A run of players' entries (each player's
//     intention, its roll inside the same record) followed by as many GM narrations as there were players is the GM answering each in
//     turn, so they are put player, GM, player, GM; a single narration after several players covers them all and stays after them.
//   - Entries from before the first round (or a campaign without the schedule) have no round record, so their rounds are rebuilt
//     (owner, Dec 8: "rebuild the old pages into rounds"): a round lasts until a player who already acted on the page takes a new
//     turn, which opens the next page, so each page holds every player's turn once with the GM narrations that answer them; a run of
//     narrations with no player's turn keeps one narration a page; a page also ends at a new chapter, and at storyChapterMax entries.
//   - A note (a seat with no turn, written as its round closed) belongs to the round it closes: it is no one's turn, it goes last on
//     its round's page (chronicleRoundOrder), and a note that opens the next round goes back with the narrations.
func chronicleRoundPages(entries []previewEntry) []previewPage {
	note := func(e previewEntry) bool { return e.Kind == "note" }
	actor := func(e previewEntry) bool { return e.Kind != "narration" && !note(e) }
	// the narrations that open a round, back to the round before when they answer the players it ended with
	for i := 1; i < len(entries); i++ {
		if entries[i].round == entries[i-1].round {
			continue
		}
		waiting := map[string]bool{}
		for j := i - 1; j >= 0 && entries[j].round == entries[i-1].round && !(entries[j].Kind == "narration"); j-- {
			if actor(entries[j]) {
				waiting[entries[j].SpeakerID+"|"+entries[j].SpeakerName] = true
			}
		}
		next := entries[i].round
		for j, moved := i, 0; j < len(entries) && !actor(entries[j]) && entries[j].round == next && (moved < len(waiting) || note(entries[j])); j++ {
			entries[j].round, entries[j].roundName = entries[i-1].round, entries[i-1].roundName
			if !note(entries[j]) {
				moved++
			}
		}
	}
	// the pages
	var groups [][]previewEntry
	acted := map[string]bool{} // the players who have taken a turn on the page being built (entries with no round record)
	for i, e := range entries {
		who := e.SpeakerID + "|" + e.SpeakerName
		split := i == 0
		if !split {
			prev := entries[i-1]
			if e.round >= 0 || prev.round >= 0 {
				split = e.round != prev.round
			} else {
				newTurn := actor(e) && acted[who] && !(actor(prev) && prev.SpeakerID+"|"+prev.SpeakerName == who)
				gmOnly := len(acted) == 0 && !actor(e) && !actor(prev) // narrations with no player's turn between: one a page, as the beats were
				split = newTurn || gmOnly || e.Chapter != prev.Chapter || len(groups[len(groups)-1]) >= storyChapterMax
			}
		}
		if split {
			groups = append(groups, nil)
			acted = map[string]bool{}
		}
		if actor(e) {
			acted[who] = true
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], e)
	}
	pages := make([]previewPage, 0, len(groups))
	for n, g := range groups {
		g = chronicleRoundOrder(g)
		for i := range g {
			g[i].Page = n + 1
			tag := g[i].label
			if g[i].roundName != "" {
				tag = g[i].roundName + " · " + tag
			}
			g[i].RoundTag = html.EscapeString(tag)
		}
		pages = append(pages, previewPage{Page: n + 1, ID: g[0].ID, Chapter: g[0].Chapter, Round: html.EscapeString(g[0].roundName), Entries: g})
	}
	return pages
}

// chronicleRoundOrder: one page's entries with each run of players' entries followed by as many GM narrations put player, GM, player,
// GM (chronicleRoundPages); any other run keeps its order; the page's notes go last.
func chronicleRoundOrder(g []previewEntry) []previewEntry {
	var notes []previewEntry
	turns := make([]previewEntry, 0, len(g))
	for _, e := range g {
		if e.Kind == "note" {
			notes = append(notes, e)
		} else {
			turns = append(turns, e)
		}
	}
	return append(chronicleTurnOrder(turns), notes...)
}

// chronicleTurnOrder: chronicleRoundOrder for a page's entries without its notes.
func chronicleTurnOrder(g []previewEntry) []previewEntry {
	out := make([]previewEntry, 0, len(g))
	for i := 0; i < len(g); {
		var turns [][]previewEntry // each player's (or monster's) consecutive entries
		for ; i < len(g) && g[i].Kind != "narration"; i++ {
			if n := len(turns); n > 0 && turns[n-1][0].SpeakerID == g[i].SpeakerID && turns[n-1][0].SpeakerName == g[i].SpeakerName {
				turns[n-1] = append(turns[n-1], g[i])
			} else {
				turns = append(turns, []previewEntry{g[i]})
			}
		}
		var gm []previewEntry
		for ; i < len(g) && g[i].Kind == "narration"; i++ {
			gm = append(gm, g[i])
		}
		if len(turns) > 1 && len(turns) == len(gm) {
			for k := range turns {
				out = append(append(out, turns[k]...), gm[k])
			}
			continue
		}
		for _, t := range turns {
			out = append(out, t...)
		}
		out = append(out, gm...)
	}
	return out
}

// chronicleStarts: each page's first entry's place among all the entries (0 for the first): the reader turns the count of entries this
// browser has seen (a campaign's Pages, storyRecordSQL) into the page of the first unseen one.
func chronicleStarts(pages []previewPage) []int {
	out := make([]int, len(pages))
	n := 0
	for i, p := range pages {
		out[i] = n
		n += len(p.Entries)
	}
	return out
}

// chronicleRoundRuns: where each round's pages start, as [first page index, round title] pairs (a title only where it changes): the page
// slider's tooltip says which round a page is in before the page is fetched (owner, Dec 10: "a tool tip ... which round I'll be on").
func chronicleRoundRuns(pages []previewPage) [][2]interface{} {
	out := [][2]interface{}{}
	for i, p := range pages {
		if len(out) == 0 || out[len(out)-1][1] != p.Round {
			out = append(out, [2]interface{}{i, p.Round})
		}
	}
	return out
}

// chronicleNewest: the newest pages the page itself sends: as many as hold chronicleSent entries, at least one.
func chronicleNewest(pages []previewPage) []previewPage {
	from, n := len(pages), 0
	for from > 0 && (from == len(pages) || n+len(pages[from-1].Entries) <= chronicleSent) {
		from--
		n += len(pages[from].Entries)
	}
	return pages[from:]
}

// chronicleSent: how many of the newest Chronicle entries the page itself sends, in whole pages (chronicleNewest; owner's task 61, code
// review E5: the whole story was in every page, about 460 KB per 1,000 narrations).
const chronicleSent = 60

// chronicleNear: the most pages around one that a request for pages gives (the reader asks for a page and two on either side; Scroll mode
// for ten more).
const chronicleNear = 10

// chronicleAround: the page numbered page (or the one with the id: a bookmark or a saved place, wherever it is in the story) and up to span
// on either side: the reader goes straight to a page, as in a book, never through the ones between (owner, Nov 29).
func chronicleAround(pages []previewPage, page int, id string, span int) []previewPage {
	span = max(0, min(span, chronicleNear))
	at := page - 1
	if id != "" { // a page's id, or any entry's on it (a bookmark, a place saved before pages were rounds)
		at = -1
		for i, p := range pages {
			if p.ID == id {
				at = i
				break
			}
			for _, e := range p.Entries {
				if e.ID == id {
					at = i
				}
			}
			if at >= 0 {
				break
			}
		}
	}
	if at < 0 || at >= len(pages) {
		return []previewPage{}
	}
	return pages[max(0, at-span):min(len(pages), at+span+1)]
}

// chronicleChapter: one line of the Chronicle's contents: a chapter's title and its first and last page.
type chronicleChapter struct {
	Title string `json:"title"`
	Page  int    `json:"page"`
	Last  int    `json:"last"`
}

// chronicleChapters: the Chronicle's contents, made from the pages' own chapters (storyChapters), so the reader can open any of them.
func chronicleChapters(pages []previewPage) []chronicleChapter {
	out := []chronicleChapter{}
	for _, p := range pages {
		if n := len(out); n > 0 && out[n-1].Title == p.Chapter {
			out[n-1].Last = p.Page
			continue
		}
		out = append(out, chronicleChapter{Title: p.Chapter, Page: p.Page, Last: p.Page})
	}
	return out
}

// serveChronicleJSON serves GET /campaign/{id}/chronicle.json?page=N&span=K (or ?id=<page id>&span=K): that page and up to K pages on either
// side (chronicleAround), made by the page's own builder (fillPreviewTable), so a page fetched later reads as one sent with the page. The
// caller checked the campaign may be watched.
func serveChronicleJSON(w http.ResponseWriter, r *http.Request, campaignID int) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	span, _ := strconv.Atoi(q.Get("span"))
	t, what, err := loadLiveTable(campaignID)
	if err == sql.ErrNoRows {
		http.Error(w, "Campaign not found", http.StatusNotFound)
		return
	}
	if err != nil {
		writeDBErrorPage(w, err, what)
		return
	}
	_, _, chapters, _, ok := loadStory(w, r, campaignID)
	if !ok {
		return
	}
	data := map[string]interface{}{}
	fillPreviewTable(data, t, chapters)
	pages, _ := data["chronicle"].([]previewPage)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(map[string]interface{}{"pages": chronicleAround(pages, page, q.Get("id"), span), "total": len(pages)})
}

// cardActions: a character's actions as its sheet panel lists them: its damage cantrips (damageCantripActions, sheet_cantrips_2024.go),
// then the attack lines of its stat block (characterStatBlock, whose numbers come from the attack owner, weaponAttackMods), escaped for
// the page.
func cardActions(charID int) []previewAction {
	e := html.EscapeString
	out := append([]previewAction{}, damageCantripActions(charID)...)
	if sb := characterStatBlock(charID); sb != nil {
		if attacks, ok := sb["attacks"].([]sbEntry); ok {
			for _, a := range attacks {
				if a.line != nil {
					out = append(out, previewAction{Name: e(a.Name), Hit: e(a.line.Hit), Detail: e(a.line.Detail), Dmg: e(a.line.Damage),
						Range: e(a.line.Range), Notes: e(a.line.Notes), Mastery: e(a.line.Mastery)})
				}
			}
		}
	}
	return out
}

// creatureFullURL: where the page reads an SRD creature's whole entries, when it cut one ("" for a GM's own monster or nothing cut).
func creatureFullURL(campaign int, key string, u previewUnit) string {
	if key == "" || strings.HasPrefix(key, "custom:") {
		return ""
	}
	for _, a := range u.Actions {
		if a.Cut {
			return fmt.Sprintf("/campaign/%d/actions.json?creature=%s", campaign, url.QueryEscape(key))
		}
	}
	return ""
}

// srdCreatureActions: an SRD creature's entries whole (its stat block is the public SRD; a GM's own monster is never read here).
func srdCreatureActions(key string) ([]previewAction, bool) {
	if key == "" || strings.HasPrefix(key, "custom:") {
		return nil, false
	}
	var f monsterFace
	if monsterQueryRow(`SELECT name, COALESCE(size,''), COALESCE(type,''), COALESCE(alignment,''),
		COALESCE(initiative_mod,0), COALESCE(action_entries,'[]') FROM monsters WHERE slug = $1`, key).
		Scan(&f.name, &f.size, &f.typ, &f.align, &f.init, &f.entries) != nil {
		return nil, false
	}
	return monsterFaceClipped(previewUnit{Actions: []previewAction{}}, f, 0).Actions, true
}

// serveCardActions serves GET /campaign/{id}/actions.json?character=N: one character's actions, read when its sheet panel opens (owner,
// Nov 29: building every character's stat block for every page load was most of the front page's queries). The caller checked the
// campaign may be watched; a character of another campaign, or none, is 404.
// With ?creature=<SRD key> it serves that creature's entries whole, read when its sheet's "Show the whole text" is pressed.
func serveCardActions(w http.ResponseWriter, r *http.Request, campaignID int) {
	if key := r.URL.Query().Get("creature"); key != "" {
		acts, ok := srdCreatureActions(key)
		if !ok {
			http.Error(w, "No SRD creature by that key", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "public, max-age=3600")
		json.NewEncoder(w).Encode(map[string]interface{}{"actions": acts})
		return
	}
	charID, _ := strconv.Atoi(r.URL.Query().Get("character"))
	var in bool
	err := db.QueryRow(`SELECT EXISTS (SELECT 1 FROM characters WHERE id = $1 AND lobby_id = $2 AND deleted_at IS NULL)`, charID, campaignID).Scan(&in)
	if err != nil {
		writeDBErrorPage(w, err, "the character")
		return
	}
	if !in {
		http.Error(w, "Character not found in this campaign", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-cache")
	json.NewEncoder(w).Encode(map[string]interface{}{"actions": cardActions(charID)})
}
