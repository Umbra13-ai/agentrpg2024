package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http/httptest"
	"testing"
)

// A rectangle is kept only inside the picture and of a usable size; a framing applies only to the picture it was made for.
func TestBannerFramingRules(t *testing.T) {
	for _, c := range []struct {
		r  bannerRect
		ok bool
	}{
		{bannerRect{0, 0, 1}, true}, {bannerRect{0.2, 0.3, 0.6}, true}, {bannerRect{0.5, 0, 0.6}, false}, {bannerRect{-0.1, 0, 0.5}, false},
		{bannerRect{0, 1, 0.5}, false}, {bannerRect{0, 0, 0.01}, false}, {bannerRect{0, 0, 1.2}, false}, {bannerRect{math.NaN(), 0, 0.5}, false},
	} {
		if c.r.valid() != c.ok {
			t.Errorf("%+v valid = %v, want %v", c.r, !c.ok, c.ok)
		}
	}
	f := &bannerFraming{Wide: bannerRect{0, 0.2, 1}, Narrow: bannerRect{0.1, 0.1, 0.8}, For: "/backgrounds/a.webp?v=1"}
	if currentBannerFraming(f, "/backgrounds/a.webp?v=1") == nil || currentBannerFraming(f, "/backgrounds/a.webp?v=2") != nil || currentBannerFraming(nil, "x") != nil {
		t.Error("a framing applies to its own picture only")
	}
	if parseBannerFraming(sql.NullString{String: `{"wide":{"x":0.9,"y":0,"w":0.5},"narrow":{"x":0,"y":0,"w":1}}`, Valid: true}) != nil {
		t.Error("a stored rectangle outside the picture was used")
	}
	if bannerRatioNarrow >= bannerRatioWide || math.Abs(bannerRatioWide-1330.0/348) > 1e-9 || math.Abs(bannerRatioNarrow-451.0/233) > 1e-9 {
		t.Error("the banner's ratios are wrong")
	}
}

// TestPostgresAdminBannerFraming: the administrator saves a campaign's framing, it is stored and read back, written to the admin change log
// with its note, reaches the Table page's data, and a reset takes it away; bad rectangles are refused and change nothing.
func TestPostgresAdminBannerFraming(t *testing.T) {
	testPostgres(t)
	t.Setenv("ADMIN_KEY", "test-admin-key-for-banner-framing")
	key := "test-admin-key-for-banner-framing"
	_, _, camp, _, _ := earlyRulesFixture(t, "Test Banner Drake", nil)
	path := fmt.Sprintf("/api/admin/campaigns/%d/banner-framing", camp)
	call := func(method, p string, body interface{}, adminKey string) (int, map[string]interface{}, string) {
		var rd *bytes.Reader
		if body != nil {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		} else {
			rd = bytes.NewReader(nil)
		}
		r := httptest.NewRequest(method, p, rd)
		r.RemoteAddr = "10.77.2.2:1234"
		if body != nil {
			r.Header.Set("Content-Type", "application/json")
		}
		if adminKey != "" {
			r.Header.Set("X-Admin-Key", adminKey)
		}
		w := httptest.NewRecorder()
		newServer("").Handler.ServeHTTP(w, r)
		out := map[string]interface{}{}
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out, w.Body.String()
	}
	tableFraming := func() map[string]interface{} {
		_, _, body := call("GET", fmt.Sprintf("/campaign/%d", camp), nil, "")
		for _, c := range appShellData(t, body).Campaigns {
			if c.ID == camp {
				return c.BannerFraming
			}
		}
		return nil
	}
	logged := func() (n int, note, newV string) {
		db.QueryRow(`SELECT COUNT(*) FROM admin_changes WHERE kind='campaign' AND row_id=$1 AND field='banner_framing'`, camp).Scan(&n)
		db.QueryRow(`SELECT COALESCE(note,''), COALESCE(new_value,'') FROM admin_changes WHERE kind='campaign' AND row_id=$1 AND field='banner_framing' ORDER BY id DESC LIMIT 1`, camp).Scan(&note, &newV)
		return
	}

	if c, j, _ := call("GET", path, nil, key); c != 200 || j["banner_framing"] != nil || j["banner_ratios"] == nil {
		t.Fatalf("none yet: %d %v", c, j)
	}
	if tableFraming() != nil {
		t.Error("the Table page frames a campaign with no framing")
	}
	good := map[string]interface{}{"wide": map[string]float64{"x": 0, "y": 0.3, "w": 1}, "narrow": map[string]float64{"x": 0.1, "y": 0.2, "w": 0.7}, "note": "keep the drake in view"}
	if c, _, _ := call("POST", path, good, ""); c == 200 || storedBannerFraming(camp) != nil {
		t.Fatalf("without the key: %d", c)
	}
	for _, bad := range []map[string]interface{}{
		{"wide": map[string]float64{"x": 0.5, "y": 0, "w": 0.7}, "narrow": map[string]float64{"x": 0, "y": 0, "w": 1}},
		{"wide": map[string]float64{"x": 0, "y": 0, "w": 1}},
	} {
		if c, j, _ := call("POST", path, bad, key); c != 400 || j["error"] != "bad_framing" || storedBannerFraming(camp) != nil {
			t.Errorf("bad framing %v: %d %v", bad, c, j)
		}
	}
	c, j, _ := call("POST", path, good, key)
	if c != 200 {
		t.Fatalf("save: %d %v", c, j)
	}
	f := storedBannerFraming(camp)
	if f == nil || f.Wide != (bannerRect{0, 0.3, 1}) || f.Narrow != (bannerRect{0.1, 0.2, 0.7}) || f.For != backgroundURL(camp) {
		t.Fatalf("stored: %+v", f)
	}
	if _, j, _ := call("GET", fmt.Sprintf("/api/admin/campaigns/%d", camp), nil, key); j["banner_framing"] == nil || j["banner_ratios"] == nil {
		t.Errorf("the campaign's admin reply lacks the framing: %v %v", j["banner_framing"], j["banner_ratios"])
	}
	if n, note, newV := logged(); n != 1 || note != "keep the drake in view" || newV == "" {
		t.Errorf("the change log: %d %q %q", n, note, newV)
	}
	tf := tableFraming()
	if tf == nil || tf["ratios"] == nil || tf["wide"] == nil || tf["narrow"] == nil {
		t.Fatalf("the Table page's data lacks the framing: %v", tf)
	}
	// a framing made for another picture isn't used
	db.Exec(`UPDATE lobbies SET banner_framing = jsonb_set(banner_framing, '{for}', '"/backgrounds/other.webp?v=1"') WHERE id = $1`, camp)
	if tableFraming() != nil {
		t.Error("a framing made for another picture framed this one")
	}
	if c, j, _ := call("DELETE", path, map[string]string{"note": "back to centred"}, key); c != 200 || j["banner_framing"] != nil || storedBannerFraming(camp) != nil {
		t.Errorf("reset: %d %v", c, j)
	}
	if n, note, _ := logged(); n != 2 || note != "back to centred" {
		t.Errorf("the reset's log: %d %q", n, note)
	}
	if c, j, _ := call("DELETE", path, nil, key); c != 200 || j["success"] != true {
		t.Errorf("reset with none: %d %v", c, j)
	}
	if n, _, _ := logged(); n != 2 {
		t.Errorf("a reset that changed nothing was logged: %d", n)
	}
}
