package main

// A campaign's banner framing (owner, Dec 6): which part of its background picture the banner at the top of the desktop Table page shows.
// The banner (desktop_preview_2024.html, .hero-frame / #hero-art) is 235 px high and as wide as the page's main column, so its shape
// changes with the window and a different part of the picture shows at each size. The administrator chooses the part at the two ends:
//
//   - the widest window: the main column stops growing at 1380 px (max-w-[1380px]) less its padding of 24 px each side (lg:px-6), so the
//     banner is at most 1332 by 235 px; the picture fills it inside its 1 px border, 1330 by 233 px, a ratio of 1330/233 = 5.708;
//   - the narrowest window: the desktop layout starts at the lg breakpoint, a 1024 px window (lg:h-screen, no page scroll bar), less the
//     same padding, so the banner is 976 by 235 px, 974 by 233 inside its border, a ratio of 974/233 = 4.180.
//
// (Measured in the page at 1440 and 1024 px windows: #hero-banner's clientWidth by clientHeight.)
//
// A framing is two rectangles of the picture, x, y and w as fractions of its width and height, the height following from the ratio
// (h = w × the picture's width/height ÷ the ratio). The page (frameHero in desktop_preview_2024.html) puts between the two by where the
// banner's ratio sits between the ends, and outside them it keeps the nearer end's. It is kept with the picture it was made for: a new
// picture or another library scene shows centred, as before, until the administrator frames it again. Phones (their own page) are unchanged.
//
// The administrator reads, sets and resets it at /api/admin/campaigns/{id}/banner-framing (the admin page's Banner framing, in the
// campaign editor's background panel); every change goes to the admin change log with its note.

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
)

const (
	bannerRatioWide   = 1330.0 / 233.0 // the banner's picture at the widest window: 1380 px column less 2 × 24 px padding and its border, 233 px high
	bannerRatioNarrow = 974.0 / 233.0  // the banner's picture at the narrowest desktop window: 1024 px less 2 × 24 px padding and its border
)

// bannerRect: a part of the picture, as fractions of its width (X, W) and its height (Y); its height follows from the banner's ratio.
type bannerRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
}

// bannerFraming: the two ends, and the picture they were made for (its address, with its change time).
type bannerFraming struct {
	Wide   bannerRect `json:"wide"`
	Narrow bannerRect `json:"narrow"`
	For    string     `json:"for"`
}

// bannerRatios: the two ratios, for the pages.
func bannerRatios() map[string]float64 {
	return map[string]float64{"wide": bannerRatioWide, "narrow": bannerRatioNarrow}
}

// valid: a rectangle inside the picture, of a usable size. The height isn't checked here: it depends on the picture's shape, and the page
// keeps it inside the picture whatever was stored.
func (b bannerRect) valid() bool {
	const eps = 1e-6
	for _, v := range []float64{b.X, b.Y, b.W} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return b.W >= 0.02 && b.W <= 1+eps && b.X >= -eps && b.X+b.W <= 1+eps && b.Y >= -eps && b.Y < 1
}

// storedBannerFraming: the campaign's framing as stored, or nil.
func storedBannerFraming(campaignID int) *bannerFraming {
	var raw sql.NullString
	if db.QueryRow(`SELECT banner_framing::text FROM lobbies WHERE id = $1`, campaignID).Scan(&raw) != nil {
		return nil
	}
	return parseBannerFraming(raw)
}

func parseBannerFraming(raw sql.NullString) *bannerFraming {
	if !raw.Valid || raw.String == "" || raw.String == "null" {
		return nil
	}
	var f bannerFraming
	if json.Unmarshal([]byte(raw.String), &f) != nil || !f.Wide.valid() || !f.Narrow.valid() {
		return nil
	}
	return &f
}

// currentBannerFraming: the framing when it was made for the picture the campaign shows now (url), else nil.
func currentBannerFraming(f *bannerFraming, url string) *bannerFraming {
	if f == nil || f.For != url {
		return nil
	}
	return f
}

func (f *bannerFraming) words() string {
	if f == nil {
		return "centred (no framing)"
	}
	return fmt.Sprintf("widest x %.3f y %.3f w %.3f; narrowest x %.3f y %.3f w %.3f", f.Wide.X, f.Wide.Y, f.Wide.W, f.Narrow.X, f.Narrow.Y, f.Narrow.W)
}

// handleAdminBannerFraming serves GET, POST and DELETE of /api/admin/campaigns/{id}/banner-framing. The words of this route are written in
// tools/build_swagger.py; the request and the reply come from the code.
func handleAdminBannerFraming(w http.ResponseWriter, r *http.Request, id int) {
	if adminRow("lobbies", id) == nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "campaign_not_found"})
		return
	}
	url := backgroundURL(id)
	stored := storedBannerFraming(id)
	had := currentBannerFraming(stored, url)
	reply := func(msg string) map[string]interface{} {
		return map[string]interface{}{"success": true, "banner_framing": currentBannerFraming(storedBannerFraming(id), url), "banner_ratios": bannerRatios(),
			"background_url": url, "message": nilIfEmpty(msg)}
	}
	switch r.Method {
	case http.MethodGet:
		writeJSONStatus(w, http.StatusOK, reply(""))
	case http.MethodPost, http.MethodPut:
		var req struct {
			Wide   *bannerRect `json:"wide"`   // the part shown at the widest window: x, y, w as fractions of the picture's width and height
			Narrow *bannerRect `json:"narrow"` // the part shown at the narrowest desktop window
			Note   string      `json:"note"`   // why: written to the admin change log
		}
		if !readRequest(w, r, &req) {
			return
		}
		if req.Wide == nil || req.Narrow == nil || !req.Wide.valid() || !req.Narrow.valid() {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "bad_framing",
				"message": "Send wide and narrow, each {x, y, w} as fractions of the picture: w from 0.02 to 1, x from 0 to 1 - w, y from 0 to under 1. Nothing was changed."})
			return
		}
		f := &bannerFraming{Wide: *req.Wide, Narrow: *req.Narrow, For: url}
		b, _ := json.Marshal(f)
		if _, err := db.Exec(`UPDATE lobbies SET banner_framing = $1::jsonb WHERE id = $2`, string(b), id); err != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"})
			return
		}
		logAdminChangeIn(db, "campaign", id, "banner_framing", had.words(), f.words(), "admin", req.Note)
		writeJSONStatus(w, http.StatusOK, reply("The banner shows these parts of the picture now."))
	case http.MethodDelete:
		var req struct {
			Note string `json:"note"` // why: written to the admin change log
		}
		if !readRequest(w, r, &req, optionalBody()) {
			return
		}
		if stored == nil {
			writeJSONStatus(w, http.StatusOK, reply("The banner shows the picture centred already: nothing to reset."))
			return
		}
		if _, err := db.Exec(`UPDATE lobbies SET banner_framing = NULL WHERE id = $1`, id); err != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"})
			return
		}
		logAdminChangeIn(db, "campaign", id, "banner_framing", had.words(), (*bannerFraming)(nil).words(), "admin", req.Note)
		writeJSONStatus(w, http.StatusOK, reply("The banner shows the picture centred again."))
	default:
		methodNotAllowed(w, "GET", "POST", "PUT", "DELETE")
	}
}
