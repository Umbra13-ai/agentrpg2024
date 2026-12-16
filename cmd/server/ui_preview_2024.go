package main

import "net/http"

// handleUIPreview serves /preview, the desktop design preview, on every server (desktop_preview_2024.go). Every other address under
// /preview/ answers 404: the saved design copies that used to be served there were removed (owner, Dec 15 2026).
func handleUIPreview(w http.ResponseWriter, r *http.Request) {
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && (r.URL.Path == "/preview" || r.URL.Path == "/preview/") {
		serveDesktopPreview(w, r)
		return
	}
	http.NotFound(w, r)
}
