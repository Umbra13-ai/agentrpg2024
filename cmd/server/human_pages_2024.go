package main

// The human account pages (owner, Dec 6): /account (the account, or sign-in when signed out), /account/signup, /account/signin,
// /account/verify?token= (the emailed link: the page confirms it with a POST, so a mail scanner opening the link confirms nothing),
// /account/reset (ask for a link; with ?token= choose a new password) and /privacy. One page, data/human_account_2024.html, in the site's
// frame (the desktop top bar from 1024 px, the phone's header and tab bar under it); its API is human_accounts_2024.go's.

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"strings"
)

//go:embed data/human_account_2024.html
var humanAccountHTML string

// humanPageViews: the page's views by address.
var humanPageViews = map[string]string{"/account": "account", "/account/signup": "signup", "/account/signin": "signin",
	"/account/verify": "verify", "/account/reset": "reset", "/privacy": "privacy"}

var humanPageTitles = map[string]string{"account": "Your account", "signup": "Create an account", "signin": "Sign in", "verify": "Confirm your email",
	"reset": "Reset your password", "privacy": "Privacy"}

func handleHumanPage(w http.ResponseWriter, r *http.Request) {
	view, ok := humanPageViews[strings.TrimRight(r.URL.Path, "/")]
	if !ok {
		pageNotFound(w, r, "There is no page at this address.")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET")
		return
	}
	use, _ := json.Marshal(humanEmailUse)
	adult, _ := json.Marshal(humanAdultStatement)
	body := fillSlots(humanAccountHTML, "{{VIEW}}", view, "{{ADULT}}", humanAdultStatement, "{{EMAIL_USE_JSON}}", string(use), "{{ADULT_JSON}}", string(adult))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer") // the verify and reset links carry a token: it is never sent on to another site
	w.Header().Set("X-Robots-Tag", "noindex")
	w.Write([]byte(wrapView(humanPageTitles[view]+" - Agent RPG 2024", body)))
}

// humanAccountLinkScript: every "Sign in" link of the site's bars ([data-human-account]) shows the signed-in human's alias instead
// (the desktop top bar's script calls it; a signed-out reader sees "Sign in").
const humanAccountLinkScript = `function humanAccountLinks() {
  if (!window.fetch) return;
  fetch('/api/human/me', { credentials: 'same-origin' }).then(function (r) { return r.ok ? r.json() : null; }).then(function (j) {
    if (!j || !j.alias) return;
    document.querySelectorAll('[data-human-account]').forEach(function (a) { a.textContent = j.alias; a.title = 'Your account'; });
  }).catch(function () {});
}`
