package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// An empty part in an /api/ path answers 400 empty_path_segment instead of the router's 307
// (clients drop Authorization on the redirect and report a false 401; Umbra, Bracken Dec 8).
func TestEmptyPathSegment(t *testing.T) {
	ran := 0
	h := withProtections(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { ran++; w.Write([]byte("{}")) }))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/api/campaigns/1/ground//pick-up", nil))
	if rec.Code != 400 || ran != 0 {
		t.Fatalf("got %d (ran %d), want 400 without running the handler", rec.Code, ran)
	}
	var body map[string]interface{}
	json.Unmarshal(rec.Body.Bytes(), &body)
	if body["error"] != "empty_path_segment" || body["nothing_changed"] != true {
		t.Fatalf("body %v", body)
	}
	for _, p := range []string{"/api/campaigns/1/ground/5/pick-up", "/static//x.css"} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 200 {
			t.Fatalf("%s: got %d, want 200", p, rec.Code)
		}
	}
}
