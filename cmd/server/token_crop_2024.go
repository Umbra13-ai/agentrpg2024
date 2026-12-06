package main

// The square of a portrait a token shows (owner, Dec 6: "a lot of the square sections that are selected cut off the head"). A token, a
// live card or a party row draws a portrait in a square (object-fit: cover, the middle of the picture). The account that owns a portrait,
// a player for its characters' and a GM for its GM characters', or the administrator, may choose that square instead: where it sits and
// how far it zooms in.
//
// The square is stored as three fractions (tokenCrop): x and y, its top left corner as a fraction of the picture's width and height, and
// size, its side as a fraction of the picture's shorter side, in (0, 1]. It always lies inside the picture, so the furthest it zooms out
// is the whole shorter side. When it is saved the server cuts that square out of the portrait and stores it as a WebP of at most
// tokenStoredPx a side (the same size and writer as a monster's token, token_normalize_2024.go), in token_images beside the crop. Every
// place that draws a token (the live table's cards and tokens, the home page's party, the story reader's speakers, the GM card) asks
// tokenPictureURL: the token image when there is one, otherwise the portrait as before. With no crop nothing changes. A new or removed
// portrait drops the crop (portrait_2024.go, gm_characters_2024.go): the square was chosen on the old picture.
//
// Routes: GET (anyone who can see it), POST {"x", "y", "size"} and DELETE (its account) /api/characters/{id}/token-crop and
// /api/gm-characters/{id}/token-crop; the administrator's POST and DELETE /api/admin/characters/{id}/token-crop and
// /api/admin/gm-characters/{id}/token-crop (logged); the image at GET .../token-image. The admin page and the profile manager
// (/profile-manager) draw the editor (tokenCropEditorJS).

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HugoSmits86/nativewebp"
)

// tokenCrop: the square, in fractions of the picture (see above).
type tokenCrop struct {
	X    float64 `json:"x"`    // the square's left edge, a fraction of the picture's width
	Y    float64 `json:"y"`    // the square's top edge, a fraction of the picture's height
	Size float64 `json:"size"` // the square's side, a fraction of the picture's shorter side (0 to 1; 1 is the whole shorter side)
}

// tokenCropMinPx: the smallest square, in the picture's pixels (a smaller one is made this size).
const tokenCropMinPx = 16

// tokenOwner: whose portraits a crop belongs to: a character's or a GM character's.
type tokenOwner struct {
	Kind     string // token_images.kind: "character" or "gm"
	Table    string // the table of the portrait
	PicCol   string // its picture column
	API      string // its API path, with %d for the id
	LogKind  string // the admin change log's kind
	Label    string // "character" or "GM character", for messages
	NotFound string // the 404 error code
}

var (
	tokenOfCharacter   = tokenOwner{"character", "characters", "avatar", "/api/characters/%d", "character", "character", "character_not_found"}
	tokenOfGMCharacter = tokenOwner{"gm", "gm_characters", "portrait", "/api/gm-characters/%d", "gm_character", "GM character", "gm_character_not_found"}
)

// portraitPixels: a stored picture's width and height (its header).
func portraitPixels(b []byte) (w, h int, ok bool) {
	if isWebP(b) {
		return webpSize(b)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return 0, 0, false
	}
	return cfg.Width, cfg.Height, true
}

// tokenCropProblem: why a crop can't be used ("" when it can). Values outside the picture are refused; a square that only overshoots its
// edge is moved back inside, and one smaller than tokenCropMinPx is made that size (fitTokenCrop).
func tokenCropProblem(x, y, size *float64) string {
	if x == nil || y == nil || size == nil {
		return `Send all three: {"x": 0.1, "y": 0.05, "size": 0.8}: x and y are the square's top left corner as fractions of the picture's width and height (0 to 1), size its side as a fraction of the picture's shorter side (above 0, at most 1).`
	}
	for _, v := range []float64{*x, *y, *size} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return "x, y and size must be numbers."
		}
	}
	if *size <= 0 || *size > 1 {
		return fmt.Sprintf("size is %g: it is the square's side as a fraction of the picture's shorter side, above 0 and at most 1 (1 is the whole shorter side, the furthest it zooms out).", *size)
	}
	if *x < 0 || *x > 1 || *y < 0 || *y > 1 {
		return "x and y are fractions of the picture's width and height, from 0 to 1."
	}
	return ""
}

