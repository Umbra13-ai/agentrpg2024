package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestTokenCropFit: a crop is refused when it is not three numbers inside the picture's fractions, and a square that only runs past an
// edge (or is smaller than tokenCropMinPx) is moved back inside; the default is the middle of the picture, the whole shorter side.
func TestTokenCropFit(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	for _, bad := range [][3]*float64{{nil, f(0), f(1)}, {f(0), f(0), f(0)}, {f(0), f(0), f(-0.5)}, {f(0), f(0), f(1.01)}, {f(-0.1), f(0), f(0.5)},
		{f(0), f(1.2), f(0.5)}, {f(math.NaN()), f(0), f(0.5)}, {f(0), f(math.Inf(1)), f(0.5)}} {
		if tokenCropProblem(bad[0], bad[1], bad[2]) == "" {
			t.Errorf("%v is accepted", bad)
		}
	}
	if p := tokenCropProblem(f(0.2), f(0.1), f(1)); p != "" {
		t.Errorf("a good crop is refused: %s", p)
	}
	if c := fitTokenCrop(tokenCrop{0.9, 0.9, 0.5}, 200, 300); c.X != 0.5 || math.Abs(c.Y-(300-100)/300.0) > 1e-6 || c.Size != 0.5 {
		t.Errorf("a square past the corner is not moved inside: %+v", c)
	}
	if c := fitTokenCrop(tokenCrop{0, 0, 0.001}, 200, 300); c.Size*200 < tokenCropMinPx-1e-6 {
		t.Errorf("a tiny square is kept: %+v", c)
	}
	if c := defaultTokenCrop(200, 300); c.X != 0 || math.Abs(c.Y-50/300.0) > 1e-6 || c.Size != 1 {
		t.Errorf("the default is not the middle: %+v", c)
	}
	if c := defaultTokenCrop(400, 100); math.Abs(c.X-150/400.0) > 1e-6 || c.Y != 0 || c.Size != 1 {
		t.Errorf("the default of a wide picture is not the middle: %+v", c)
	}
	if !strings.Contains(adminPageHTML, "/*TOKEN_CROP_EDITOR*/") || !strings.Contains(adminPageHTML, "tokenSquareCard('/api/admin/characters/'") ||
		!strings.Contains(adminPageHTML, "tokenSquareCard('/api/admin/gm-characters/'") || !strings.Contains(profileManagerHTML, "/*TOKEN_CROP_EDITOR*/") {
		t.Error("the admin page or the profile manager lacks the token square editor")
	}
	// Both admin editors must refresh the header from the saved token on load, save and reset.
	if !strings.Contains(adminPageHTML, "state.token_url || state.portrait_url") || strings.Count(adminPageHTML, ".then(syncAvatar)") != 3 {
		t.Error("the admin header must follow the saved token square and fall back to the portrait on reset")
	}
	for _, want := range []string{"'wheel'", "'pointerdown'", "'pointermove'", "pinch", "type='range'", "tc-prev round", "tc-prev square", "Save token square", "Reset to the middle"} {
		if !strings.Contains(tokenCropEditorJS, want) {
			t.Errorf("the editor lacks %s", want)
		}
	}
}

