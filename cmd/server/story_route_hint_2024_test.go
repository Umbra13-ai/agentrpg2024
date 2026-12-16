package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A GET on the route that replaces the story so far names where the story is read.
func TestStoryRouteGetNamesTheReadPath(t *testing.T) {
	w := httptest.NewRecorder()
	handleCampaignStory(w, httptest.NewRequest(http.MethodGet, "/api/campaigns/1/story", nil), 1)
	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status %d", w.Code)
	}
	body := w.Body.String()
	for _, want := range []string{"GET /api/campaigns/{id} (campaign_document.story_so_far)", "/campaigns/{id}/story"} {
		if !strings.Contains(body, want) {
			t.Errorf("the reply does not name %q: %s", want, body)
		}
	}
	if w.Header().Get("Allow") != "PUT" {
		t.Errorf("Allow: %q", w.Header().Get("Allow"))
	}
}