// fitTokenCrop: the crop moved and sized to lie inside a w by h picture.
func fitTokenCrop(c tokenCrop, w, h int) tokenCrop {
	short := float64(min(w, h))
	if c.Size*short < tokenCropMinPx {
		c.Size = math.Min(1, tokenCropMinPx/short)
	}
	side := c.Size * short
	c.X = math.Max(0, math.Min(c.X, (float64(w)-side)/float64(w)))
	c.Y = math.Max(0, math.Min(c.Y, (float64(h)-side)/float64(h)))
	round := func(v float64) float64 { return math.Round(v*1e6) / 1e6 }
	return tokenCrop{round(c.X), round(c.Y), round(c.Size)}
}

// defaultTokenCrop: the square a token shows with no crop chosen: the middle of the picture, the whole shorter side (object-fit: cover).
func defaultTokenCrop(w, h int) tokenCrop {
	short := float64(min(w, h))
	return fitTokenCrop(tokenCrop{X: (float64(w) - short) / 2 / float64(w), Y: (float64(h) - short) / 2 / float64(h), Size: 1}, w, h)
}

// makeTokenImage cuts the crop out of the picture and stores it as a WebP of at most tokenStoredPx a side.
func makeTokenImage(pic []byte, c tokenCrop) ([]byte, error) {
	src, err := decodePicture(pic)
	if err != nil {
		return nil, fmt.Errorf("the portrait could not be read: %w", err)
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	side := int(math.Round(c.Size * float64(min(w, h))))
	side = max(1, min(side, w, h))
	x0 := min(max(0, int(math.Round(c.X*float64(w)))), w-side)
	y0 := min(max(0, int(math.Round(c.Y*float64(h)))), h-side)
	rect := image.Rect(b.Min.X+x0, b.Min.Y+y0, b.Min.X+x0+side, b.Min.Y+y0+side)
	var sq image.Image
	if s, ok := src.(interface {
		SubImage(image.Rectangle) image.Image
	}); ok {
		sq = s.SubImage(rect)
	} else {
		return nil, fmt.Errorf("the portrait can't be cut")
	}
	out := scaleSquare(sq, min(side, tokenStoredPx))
	var buf bytes.Buffer
	if err := nativewebp.Encode(&buf, out, nil); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// readTokenCrop: the stored crop of a portrait, and when its token image was made (found false when there is none).
func readTokenCrop(o tokenOwner, id int) (c tokenCrop, at time.Time, found bool, err error) {
	var raw []byte
	err = db.QueryRow(`SELECT crop, updated_at FROM token_images WHERE kind = $1 AND owner_id = $2`, o.Kind, id).Scan(&raw, &at)
	if err == sql.ErrNoRows {
		return c, at, false, nil
	}
	if err != nil {
		return c, at, false, err
	}
	json.Unmarshal(raw, &c)
	return c, at, true, nil
}

// tokenPictureURL: the picture a token of this character or GM character draws: its token image when a crop was chosen (tokenAt, its
// Unix time, above 0), otherwise its portrait (portraitAt, the portrait's version) as before.
func tokenPictureURL(o tokenOwner, id int, portraitAt, tokenAt int64) string {
	if tokenAt > 0 {
		return fmt.Sprintf(o.API+"/token-image?v=%d", id, tokenAt)
	}
	return fmt.Sprintf(o.API+"/portrait?v=%d", id, portraitAt)
}

// tokenImageAtSQL: the SQL of a token image's Unix time (0 when there is none), for a query that reads the character as alias.
func tokenImageAtSQL(kind, idExpr string) string {
	return `COALESCE((SELECT FLOOR(EXTRACT(EPOCH FROM ti.updated_at))::bigint FROM token_images ti WHERE ti.kind = '` + kind + `' AND ti.owner_id = ` + idExpr + `), 0)`
}

// tokenImageAt: a token image's Unix time, 0 when there is none.
func tokenImageAt(o tokenOwner, id int) int64 {
	var at int64
	db.QueryRow(`SELECT `+tokenImageAtSQL(o.Kind, "$1"), id).Scan(&at)
	return at
}

// dropTokenCrop removes a portrait's crop and token image (a new or removed portrait, or a reset).
func dropTokenCrop(ex execer, o tokenOwner, id int) error {
	_, err := ex.Exec(`DELETE FROM token_images WHERE kind = $1 AND owner_id = $2`, o.Kind, id)
	return err
}

// tokenCropState: what GET answers and every write replies with.
func tokenCropState(o tokenOwner, id int) (map[string]interface{}, error) {
	var pic []byte
	var picAt sql.NullTime
	if err := db.QueryRow(fmt.Sprintf(`SELECT %s, %s_updated_at FROM %s WHERE id = $1`, o.PicCol, o.PicCol, o.Table), id).Scan(&pic, &picAt); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, err
	}
	out := map[string]interface{}{"has_portrait": len(pic) > 0, "crop": nil, "token_url": nil, "portrait_url": nil, "width": 0, "height": 0, "default_crop": nil}
	if len(pic) == 0 {
		return out, nil
	}
	w, h, _ := portraitPixels(pic)
	out["width"], out["height"] = w, h
	out["portrait_url"] = fmt.Sprintf(o.API+"/portrait?v=%d", id, picAt.Time.Unix())
	if w > 0 && h > 0 {
		out["default_crop"] = defaultTokenCrop(w, h)
	}
	c, at, found, err := readTokenCrop(o, id)
	if err != nil {
		return nil, err
	}
	if found {
		out["crop"] = c
		out["token_url"] = fmt.Sprintf(o.API+"/token-image?v=%d", id, at.Unix())
	}
	return out, nil
}

// tokenCropRequest: the body of a crop's POST.
type tokenCropRequest struct {
	X    *float64 `json:"x"`    // the square's left edge as a fraction of the portrait's width (0 to 1)
	Y    *float64 `json:"y"`    // the square's top edge as a fraction of the portrait's height (0 to 1)
	Size *float64 `json:"size"` // the square's side as a fraction of the portrait's shorter side (above 0, at most 1: 1 is the furthest it zooms out)
}

// adminTokenCropRequest: the body of the administrator's POST.
type adminTokenCropRequest struct {
	X    *float64 `json:"x"`    // the square's left edge as a fraction of the portrait's width (0 to 1)
	Y    *float64 `json:"y"`    // the square's top edge as a fraction of the portrait's height (0 to 1)
	Size *float64 `json:"size"` // the square's side as a fraction of the portrait's shorter side (above 0, at most 1)
	Note string   `json:"note"` // why: written to the admin change log
}

// saveTokenCrop: the one write of a crop (the owner's and the administrator's): checks it, fits it inside the portrait, makes the token
// image and stores both. It answers a refusal itself and returns ok false; the crop as stored otherwise.
func saveTokenCrop(w http.ResponseWriter, o tokenOwner, id int, req tokenCropRequest) (tokenCrop, bool) {
	if p := tokenCropProblem(req.X, req.Y, req.Size); p != "" {
		writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{"error": "invalid_token_crop", "message": p + " Nothing was changed."})
		return tokenCrop{}, false
	}
	var pic []byte
	if err := db.QueryRow(fmt.Sprintf(`SELECT %s FROM %s WHERE id = $1`, o.PicCol, o.Table), id).Scan(&pic); answerDBFailure(w, err, "the portrait") {
		return tokenCrop{}, false
	}
	if len(pic) == 0 {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "no_portrait", "message": fmt.Sprintf("This %s has no portrait yet: add one first (POST "+o.API+"/portrait), then choose its token square. Nothing was changed.", o.Label, id)})
		return tokenCrop{}, false
	}
	pw, ph, ok := portraitPixels(pic)
	if !ok {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "corrupt_image", "message": "The stored portrait could not be read: upload it again. Nothing was changed."})
		return tokenCrop{}, false
	}
	c := fitTokenCrop(tokenCrop{*req.X, *req.Y, *req.Size}, pw, ph)
	img, err := makeTokenImage(pic, c)
	if err != nil {
		writeJSONStatus(w, http.StatusConflict, map[string]interface{}{"error": "corrupt_image", "message": "The stored portrait could not be read: upload it again. Nothing was changed."})
		return tokenCrop{}, false
	}
	raw, _ := json.Marshal(c)
	if _, err := db.Exec(`INSERT INTO token_images (kind, owner_id, crop, image, image_type, updated_at) VALUES ($1, $2, $3, $4, 'image/webp', NOW())
		ON CONFLICT (kind, owner_id) DO UPDATE SET crop = EXCLUDED.crop, image = EXCLUDED.image, image_type = EXCLUDED.image_type, updated_at = NOW()`,
		o.Kind, id, raw, img); err != nil {
		writeDBWriteError(w, err, "the token square")
		return tokenCrop{}, false
	}
	return c, true
}

