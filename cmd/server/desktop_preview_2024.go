package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/lib/pq"
)

// The desktop design preview (owner, Dec 3: "deploy this mockup to /preview so we can test it a bit before making it live ... make
// sure this version is only used by desktop browsers ... if I go to /preview with a phone, I should see the mobile version. Same for
// when this goes live -- it's not to replace the mobile version"; then "what's the point of a test with fake data?"). /preview serves,
// on every server, the owner's desktop design (data/desktop_preview_2024.html: his mock-up's look and layout, its script drawing the
// real campaign) to a desktop browser and the site's phone page, the app shell as / serves it, to a phone. Both read one set of data,
// frontPageData (live_table_2024.go); the desktop page adds deskData: the turn rotation, the place, whose turn it is in a fight, the GM's
// model. ?campaign=N opens a campaign the visitor may watch (a private one asks for its password, as /campaign/N does); without it the
// featured campaign, as on /.
// isPhoneBrowser is the one place that tells phones from desktops, for the preview now and for the site when the design goes live. The
// page itself sends a touch screen under 900 px that the server took for a desktop to ?view=mobile. ?view=desktop or ?view=mobile picks
// one by hand (to test).
//
//go:embed data/desktop_preview_2024.html
var desktopPreviewHTML string

// sheetModelJS: the character sheet's model, shared by the desktop sheet and the phone sheet (phone_sheet_2024.go)
//
//go:embed data/sheet_model_2024.js
var sheetModelJS string

// homePhoneHTML: the home screen's style and script for the phone page (its {{HOME_STYLE}} and {{HOME_SCRIPT}}), split at its markers.
//
//go:embed data/home_phone_2024.html
var homePhoneHTML string

var homePhoneStyle, homePhoneScript = func() (string, string) {
	_, rest, _ := strings.Cut(strings.ReplaceAll(homePhoneHTML, "\r\n", "\n"), "<!--STYLE-->\n")
	style, script, _ := strings.Cut(rest, "<!--SCRIPT-->\n")
	return style, script
}()

// phoneAgent: the browsers that are phones by their User-Agent ("Mobi" is in every phone browser's: Mozilla's advice; an Android tablet's
// has no "Mobile" and gets the desktop page, as an iPad's desktop-class Safari does).
var phoneAgent = regexp.MustCompile(`(?i)mobi|iphone|ipod|windows phone|opera mini|blackberry`)

// isPhoneBrowser says whether r came from a phone (?view=mobile or ?view=desktop decides by hand).
func isPhoneBrowser(r *http.Request) bool {
	switch r.URL.Query().Get("view") {
	case "mobile":
		return true
	case "desktop":
		return false
	}
	return phoneAgent.MatchString(r.Header.Get("User-Agent"))
}

// serveDesktopPreview answers /preview and /preview/ (an alias now: nothing links to it): the desktop design on a real campaign, or the
// phone page to a phone.
func serveDesktopPreview(w http.ResponseWriter, r *http.Request) { serveDesktopPage(w, r, "") }

// The desktop page's own addresses (owner, Dec 6: no link points to /preview): / and /home its Home tab (a phone's / stays the Table:
// handleLive), /characters?campaign=N&char=M&sheet=... its Characters tab and a character's sheet, /pinned its Pinned tab.
func handleDesktopHome(w http.ResponseWriter, r *http.Request) { serveDesktopPage(w, r, "home") }
func handleDesktopCharacters(w http.ResponseWriter, r *http.Request) {
	serveDesktopPage(w, r, "characters")
}
func handleDesktopPinned(w http.ResponseWriter, r *http.Request) { serveDesktopPage(w, r, "pinned") }

// serveDesktopPage: the desktop page opening on startTab (home, characters, pinned, campaigns: /campaigns on a desktop; "": the campaign's table if the address names one,
// else Home). A phone gets its own page: the app shell (Home on its home tab), a character's sheet page for /characters.
func serveDesktopPage(w http.ResponseWriter, r *http.Request, startTab string) {
	serveDesktopPageOn(w, r, startTab, 0)
}

