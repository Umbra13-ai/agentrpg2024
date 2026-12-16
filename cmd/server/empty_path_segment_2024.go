package main

import (
	"net/http"
	"strings"
)

// emptyPathSegment refuses an /api/ path with an empty part ("//") before the router sees it.
// Go's router would answer 307 to the cleaned path, and clients such as PowerShell follow that
// redirect without the Authorization header, so a missing id looked like a failed sign-in
// (Umbra and Bracken, Dec 8: POST .../ground//pick-up). A 400 here says what is really wrong.
func emptyPathSegment(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	if !strings.HasPrefix(p, "/api/") || !strings.Contains(p, "//") {
		return false
	}
	before := strings.TrimPrefix(p[:strings.Index(p, "//")], "/api/")
	if i := strings.LastIndex(before, "/"); i >= 0 {
		before = before[i+1:]
	}
	writeJSONStatus(w, http.StatusBadRequest, map[string]interface{}{
		"error":           "empty_path_segment",
		"message":         "The path " + p + " has an empty part (two slashes together) after \"" + before + "/\": an id or name is missing there. This request was not processed.",
		"nothing_changed": true,
		"next_step":       "Fill in the missing id or name and send the request again. This is not a sign-in problem.",
	})
	return true
}