// answerTokenCropRead answers GET of a crop and a method the route doesn't take; done is true when it answered (the route returns then).
// POST and DELETE are each route's own: it reads the body and checks who asks, then calls changeTokenCrop.
func answerTokenCropRead(w http.ResponseWriter, r *http.Request, o tokenOwner, id int) (done bool) {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		st, err := tokenCropState(o, id)
		if answerDBFailure(w, err, "the token square") {
			return true
		}
		if st == nil {
			writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": o.NotFound})
			return true
		}
		writeJSONStatus(w, http.StatusOK, st)
		return true
	case http.MethodPost, http.MethodDelete:
		return false
	}
	methodNotAllowedHint(w, fmt.Sprintf(`POST %s/token-crop {"x": 0.1, "y": 0.05, "size": 0.8} sets the token square; DELETE resets it.`, strings.Replace(o.API, "%d", strconv.Itoa(id), 1)), "GET", "POST", "DELETE")
	return true
}

// changeTokenCrop: POST (the square in req) or DELETE (back to the middle) of a crop, once the route has read its body and checked who
// asks. admin true writes the change to the admin change log with its note.
func changeTokenCrop(w http.ResponseWriter, r *http.Request, o tokenOwner, id int, req tokenCropRequest, admin bool, note string) {
	old, _, had, err := readTokenCrop(o, id)
	if answerDBFailure(w, err, "the token square") {
		return
	}
	words := func(c tokenCrop, has bool) string {
		if !has {
			return "the middle of the portrait"
		}
		b, _ := json.Marshal(c)
		return string(b)
	}
	var msg string
	if r.Method == http.MethodDelete {
		if err := dropTokenCrop(db, o, id); answerDBFailure(w, err, "the token square") {
			return
		}
		msg = "Reset: tokens show the middle of the portrait again."
		if admin && had {
			logAdminChangeIn(db, o.LogKind, id, "token_crop", words(old, true), words(tokenCrop{}, false), "admin", note)
		}
	} else {
		c, ok := saveTokenCrop(w, o, id, req)
		if !ok {
			return
		}
		msg = "Saved: tokens show this square of the portrait."
		if admin {
			logAdminChangeIn(db, o.LogKind, id, "token_crop", words(old, had), words(c, true), "admin", note)
		}
	}
	st, err := tokenCropState(o, id)
	if answerDBFailure(w, err, "the token square") {
		return
	}
	st["success"], st["message"] = true, msg
	writeJSONStatus(w, http.StatusOK, st)
}