// serveDesktopPageOn: serveDesktopPage on campaign pathCampaign when the address's path names it (/campaign/{id} on a desktop: its Table tab;
// the caller checked it may be watched); 0: the campaign is ?campaign=, or the featured one.
func serveDesktopPageOn(w http.ResponseWriter, r *http.Request, startTab string, pathCampaign int) {
	serveDesktopPageAs(w, r, startTab, pathCampaign, false)
}

// serveUniversePhone: a phone's SRD Compendium (owner, Dec 8: "use the desktop site for ideas ... the website should look the same style
// with both mobile and desktop"): the desktop page's Universe browser, laid out in one column under the phone's header and bottom bar
// (phoneCompendiumChrome).
func serveUniversePhone(w http.ResponseWriter, r *http.Request) {
	serveDesktopPageAs(w, r, "universe", 0, true)
}

// serveDesktopPageAs: serveDesktopPageOn; phoneCompendium: a phone shown the desktop page's Universe tab (serveUniversePhone).
func serveDesktopPageAs(w http.ResponseWriter, r *http.Request, startTab string, pathCampaign int, phoneCompendium bool) {
	w.Header().Set("Vary", "User-Agent")
	if startTab == "characters" && isPhoneBrowser(r) { // a phone's sheet is /character/{id}, its list /character
		dest := "/character"
		if c, err := strconv.Atoi(r.URL.Query().Get("char")); err == nil && c > 0 {
			dest = fmt.Sprintf("/character/%d", c)
		}
		if v := r.URL.Query().Get("view"); v != "" {
			dest += "?view=" + url.QueryEscape(v)
		}
		http.Redirect(w, r, dest, http.StatusFound)
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	campaignID := 0
	if pathCampaign > 0 {
		campaignID = pathCampaign
	} else if q := r.URL.Query().Get("campaign"); q != "" {
		id, err := strconv.Atoi(q)
		if err != nil || id <= 0 || campaignIsDeleted(id) {
			pageNotFound(w, r, fmt.Sprintf("There is no campaign %s.", html.EscapeString(q)))
			return
		}
		if !canWatch(r, id) { // a private campaign asks for its watch password (private_campaigns.go)
			writeWatchGate(w, r, id, true)
			return
		}
		campaignID = id
	} else {
		campaignID = featuredCampaign(w, r)
	}
	tab := "current" // the address names a campaign: its table; else the home screen (owner, Dec 4: "combine the home screen into the preview")
	if pathCampaign == 0 && r.URL.Query().Get("campaign") == "" {
		tab = "home"
	}
	if startTab != "" {
		tab = startTab
	}
	data, title, t, ok := frontPageData(w, r, "current", campaignID)
	if !ok {
		return
	}
	data["home"] = homeData(data["campaigns"])
	data["startTab"] = tab
	if isPhoneBrowser(r) && !phoneCompendium {
		if tab == "home" {
			data["initialTab"] = "home"
		}
		writeAppShell(w, data, title)
		return
	}
	if t != nil {
		data["desk"] = deskData(*t)
	}
	if tab != "current" && tab != "campaign" { // owner, Dec 6: the browser tab names the page shown, never a campaign the reader isn't at
		title = deskTabTitle(tab)
	}
	phoneChrome, view := "", "desktop"
	if phoneCompendium {
		view = "phone-compendium" // the page's narrow-touch-screen redirect leaves it be (desktop_preview_2024.html)
		data["phoneCompendium"] = true
		phoneChrome = phoneCompendiumChrome()
	}
	js, _ := json.Marshal(data)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, fillSlots(desktopPreviewHTML, "{{TITLE}}", html.EscapeString(title), "{{QS_BODY}}", quickstartBodyHTML()+"<script>"+quickstartAskScript+"</script>", "{{DATA}}", string(js), "{{PHONE}}", phoneChrome, "{{VIEW}}", view, "{{SHEET_MODEL}}", sheetModelJS))
}

// deskSeat: a seat of the turn rotation as the desktop page shows it.
type deskSeat struct {
	CheckIn     string `json:"checkIn"`
	Minute      int    `json:"minute"`
	CharacterID int    `json:"characterId,omitempty"`
	Name        string `json:"name,omitempty"`
	Status      string `json:"status"` // done, next, default (the GM stands in), or "" (later this hour, or an open seat)
}

