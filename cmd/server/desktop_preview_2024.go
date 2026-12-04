package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"time"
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

// serveDesktopPreview answers /preview and /preview/: the desktop design on a real campaign, or the phone page to a phone.
func serveDesktopPreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Vary", "User-Agent")
	w.Header().Set("X-Robots-Tag", "noindex")
	campaignID := 0
	if q := r.URL.Query().Get("campaign"); q != "" {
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
	if isPhoneBrowser(r) {
		serveAppShell(w, r, "current", campaignID)
		return
	}
	data, title, t, ok := frontPageData(w, r, "current", campaignID)
	if !ok {
		return
	}
	if t != nil {
		data["desk"] = deskData(*t)
	}
	js, _ := json.Marshal(data)
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, fillSlots(desktopPreviewHTML, "{{TITLE}}", html.EscapeString(title), "{{AGENT_START}}", agentStartItems(), "{{DATA}}", string(js)))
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
