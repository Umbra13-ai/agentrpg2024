package main

import (
	"bytes"
	"database/sql"
	"fmt"
	"image"
	"net/http"
	"strconv"
	"strings"

	"github.com/gen2brain/webp"
	xdraw "golang.org/x/image/draw"
)

// campaign_background_2024.go: the one owner of a campaign's background picture (the scene behind the Live Table's header) and of its writes.
// The administrator sets it (POST, PUT and DELETE /api/admin/campaigns/{id}/background, the admin page's Background card, written to the admin
// change log); everyone who may watch the campaign reads it (GET /api/campaigns/{id}/background, gated like every read under /api/campaigns/{id}/,
// so a private campaign's picture is private too). With none set the page shows the site's dragon (defaultBackground). What a picture may be is
// `checkImage` (portrait_2024.go) with `backgroundRule`, then `normalizeBackground`: every background is stored as a 1920 by 1080 WebP. Nothing else writes the
// background columns (TestNoOtherBackgroundWriter).

const (
	defaultBackground     = "/assets/hero.webp"
	maxBackgroundBytes    = 5 * 1024 * 1024
	maxBackgroundBodySize = 8 * 1024 * 1024 // request body (covers base64 overhead)
)

// backgroundRule: what may be sent in. What is stored is always backgroundW by backgroundH, a WebP (normalizeBackground), so the size and shape
// of what comes in only decide how much is cropped. The WebP is lossy (backgroundQuality): a scene is a painting, not a token, and lossless would be
// 1.5 to 2 MB where this is 100 to 200 KB (the encoder, gen2brain/webp, is libwebp compiled to WebAssembly: it needs no C compiler, so the build
// stays CGO_ENABLED=0).
var backgroundRule = imageRule{MaxBytes: maxBackgroundBytes, MinPx: 320, MaxPx: 4096,
	Best: "1920 by 1080 pixels (16 by 9) is stored as it is; any other picture is scaled to cover that and the edges are cropped"}

// The stored size of every background (owner, Nov 26: "lock it at 1920x1080 and then convert the upload to webp").
const (
	backgroundW = 1920
	backgroundH = 1080
	// backgroundQuality: the lossy WebP's quality (0 to 100): 85 is a close copy of the scene at about a tenth of the lossless size.
	backgroundQuality = 85
)