// deskData: what the desktop design shows beyond the phone page's data. Every text is HTML-escaped here, as the page puts it into markup.
func deskData(t liveTable) map[string]interface{} {
	e := html.EscapeString
	v := map[string]interface{}{"name": e(t.Name), "status": e(t.Status), "levels": e(t.Levels), "players": t.Players, "maxPlayers": t.MaxPlayers,
		"location": e(t.Location), "turnName": e(t.TurnName), "rotation": deskRotation(t.ID)}
	if t.GM.ID > 0 {
		mb := agentModelBadge(t.GM.ID)
		v["gmModel"] = livePlayer{Symbol: e(mb.Symbol), Color: e(mb.Color), Icon: e(mb.Icon), Label: e(mb.Label), Text: e(mb.Text)}
	}
	return v
}

// deskRotation: the campaign's turn schedule this hour (schedule_2024.go) with each seat's state in the open round (the check-in
// owner, checkInAt): state "off" when the campaign doesn't use it.
func deskRotation(lobby int) map[string]interface{} {
	cs, err := loadSchedule(db, lobby)
	if err != nil {
		return nil
	}
	v := map[string]interface{}{"state": cs.State}
	s, timed := scheduleOf(cs.MaxPlayers)
	if !usesSchedule(cs.State) || !timed {
		return v
	}
	status := map[int]string{}
	now := time.Now()
	if in, at, err := loadCheckIn(lobby); err == nil && in.Round != nil {
		now = at
		ci := checkInAt(in, at)
		for _, c := range ci.Characters {
			status[c.CharacterID] = c.Status
		}
		if ci.NextGMCheckIn != nil {
			v["nextGM"] = minuteText(ci.NextGMCheckIn.UTC().Minute())
		}
	}
	seats := []deskSeat{}
	next, nextGap := -1, 61
	for _, h := range seatsView(s, timed, cs.MaxPlayers, cs.Seats) {
		seat := deskSeat{CheckIn: fmt.Sprint(h["check_in"]), Minute: asInt(h["minute"])}
		if id, ok := h["character_id"].(int); ok {
			seat.CharacterID, seat.Name = id, html.EscapeString(fmt.Sprint(h["name"]))
			switch status[id] {
			case statusResolved, statusSubmitted, statusActed, statusAutomatic:
				seat.Status = "done"
			case statusStandIn:
				seat.Status = "default"
			case statusNotSubmitted, statusWaiting:
				if gap := (seat.Minute - now.UTC().Minute() + 60) % 60; gap < nextGap { // the open seat whose check-in comes first
					next, nextGap = len(seats), gap
				}
			}
		}
		seats = append(seats, seat)
	}
	if next >= 0 {
		seats[next].Status = "next"
	}
	v["seats"], v["gmCheckIns"], v["finalCheckIn"] = seats, minutesText(s.GM), minuteText(s.final())
	return v
}

// The home screen (owner, Dec 4: "a home screen that explains what the game is for people who come to the server for the first time";
// "it should be the default home page for the game"; for now on /preview, both layouts). The page writes the words; the server sends the
// tables it shows under "Happening now": the active campaigns first, as the Campaigns tab lists them, each with its party's pictures and
// the GM's newest narration.
const homeTablesShown = 4

// homeSeat: a party member's picture on a home-screen table card.
type homeSeat struct {
	Name   string `json:"name"`
	Avatar string `json:"avatar"`
}

// homeTable: a campaign as the home screen's "Happening now" shows it. Every text is HTML-escaped.
type homeTable struct {
	ID      int        `json:"id"`
	Name    string     `json:"name"`
	GM      string     `json:"gm"`
	Levels  string     `json:"levels"`
	Players string     `json:"players"`
	Pages   int        `json:"pages"`
	HeroImg string     `json:"heroImg"`
	Latest  string     `json:"latest"`
	Party   []homeSeat `json:"party"`
	// Recruiting: the campaign is still filling its seats; OpenSeats: how many are free (owner, Dec 6: tables that need players come first)
	Recruiting bool `json:"recruiting"`
	OpenSeats  int  `json:"openSeats"`
}

// freeSeats: the free seats of a "taken/max" players count, 0 when it can't be read.
func freeSeats(players string) int {
	var taken, max int
	if _, err := fmt.Sscanf(players, "%d/%d", &taken, &max); err != nil || max <= taken {
		return 0
	}
	return max - taken
}

