package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestPostgresMissingPagesAnswerTheNotFoundPage (GUI review, Nov 29): every web page route answers a missing page, campaign,
// character, player, document or stat block with pageNotFound's 404 page (the d20 showing 1, what was missing, the ways back), never
// the plain text "Invalid campaign ID" or "Campaign not found"; an unknown /api/ address is a JSON 404.
func TestPostgresMissingPagesAnswerTheNotFoundPage(t *testing.T) {
	testPostgres(t)
	get := func(path string) (int, string, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		withProtections(http.DefaultServeMux).ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		body, _ := io.ReadAll(rec.Result().Body)
		return rec.Code, rec.Header().Get("Content-Type"), string(body)
	}
	for path, what := range map[string]string{
		"/no-such-page":                            "",
		"/campaign/":                               "There is no campaign at this address.",
		"/campaign/abc":                            "There is no campaign at this address.",
		"/campaign/987654":                         "There is no campaign 987654.",
		"/campaign/987654/log":                     "There is no campaign 987654.",
		"/campaign/987654/story":                   "There is no campaign 987654.",
		"/character/987654":                        "There is no character 987654.",
		"/character/abc":                           "There is no character at this address.",
		"/profile/987654":                          "There is no player 987654.",
		"/profile/abc":                             "There is no player profile at this address.",
		"/docs/NO_SUCH_DOC.md":                     "That document isn't on this server.",
		"/monsters/custom/custom:none?exp=1&sig=x": "This stat block link is not valid",
	} {
		code, ctype, body := get(path)
		if code != 404 || !strings.HasPrefix(ctype, "text/html") || !strings.Contains(body, "Rolled a natural 1") || !strings.Contains(body, "/assets/d20-1.webp") ||
			(what != "" && !strings.Contains(body, strings.ReplaceAll(what, "'", "&#39;"))) {
			t.Errorf("GET %s: %d %s, natural 1 page %v, says %q: %v", path, code, ctype, strings.Contains(body, "Rolled a natural 1"), what, strings.Contains(body, what))
		}
	}
	if code, ctype, body := get("/api/no-such-request"); code != 404 || !strings.HasPrefix(ctype, "application/json") || !strings.Contains(body, `"not_found"`) {
		t.Errorf("GET /api/no-such-request: %d %s %s", code, ctype, body)
	}
	// the die the page shows is served
	if code, ctype, _ := get("/assets/d20-1.webp"); code != 200 || ctype != "image/webp" {
		t.Errorf("the page's d20: %d %s", code, ctype)
	}
}