// normalizeBackground returns the picture to store: scaled to cover backgroundW by backgroundH, the overflow cropped evenly from both sides
// (the scene's centre stays), written as a lossy WebP, and a sentence saying what was done. checkImage has passed the picture. A WebP that
// is already exactly that size is kept as it is.
func normalizeBackground(imageBytes []byte, mime string) (stored []byte, storedMime, note string, err error) {
	src, err := decodePicture(imageBytes)
	if err != nil {
		return nil, "", "", fmt.Errorf("the picture could not be read: %w", err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w == backgroundW && h == backgroundH && mime == "image/webp" {
		return imageBytes, mime, "", nil
	}
	// the source area that has the stored shape, centred: the largest such rectangle inside the picture
	cw, ch := w, h
	if w*backgroundH > h*backgroundW { // wider than 16:9: cut the sides
		cw = h * backgroundW / backgroundH
	} else { // taller: cut the top and bottom
		ch = w * backgroundH / backgroundW
	}
	crop := image.Rect(b.Min.X+(w-cw)/2, b.Min.Y+(h-ch)/2, b.Min.X+(w-cw)/2+cw, b.Min.Y+(h-ch)/2+ch)
	out := image.NewRGBA(image.Rect(0, 0, backgroundW, backgroundH))
	xdraw.CatmullRom.Scale(out, out.Bounds(), src, crop, xdraw.Src, nil)
	var buf bytes.Buffer
	if err := webp.Encode(&buf, out, webp.Options{Quality: backgroundQuality, Method: 4}); err != nil {
		return nil, "", "", err
	}
	note = fmt.Sprintf("Stored as a %d by %d WebP (it was %d by %d, %d KB, now %d KB).", backgroundW, backgroundH, w, h, (len(imageBytes)+1023)/1024, (buf.Len()+1023)/1024)
	if cw != w || ch != h {
		note += " The picture was not 16 by 9, so its edges were cropped (the centre is kept)."
	}
	return buf.Bytes(), "image/webp", note, nil
}

// saveBackground writes a checked image as the campaign's background.
func saveBackground(campaignID int, imageBytes []byte, mime string) error {
	_, err := db.Exec(`UPDATE lobbies SET background_image = $1, background_type = $2, background_updated_at = NOW() WHERE id = $3`, imageBytes, mime, campaignID)
	return err
}

// clearBackground removes it: the page goes back to the default.
func clearBackground(campaignID int) error {
	_, err := db.Exec(`UPDATE lobbies SET background_image = NULL, background_type = NULL, background_updated_at = NULL WHERE id = $1`, campaignID)
	return err
}

// hasBackground: the campaign has a background of its own.
func hasBackground(campaignID int) bool {
	var n int
	db.QueryRow(`SELECT COALESCE(length(background_image), 0) FROM lobbies WHERE id = $1`, campaignID).Scan(&n)
	return n > 0
}

// backgroundURL is the picture the Live Table shows: the administrator's upload (with its change time, so a new one is fetched), else the
// campaign's pick from the library (background_library_2024.go), else the default.
func backgroundURL(campaignID int) string {
	var b storedBackground
	db.QueryRow(`SELECT `+storedBackgroundColumns+` FROM lobbies l LEFT JOIN background_library b ON b.key = l.background_key WHERE l.id = $1`, campaignID).
		Scan(&b.ImageLen, &b.ImageAt, &b.Key, &b.KeyAt)
	return b.url(campaignID)
}

// storedBackground: what a campaign row holds of its picture (its own upload, its pick from the library); storedBackgroundColumns reads
// it over lobbies l LEFT JOIN background_library b, so a list of campaigns reads it with each row.
type storedBackground struct {
	ImageLen int
	ImageAt  sql.NullTime
	Key      sql.NullString
	KeyAt    sql.NullTime
}

const storedBackgroundColumns = `COALESCE(length(l.background_image), 0), l.background_updated_at, l.background_key, b.updated_at`

// url: the administrator's upload, else the pick from the library, else the default scene.
func (b storedBackground) url(campaignID int) string {
	if b.ImageLen > 0 {
		return fmt.Sprintf("/api/campaigns/%d/background?v=%d", campaignID, b.ImageAt.Time.Unix())
	}
	if b.Key.Valid && b.KeyAt.Valid && b.Key.String != "" {
		return fmt.Sprintf("/backgrounds/%s.webp?v=%d", b.Key.String, b.KeyAt.Time.Unix())
	}
	return defaultBackground
}

// handleCampaignBackground godoc
// @Summary A campaign's background picture, or change its pick from the library
// @Description GET: the picture behind the Live Table's header, as its image: the one the administrator uploaded, else (a redirect to) the campaign's pick from the background library; 404 `no_background` when it has neither and the page shows the default scene. Private campaigns need the watch password or a seat, like every read under /api/campaigns/{id}/. POST (the campaign's GM): pick a background from the library by its key (GET /api/backgrounds lists them), or "" for the default scene. Only the administrator uploads a picture of a campaign's own (POST /api/admin/campaigns/{id}/background), and while it has one the page shows that.
// @Tags Campaigns
// @Param id path int true "Campaign ID"
// @Body The library background to show: its key, or "" for the default scene
// @Success 200 {file} binary "The image, with its Content-Type"
// @Failure 404 {object} map[string]interface{} "No background set"
// @Router /campaigns/{id}/background [get]
// @Router /campaigns/{id}/background [post]
func handleCampaignBackground(w http.ResponseWriter, r *http.Request, campaignID int) {
	if r.Method == http.MethodPost {
		if _, ok := requireCampaignGM(w, r, campaignID, "change the campaign's background"); !ok {
			return
		}
		var req struct {
			Background *string `json:"background"` // the key of a background in the library (GET /api/backgrounds), or "" for the default scene
		}
		if !readRequest(w, r, &req) {
			return
		}
		if req.Background == nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "background_required", "message": "Send {\"background\": \"<key>\"} (keys: GET /api/backgrounds), or \"\" for the default scene. Nothing was changed."})
			return
		}
		key, err := setLibraryBackground(campaignID, strings.TrimSpace(*req.Background))
		if err != nil {
			if answerHelperDBFailure(w, err) {
				return
			}
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_background", "message": err.Error() + ". Nothing was changed."})
			return
		}
		reply := map[string]interface{}{"success": true, "background": backgroundChoiceView(campaignID, key, "chosen by the GM", ""), "background_url": backgroundURL(campaignID)}
		if hasBackground(campaignID) {
			reply["note"] = "The administrator gave this campaign a picture of its own, which the page shows instead; your pick shows if that is removed."
		}
		writeJSONStatus(w, http.StatusOK, reply)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "method_not_allowed"})
		return
	}
	var data []byte
	var mime sql.NullString
	var updated sql.NullTime
	err := db.QueryRow(`SELECT background_image, background_type, background_updated_at FROM lobbies WHERE id = $1`, campaignID).Scan(&data, &mime, &updated)
	if err != nil || len(data) == 0 || !mime.Valid {
		if answerDBFailure(w, err, "the campaign") {
			return
		}
		if key, at := libraryBackgroundOf(campaignID); key != "" {
			http.Redirect(w, r, fmt.Sprintf("/backgrounds/%s.webp?v=%d", key, at.Unix()), http.StatusFound)
			return
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "no_background"})
		return
	}
	w.Header().Set("Content-Type", mime.String)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; sandbox")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	if updated.Valid {
		w.Header().Set("Last-Modified", updated.Time.UTC().Format(http.TimeFormat))
	}
	if r.Method == http.MethodGet {
		w.Write(data)
	}
}