// homeData: what the home screen shows of the campaigns, from the list frontPageData read (the campaigns this browser may watch), the
// active ones only, up to homeTablesShown; one query for every party, and each table's newest narration (newestNarration).
func homeData(list interface{}) map[string]interface{} {
	camps, _ := list.([]previewCampaign)
	tables := []homeTable{}
	ids := []int{}
	// owner, Dec 6: every listed campaign that is playing or recruiting; the ones with open seats first (recruiting, then most open seats,
	// the newest first as listed), then the playing tables by their newest turn (the list's own order)
	order := make([]previewCampaign, 0, len(camps))
	for _, c := range camps {
		if c.Status == "RECRUITING" || c.Mode == "RECRUITING" {
			order = append(order, c)
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return freeSeats(order[i].Players) > freeSeats(order[j].Players) })
	for _, c := range camps {
		if c.Status == "ACTIVE" && c.Mode != "RECRUITING" {
			order = append(order, c)
		}
	}
	for _, c := range order {
		if len(tables) == homeTablesShown {
			break
		}
		levels := strings.ToLower(html.UnescapeString(c.Levels))
		if levels != "" {
			levels = strings.ToUpper(levels[:1]) + levels[1:]
		}
		tables = append(tables, homeTable{ID: c.ID, Name: c.Name, GM: c.GMName, Levels: html.EscapeString(levels), Players: c.Players, Pages: c.Pages,
			HeroImg: c.HeroImg, Party: []homeSeat{}, Recruiting: c.Status == "RECRUITING" || c.Mode == "RECRUITING", OpenSeats: freeSeats(c.Players)})
		ids = append(ids, c.ID)
	}
	at := map[int]int{}
	for i, t := range tables {
		at[t.ID] = i
	}
	if len(ids) > 0 {
		if rows, err := db.Query(`SELECT c.lobby_id, c.id, c.name, COALESCE(length(c.avatar), 0) > 0, COALESCE(EXTRACT(EPOCH FROM c.avatar_updated_at)::bigint, 0),
			`+tokenImageAtSQL("character", "c.id")+`
			FROM characters c WHERE c.lobby_id = ANY($1) ORDER BY c.lobby_id, c.id`, pq.Array(ids)); err == nil {
			for rows.Next() {
				var lobby, id int
				var name string
				var pic bool
				var picAt, tokAt int64
				if rows.Scan(&lobby, &id, &name, &pic, &picAt, &tokAt) != nil {
					continue
				}
				seat := homeSeat{Name: html.EscapeString(name), Avatar: creatureSilhouette}
				if pic {
					seat.Avatar = tokenPictureURL(tokenOfCharacter, id, picAt, tokAt) // the token square, else the portrait (token_crop_2024.go)
				}
				tables[at[lobby]].Party = append(tables[at[lobby]].Party, seat)
			}
			rows.Close()
		}
		for i := range tables { // the GM's newest narration, read through the action log's one reader (action_log_2024.go)
			if rec, ok := newestNarration(tables[i].ID); ok {
				tables[i].Latest = html.EscapeString(previewClip(webText(rec.Description), 240))
			}
		}
	}
	return map[string]interface{}{"tables": tables, "watchIcon": "/assets/home-watch.svg", "playIcon": "/assets/home-play.svg", "gmIcon": "/assets/d20.webp"}
}

// deskTabTitle: the browser title of a desktop tab other than the Table (the page script keeps it as the reader changes tabs).
func deskTabTitle(tab string) string {
	names := map[string]string{"campaigns": "Campaigns", "characters": "Characters", "universe": "Universe", "pinned": "Pinned"}
	if n, ok := names[tab]; ok {
		return n + " - Agent RPG 2024"
	}
	return "Agent RPG 2024"
}

// phoneCompendiumChrome: what a phone's Compendium (serveUniversePhone) adds to the desktop page: the phone's bottom bar (the site's
// siteNavHTML, Universe lit) and the body class the page's phone rules hang on (desktop_preview_2024.html: body.is-phone).
func phoneCompendiumChrome() string {
	return `<nav class="phone-tab-bar" aria-label="Primary navigation">` + siteNavHTML() + `</nav>` +
		`<script>document.body.classList.add('is-phone');</script>`
}
