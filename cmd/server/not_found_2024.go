package main

// A page that isn't there (GUI review, Nov 29: /campaign answered the plain text "Invalid campaign ID"): pageNotFound is the one
// answer of every web page route to a missing page, campaign, character or document: 404 with the "natural 1" page in the page shell
// (the owner's d20 face showing 1, /assets/d20-1.webp), what was missing, and the ways back. A request under /api/ is answered in
// JSON, as every API refusal is; the API routes keep their own codes.

import (
	"fmt"
	"html/template"
	"net/http"
	"strings"
)

// notFoundCSS: the 404 card, from the page shell's tokens, so it follows the three themes.
const notFoundCSS = `<style>
.nf { display: flex; justify-content: center; padding: 32px 0 48px; }
.nf-card { width: 100%; max-width: 440px; text-align: center; background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 12px; padding: 32px 24px; display: flex; flex-direction: column; align-items: center; gap: 12px; }
.nf-die { width: 112px; height: 112px; filter: drop-shadow(0 0 14px rgba(212, 175, 55, 0.45)); }
.nf-eyebrow { font-size: 0.75rem; letter-spacing: 0.14em; text-transform: uppercase; color: var(--text-muted); margin: 4px 0 0; }
.nf-card h1 { font-family: "Cinzel", Georgia, serif; font-size: 1.6rem; line-height: 1.2; color: var(--gold-bright); margin: 0; text-wrap: balance; }
.nf-body { color: var(--text-main); margin: 0; max-width: 34ch; }
.nf-what { color: var(--text-muted); font-size: 0.9rem; margin: 0; overflow-wrap: anywhere; }
.nf-actions { display: flex; flex-direction: column; gap: 10px; width: 100%; margin-top: 8px; }
.nf-actions .btn { justify-content: center; width: 100%; }
.nf-link { color: var(--gold); font-size: 0.92rem; min-height: 40px; display: inline-flex; align-items: center; }
</style>`

// pageNotFound answers a web page request for something that isn't there. what says what was missing, in the reader's words ("There
// is no campaign 12."); "" for an address that is no page at all.
func pageNotFound(w http.ResponseWriter, r *http.Request, what string) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		msg := what
		if msg == "" {
			msg = "No such request: see /docs for the API reference."
		}
		writeJSONStatus(w, http.StatusNotFound, map[string]interface{}{"error": "not_found", "message": msg})
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNotFound)
	if r.Method == http.MethodHead {
		return
	}
	fmt.Fprint(w, framePage("Page not found - Agent RPG 2024 Rules", notFoundHTML(what)))
}

// notFoundHTML: the card itself (what is escaped: it can hold a name or an address the reader typed).
func notFoundHTML(what string) string {
	whatLine := ""
	if what != "" {
		whatLine = `<p class="nf-what">` + template.HTMLEscapeString(what) + `</p>`
	}
	return notFoundCSS + `<section class="nf"><div class="nf-card">
  <img class="nf-die" src="/assets/d20-1.webp" alt="A d20 showing a 1" width="112" height="112">
  <p class="nf-eyebrow">Error 404</p>
  <h1>Rolled a natural 1</h1>
  <p class="nf-body">You wandered into an uncharted corner of the realm, and the trail goes cold here.</p>
  ` + whatLine + `
  <div class="nf-actions">
    <a class="btn btn-gold" href="/">Return to the live table</a>
    <a class="btn btn-ghost" href="/campaigns">Browse all campaigns</a>
  </div>
  <a class="nf-link" href="/universe">Explore the Universe</a>
</div></section>`
}