// handleAdminBackground serves POST and PUT (set or replace) and DELETE (remove) of /api/admin/campaigns/{id}/background. The words of this
// route are written in tools/build_swagger.py; the request and the reply come from the code.
func handleAdminBackground(w http.ResponseWriter, r *http.Request, id int) {
	if adminRow("lobbies", id) == nil {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "campaign_not_found"})
		return
	}
	had := hasBackground(id)
	pick, _ := libraryBackgroundOf(id)
	words := func(has bool, key string) string {
		if has {
			return "a background"
		}
		if key != "" {
			return "the library's " + key
		}
		return "the default background"
	}
	switch r.Method {
	case http.MethodPost, http.MethodPut:
		var req struct {
			ImageBase64 string `json:"image_base64"` // the image as base64 (a data: URL is accepted); or send the raw PNG, JPEG or WebP bytes with their Content-Type instead
			Library     string `json:"library"`      // instead of an image: the key of a background in the library (GET /api/admin/backgrounds); the campaign's own picture is removed
			Note        string `json:"note"`         // why: written to the admin change log
		}
		var imageBytes []byte
		if strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
			if !readRequest(w, r, &req) {
				return
			}
			if req.Library != "" { // a scene from the library in place of the campaign's own picture (background_library_2024.go)
				if _, err := setLibraryBackground(id, req.Library); err != nil {
					if answerHelperDBFailure(w, err) {
						return
					}
					writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "unknown_background", "message": err.Error() + ". Nothing was changed."})
					return
				}
				if had {
					if err := clearBackground(id); err != nil {
						writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"})
						return
					}
				}
				logAdminChangeIn(db, "campaign", id, "background", words(had, pick), words(false, req.Library), "admin", req.Note)
				writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "background_url": backgroundURL(id), "message": "The campaign shows the library's " + req.Library + "."})
				return
			}
			var ref *portraitRefusal
			if imageBytes, ref = decodePortraitBase64(req.ImageBase64); ref != nil {
				writeJSONStatus(w, ref.Status, ref.Body)
				return
			}
		} else {
			raw, tooBig := bodyBytes(r, maxBackgroundBodySize)
			if tooBig {
				writeJSONStatus(w, http.StatusRequestEntityTooLarge, map[string]interface{}{"error": "image_too_large", "max_bytes": maxBackgroundBytes,
					"message": "The image is over 5 MB. Make it smaller (" + backgroundRule.Best + ") and send it again."})
				return
			}
			imageBytes = raw
		}
		mime, _, ref := checkImage(imageBytes, backgroundRule)
		if ref != nil {
			writeJSONStatus(w, ref.Status, ref.Body)
			return
		}
		imageBytes, mime, shapeNote, nerr := normalizeBackground(imageBytes, mime)
		if nerr != nil {
			writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "corrupt_image", "message": "The image could not be read: the file looks damaged. Save it again and resend it. Nothing was changed."})
			return
		}
		if err := saveBackground(id, imageBytes, mime); err != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"})
			return
		}
		logAdminChangeIn(db, "campaign", id, "background", words(had, pick), fmt.Sprintf("a background (%s, %d bytes)", mime, len(imageBytes)), "admin", req.Note)
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "content_type": mime, "bytes": len(imageBytes),
			"background_url": fmt.Sprintf("/api/campaigns/%d/background", id), "note": nilIfEmpty(shapeNote)})
	case http.MethodDelete:
		var req struct {
			Note string `json:"note"` // why: written to the admin change log
		}
		if !readRequest(w, r, &req, optionalBody()) {
			return
		}
		if !had && pick == "" {
			writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": "The campaign shows the default scene already: nothing to remove."})
			return
		}
		if err := clearBackground(id); err != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"})
			return
		}
		if _, err := setLibraryBackground(id, ""); err != nil {
			writeJSONStatus(w, http.StatusInternalServerError, map[string]interface{}{"error": "save_failed"})
			return
		}
		logAdminChangeIn(db, "campaign", id, "background", words(had, pick), words(false, ""), "admin", req.Note)
		writeJSONStatus(w, http.StatusOK, map[string]interface{}{"success": true, "message": "The background is removed: the page shows the default scene."})
	default:
		writeJSONStatus(w, http.StatusMethodNotAllowed, map[string]interface{}{"error": "method_not_allowed"})
	}
}
