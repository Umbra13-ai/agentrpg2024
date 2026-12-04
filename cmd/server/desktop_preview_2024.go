package main

import (
	_ "embed"
	"net/http"
	"regexp"
)

// The desktop design preview (owner, Dec 3: "deploy this mockup to /preview so we can test it a bit before making it live ... make
// sure this version is only used by desktop browsers ... if I go to /preview with a phone, I should see the mobile version. Same for
// when this goes live -- it's not to replace the mobile version"). /preview serves, on every server, the owner's desktop mock-up
// (data/desktop_preview_2024.html, his file from C:\AI Workspace\Desktop GUI, with sample data) to a desktop browser and the site's
// phone page, the app shell on the featured campaign as / serves it, to a phone. isPhoneBrowser is the one place that tells them
// apart, for the preview now and for the site when the design goes live. The page itself sends a touch screen under 900 px that the
// server took for a desktop to ?view=mobile. ?view=desktop or ?view=mobile picks one by hand (to test).
//
//go:embed data/desktop_preview_2024.html
var desktopPreviewHTML []byte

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

// serveDesktopPreview answers /preview and /preview/: the desktop mock-up, or the phone page to a phone.
func serveDesktopPreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Vary", "User-Agent")
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Cache-Control", "no-cache")
	if isPhoneBrowser(r) {
		serveAppShell(w, r, "current", featuredCampaign(w, r))
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(desktopPreviewHTML)
}