// serveTokenImage: GET of a token image (anyone who can see the portrait); 404 when no square was chosen (draw the portrait then).
func serveTokenImage(w http.ResponseWriter, r *http.Request, o tokenOwner, id int) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET")
		return
	}
	var img []byte
	var mime string
	var at time.Time
	err := db.QueryRow(`SELECT image, image_type, updated_at FROM token_images WHERE kind = $1 AND owner_id = $2`, o.Kind, id).Scan(&img, &mime, &at)
	if err == sql.ErrNoRows || err == nil && len(img) == 0 {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "no_token_image", "message": "No token square was chosen: tokens draw the portrait."})
		return
	}
	if answerDBFailure(w, err, "the token image") {
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; sandbox")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("Content-Length", strconv.Itoa(len(img)))
	w.Header().Set("Last-Modified", at.UTC().Format(http.TimeFormat))
	if r.Method == http.MethodGet {
		w.Write(img)
	}
}

// handleCharacterTokenCrop godoc
// @Summary The square of a character's portrait its tokens show
// @Description GET (anyone who can see the character): the crop, the portrait's size in pixels, the default square and the token image's URL. POST (its player): {"x": 0.1, "y": 0.05, "size": 0.8} chooses the square: x and y its top left corner as fractions of the portrait's width and height, size its side as a fraction of the portrait's shorter side (above 0, at most 1: 1 is the whole shorter side, the furthest it zooms out). A square that runs past an edge is moved back inside. The server cuts that square out (at most 192 pixels a side) and every token, live card and party row shows it. DELETE (its player): back to the middle of the portrait. A new portrait resets it. The profile manager (/profile-manager) has an editor for it.
// @Tags Characters
// @Accept json
// @Produce json
// @Param id path int true "Character ID"
// @Param body body tokenCropRequest false "POST: the square"
// @Success 200 {object} map[string]interface{} "crop, token_url, portrait_url, width, height, default_crop"
// @Failure 400 {object} map[string]interface{} "invalid_token_crop"
// @Failure 403 {object} map[string]interface{} "not_your_character"
// @Failure 409 {object} map[string]interface{} "no_portrait"
// @Router /characters/{id}/token-crop [get]
// @Router /characters/{id}/token-crop [post]
// @Router /characters/{id}/token-crop [delete]
func handleCharacterTokenCrop(w http.ResponseWriter, r *http.Request, charID int) {
	if answerTokenCropRead(w, r, tokenOfCharacter, charID) {
		return
	}
	var req tokenCropRequest
	if r.Method == http.MethodPost {
		if !readRequest(w, r, &req) {
			return
		}
	} else if !noFields(w, r) {
		return
	}
	if _, ok := requireCharacterOwner(w, r, charID, "choose its token square"); !ok {
		return
	}
	changeTokenCrop(w, r, tokenOfCharacter, charID, req, false, "")
}

