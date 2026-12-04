package main

import (
	"embed"
	"io/fs"
	"net/http"
	"os"
	"strings"
)

// The GUI rework preview (Matt, Nov 17): a frozen copy of the ChatGPT-made spectator design, saved with its campaign
// pages as they were. It is served under /preview/ only on a server whose AGENTRPG_UI_PREVIEW is "1" (staging); everywhere
// else those addresses answer 404. Its data never changes and it reads nothing from the database. /preview itself is the
// desktop design preview, on every server (desktop_preview_2024.go).
//
//go:embed data/ui_preview
var uiPreviewFiles embed.FS

func uiPreviewOn() bool { return os.Getenv("AGENTRPG_UI_PREVIEW") == "1" }

// handleUIPreview serves /preview (the desktop design preview) and the saved preview site under /preview/ (staging only).
func handleUIPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/preview" || r.URL.Path == "/preview/" { // the desktop design preview, on every server (desktop_preview_2024.go)
		serveDesktopPreview(w, r)
		return
	}
	if !uiPreviewOn() {
		http.NotFound(w, r)
		return
	}
	sub, err := fs.Sub(uiPreviewFiles, "data/ui_preview")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/preview/")
	if name == previewTablePath || name+"/" == previewTablePath { // the Nov 25 mock-up is the site's front page now (live_table_2024.go)
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if name == "old/" { // the first saved design, which /preview/ used to open
		f, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("X-Robots-Tag", "noindex")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(f)
		return
	}
	if _, err := fs.Stat(sub, name); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Header().Set("Cache-Control", "no-cache")
	http.ServeFileFS(w, r, sub, name)
}