// TestPostgresTokenCrop: a player chooses the token square of its own character's portrait and a GM of its own GM character's, never
// another account's; the administrator chooses anyone's (logged); bad values are refused and an overshooting square moved inside; the
// square reaches the tokens (the live table's party, the GM card) as the token image, cut to the square; a reset and a new portrait go
// back to the portrait.
func TestPostgresTokenCrop(t *testing.T) {
	testPostgres(t)
	pictureReviewOff(t) // uploads apply at once in this test
	const key = "test-admin-key-for-token-squares"
	t.Setenv("ADMIN_KEY", key)
	gm, toks, camp, chars, _ := pgFightWith(t, "tokencrop", 2)
	portrait := func(w, h int) map[string]interface{} {
		return map[string]interface{}{"image_base64": "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG(t, w, h))}
	}
	path := fmt.Sprintf("/api/characters/%d/token-crop", chars[0])

	// no portrait yet: nothing to crop
	if c, j := pgCall(t, "POST", path, toks[0], map[string]interface{}{"x": 0, "y": 0, "size": 1}); c != 409 || j["error"] != "no_portrait" {
		t.Errorf("a crop with no portrait: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/portrait", chars[0]), toks[0], portrait(200, 300)); c != 200 {
		t.Fatalf("portrait: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/portrait", chars[1]), toks[1], portrait(120, 80)); c != 200 {
		t.Fatalf("portrait: %d %v", c, j)
	}
	partyAvatar := func(charID int) string {
		_, page := pgCall(t, "GET", fmt.Sprintf("/table/%d?view=mobile", camp), "", nil)
		for _, u := range appShellData(t, fmt.Sprint(page["_body"])).Party {
			if u.ID == fmt.Sprintf("c%d", charID) {
				return u.Avatar
			}
		}
		t.Fatalf("character %d is not in the party", charID)
		return ""
	}
	if a := partyAvatar(chars[0]); !strings.Contains(a, fmt.Sprintf("/api/characters/%d/portrait?v=", chars[0])) {
		t.Errorf("with no crop the token is not the portrait: %s", a)
	}

	// GET: no crop, the size and the default
	c, j := pgCall(t, "GET", path, "", nil)
	if c != 200 || j["crop"] != nil || j["width"] != 200.0 || j["height"] != 300.0 || j["token_url"] != nil {
		t.Fatalf("GET: %d %v", c, j)
	}
	if d := j["default_crop"].(map[string]interface{}); d["size"] != 1.0 || d["x"] != 0.0 {
		t.Errorf("default: %v", d)
	}

	// another account can't; bad values are refused
	if c, j := pgCall(t, "POST", path, toks[1], map[string]interface{}{"x": 0.1, "y": 0.1, "size": 0.5}); c != 403 || j["error"] != "not_your_character" {
		t.Errorf("another player: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", path, "", map[string]interface{}{"x": 0.1, "y": 0.1, "size": 0.5}); c != 401 {
		t.Errorf("no sign-in: %d %v", c, j)
	}
	for _, bad := range []map[string]interface{}{{"x": 0.1, "y": 0.1, "size": 0}, {"x": 0.1, "y": 0.1, "size": 1.5}, {"x": -0.2, "y": 0.1, "size": 0.5},
		{"x": 0.1, "size": 0.5}, {"x": "left", "y": 0.1, "size": 0.5}, {"x": 0.1, "y": 0.1, "size": 0.5, "zoom": 2}} {
		if c, j := pgCall(t, "POST", path, toks[0], bad); c != 400 {
			t.Errorf("%v: %d %v", bad, c, j)
		}
	}
	if c, j := pgCall(t, "PUT", path, toks[0], map[string]interface{}{"x": 0.1, "y": 0.1, "size": 0.5}); c != 405 || j["error"] != "method_not_allowed" {
		t.Errorf("PUT: %d %v", c, j)
	}
	if c, _ := pgCall(t, "GET", path, "", nil); c != 200 {
		t.Fatal("GET after refusals")
	} else if _, j := pgCall(t, "GET", path, "", nil); j["crop"] != nil {
		t.Errorf("a refused crop was saved: %v", j)
	}

	// the owner sets it: a square past the corner is moved inside (x 0.9 of 200 px with a 100 px side: 0.5)
	c, j = pgCall(t, "POST", path, toks[0], map[string]interface{}{"x": 0.9, "y": 0.05, "size": 0.5})
	if c != 200 || j["success"] != true {
		t.Fatalf("set: %d %v", c, j)
	}
	if cr := j["crop"].(map[string]interface{}); cr["x"] != 0.5 || cr["y"] != 0.05 || cr["size"] != 0.5 {
		t.Errorf("stored crop: %v", cr)
	}
	tokenURL := fmt.Sprint(j["token_url"])
	if !strings.HasPrefix(tokenURL, fmt.Sprintf("/api/characters/%d/token-image?v=", chars[0])) {
		t.Errorf("token_url: %s", tokenURL)
	}
	// the token image is the square, cut out (100 by 100 pixels), and the party's token draws it
	r := httptest.NewRequest("GET", tokenURL, nil)
	r.RemoteAddr = "10.66.1.1:1234"
	w := httptest.NewRecorder()
	newServer("").Handler.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/webp" {
		t.Fatalf("token image: %d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if img, err := decodePicture(w.Body.Bytes()); err != nil || img.Bounds().Dx() != 100 || img.Bounds().Dy() != 100 {
		t.Errorf("token image: %v %v", err, img)
	} else {
		// testPNG paints red = x*3: the square starts at x 100, so its left column is red 300 mod 256 = 44, not the picture's 0
		if rr, _, _, _ := img.At(0, 50).RGBA(); uint8(rr>>8) != byte((100*3)%256) {
			t.Errorf("the token image is not cut from x 100: red %d", rr>>8)
		}
	}
	if a := partyAvatar(chars[0]); a != tokenURL {
		t.Errorf("the party token doesn't draw the square: %s, want %s", a, tokenURL)
	}
	if a := partyAvatar(chars[1]); !strings.Contains(a, "/portrait?v=") {
		t.Errorf("the other character's token changed: %s", a)
	}

	// the owner resets it: the token is the portrait again
	if c, j := pgCall(t, "DELETE", path, toks[0], nil); c != 200 || j["crop"] != nil {
		t.Errorf("reset: %d %v", c, j)
	}
	if a := partyAvatar(chars[0]); !strings.Contains(a, "/portrait?v=") {
		t.Errorf("after the reset the token is not the portrait: %s", a)
	}

	// a new portrait drops the square
	pgCall(t, "POST", path, toks[0], map[string]interface{}{"x": 0, "y": 0, "size": 0.4})
	pgCall(t, "POST", fmt.Sprintf("/api/characters/%d/portrait", chars[0]), toks[0], portrait(210, 300))
	if _, j := pgCall(t, "GET", path, "", nil); j["crop"] != nil || j["width"] != 210.0 {
		t.Errorf("a new portrait kept the old square: %v", j)
	}

	// the administrator sets another account's character's square; it is logged
	admin := func(method, p string, body interface{}) (int, map[string]interface{}) {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, p, bytes.NewReader(b))
		r.RemoteAddr = "10.66.2.1:1234"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Admin-Key", key)
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	checkHeader := func(kind string, id int, image string) {
		t.Helper()
		path := fmt.Sprintf("/api/admin/%s/%d", kind, id)
		code, detail := admin("GET", path, nil)
		want := fmt.Sprintf("/api/%s/%d/%s?v=", kind, id, image)
		if code != 200 || !strings.HasPrefix(fmt.Sprint(detail["picture_url"]), want) {
			t.Errorf("editor %s: %d picture %v want %s", kind, code, detail["picture_url"], want)
		}
	}
	apath := fmt.Sprintf("/api/admin/characters/%d/token-crop", chars[1])
	if c, j := admin("POST", apath, map[string]interface{}{"x": 0.2, "y": 0, "size": 1, "note": "head was cut off"}); c != 200 || j["crop"] == nil {
		t.Fatalf("admin set: %d %v", c, j)
	}
	checkHeader("characters", chars[1], "token-image")
	var logged int
	pgDB.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind = 'character' AND row_id = $1 AND field = 'token_crop' AND note = 'head was cut off'`, chars[1]).Scan(&logged)
	if logged != 1 {
		t.Errorf("the admin's change is not logged: %d", logged)
	}
	if a := partyAvatar(chars[1]); !strings.Contains(a, "/token-image?v=") {
		t.Errorf("the admin's square doesn't reach the token: %s", a)
	}
	if c, j := admin("POST", apath, map[string]interface{}{"x": 0.2, "y": 0, "size": 2}); c != 400 {
		t.Errorf("admin bad size: %d %v", c, j)
	}
	if c, _ := pgCall(t, "POST", apath, toks[1], map[string]interface{}{"x": 0, "y": 0, "size": 1}); c != 403 { // a signed-in player who is no admin (Dec 8: admin agents sign in with their token)
		t.Errorf("the admin route with a player's token: %d", c)
	}
	if c, j := admin("DELETE", apath, map[string]interface{}{"note": "back"}); c != 200 || j["crop"] != nil {
		t.Errorf("admin reset: %d %v", c, j)
	}

	checkHeader("characters", chars[1], "portrait")
	// a GM character: its account sets it, another account can't, the admin can; the GM card draws it
	gmID := campaignGMCharacterID(camp)
	if gmID == 0 {
		t.Fatal("the campaign has no GM character")
	}
	gpath := fmt.Sprintf("/api/gm-characters/%d/token-crop", gmID)
	if c, j := pgCall(t, "POST", gpath, gm, map[string]interface{}{"x": 0, "y": 0, "size": 1}); c != 409 {
		t.Errorf("a GM character with no portrait: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", fmt.Sprintf("/api/gm-characters/%d/portrait", gmID), gm, portrait(160, 240)); c != 200 {
		t.Fatalf("GM portrait: %d %v", c, j)
	}
	if p := fmt.Sprint(previewGMCharacter(camp)["portrait"]); !strings.Contains(p, "/portrait?v=") {
		t.Errorf("with no crop the GM card is not the portrait: %s", p)
	}
	if c, j := pgCall(t, "POST", gpath, toks[0], map[string]interface{}{"x": 0, "y": 0, "size": 1}); c != 403 || j["error"] != "not_your_gm_character" {
		t.Errorf("a player sets the GM's square: %d %v", c, j)
	}
	if c, j := pgCall(t, "POST", gpath, gm, map[string]interface{}{"x": 0, "y": 0.1, "size": 0.75}); c != 200 {
		t.Fatalf("GM set: %d %v", c, j)
	}
	if p := fmt.Sprint(previewGMCharacter(camp)["portrait"]); !strings.Contains(p, fmt.Sprintf("/api/gm-characters/%d/token-image?v=", gmID)) {
		t.Errorf("the GM card doesn't draw the square: %s", p)
	}
	if c, j := admin("POST", fmt.Sprintf("/api/admin/gm-characters/%d/token-crop", gmID), map[string]interface{}{"x": 0, "y": 0, "size": 0.5, "note": "admin"}); c != 200 ||
		j["crop"].(map[string]interface{})["size"] != 0.5 {
		t.Errorf("admin sets the GM's square: %d %v", c, j)
	}
	checkHeader("gm-characters", gmID, "token-image")
	if c, _ := pgCall(t, "DELETE", gpath, gm, nil); c != 200 {
		t.Error("GM reset")
	}
	checkHeader("gm-characters", gmID, "portrait")
	if p := fmt.Sprint(previewGMCharacter(camp)["portrait"]); !strings.Contains(p, "/portrait?v=") {
		t.Errorf("after the reset the GM card is not the portrait: %s", p)
	}

	// the profile manager page
	if c, j := pgCall(t, "GET", "/profile-manager", "", nil); c != 200 || !strings.Contains(fmt.Sprint(j["_body"]), "function tokenCropEditor(") {
		t.Errorf("the profile manager: %d", c)
	}
}