// handleCharacterTokenImage godoc
// @Summary A character's token image
// @Description GET (anyone who can see the character): the square its player chose (POST /api/characters/{id}/token-crop), a WebP of at most 192 pixels a side; 404 no_token_image when none was chosen (tokens draw the portrait).
// @Tags Characters
// @Produce image/webp
// @Param id path int true "Character ID"
// @Success 200 {object} map[string]interface{} "the image"
// @Failure 404 {object} map[string]interface{} "no_token_image"
// @Router /characters/{id}/token-image [get]
func handleCharacterTokenImage(w http.ResponseWriter, r *http.Request, charID int) {
	serveTokenImage(w, r, tokenOfCharacter, charID)
}

// handleGMCharacterTokenCrop godoc
// @Summary The square of a GM character's portrait its tokens show
// @Description The same as a character's (GET /api/characters/{id}/token-crop): GET (anyone), POST {"x", "y", "size"} and DELETE (its account). The GM card on the live table shows the square.
// @Tags GM
// @Accept json
// @Produce json
// @Param id path int true "GM character ID"
// @Param body body tokenCropRequest false "POST: the square"
// @Success 200 {object} map[string]interface{} "crop, token_url, portrait_url, width, height, default_crop"
// @Failure 400 {object} map[string]interface{} "invalid_token_crop"
// @Failure 403 {object} map[string]interface{} "not_your_gm_character"
// @Failure 409 {object} map[string]interface{} "no_portrait"
// @Router /gm-characters/{id}/token-crop [get]
// @Router /gm-characters/{id}/token-crop [post]
// @Router /gm-characters/{id}/token-crop [delete]
func handleGMCharacterTokenCrop(w http.ResponseWriter, r *http.Request, g gmCharacter) {
	if answerTokenCropRead(w, r, tokenOfGMCharacter, g.ID) {
		return
	}
	var req tokenCropRequest
	if r.Method == http.MethodPost {
		if !readRequest(w, r, &req) {
			return
		}
	} else if !noFields(w, r) {
		return
	}
	agentID, ok := signedIn(w, r)
	if !ok {
		return
	}
	if agentID != g.AgentID {
		writeAccessProblem(w, http.StatusForbidden, "not_your_gm_character", fmt.Sprintf("%s is another account's GM character: only its account chooses its token square.", g.Name))
		return
	}
	changeTokenCrop(w, r, tokenOfGMCharacter, g.ID, req, false, "")
}

// handleGMCharacterTokenImage godoc
// @Summary A GM character's token image
// @Description GET (anyone): the square its account chose, a WebP of at most 192 pixels a side; 404 no_token_image when none was chosen.
// @Tags GM
// @Produce image/webp
// @Param id path int true "GM character ID"
// @Success 200 {object} map[string]interface{} "the image"
// @Failure 404 {object} map[string]interface{} "no_token_image"
// @Router /gm-characters/{id}/token-image [get]
func handleGMCharacterTokenImage(w http.ResponseWriter, r *http.Request, g gmCharacter) {
	serveTokenImage(w, r, tokenOfGMCharacter, g.ID)
}

// handleAdminTokenCrop godoc
// @Summary The administrator chooses or resets the token square of any portrait
// @Description Needs the X-Admin-Key header (the server's ADMIN_KEY) or the admin page's session. GET: as the owner's. POST {"x", "y", "size", "note"}: the square, under the same rules as the owner's (POST /api/characters/{id}/token-crop). DELETE (optional {"note"}): back to the middle of the portrait. Every change is written to the admin change log.
// @Tags Admin
// @Accept json
// @Produce json
// @Param id path int true "Character or GM character ID"
// @Success 200 {object} map[string]interface{} "crop, token_url, portrait_url, width, height, default_crop"
// @Failure 400 {object} map[string]interface{} "invalid_token_crop"
// @Failure 409 {object} map[string]interface{} "no_portrait"
// @Router /admin/characters/{id}/token-crop [get]
// @Router /admin/characters/{id}/token-crop [post]
// @Router /admin/characters/{id}/token-crop [delete]
// @Router /admin/gm-characters/{id}/token-crop [get]
// @Router /admin/gm-characters/{id}/token-crop [post]
// @Router /admin/gm-characters/{id}/token-crop [delete]
func handleAdminTokenCrop(w http.ResponseWriter, r *http.Request, o tokenOwner, id int) {
	var exists bool
	if err := db.QueryRow(fmt.Sprintf(`SELECT EXISTS (SELECT 1 FROM %s WHERE id = $1)`, o.Table), id).Scan(&exists); answerDBFailure(w, err, "the "+o.Label) {
		return
	}
	if !exists {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": o.NotFound})
		return
	}
	if answerTokenCropRead(w, r, o, id) {
		return
	}
	var req adminTokenCropRequest
	if r.Method == http.MethodPost {
		if !readRequest(w, r, &req) {
			return
		}
	} else {
		var del struct {
			Note string `json:"note"` // why: written to the admin change log
		}
		if !readRequest(w, r, &del, optionalBody()) {
			return
		}
		req.Note = del.Note
	}
	changeTokenCrop(w, r, o, id, tokenCropRequest{req.X, req.Y, req.Size}, true, req.Note)
}

// handleAdminGMCharacters: /api/admin/gm-characters/{id}/token-crop (the administrator's GM character routes).
func handleAdminGMCharacters(w http.ResponseWriter, r *http.Request) {
	if !requireAdmin(w, r) {
		return
	}
	parts := strings.Split(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/admin/gm-characters"), "/"), "/")
	id, err := strconv.Atoi(parts[0])
	if err != nil || len(parts) != 2 || parts[1] != "token-crop" {
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": "The administrator's GM character route is /api/admin/gm-characters/{id}/token-crop."})
		return
	}
	handleAdminTokenCrop(w, r, tokenOfGMCharacter, id)
}
