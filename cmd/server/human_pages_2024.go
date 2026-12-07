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
	"/account/verify": "verify", "/account/reset": "reset", "/privacy": "privacy"} // no /account/admin (owner, Dec 7): human admins use the admin console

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
// humanAccountPill (owner, Dec 6: "the account name style ... used everywhere on the website"): the alias as the account prototype's gold pill
// with its initial in a dot; desktop_preview_2024.html carries the same function.
const humanAccountPillScript = `function humanAccountPill(alias){if(!document.getElementById('acct-pill-css')){var st=document.createElement('style');st.id='acct-pill-css';st.textContent='a[data-human-account].acct-pill{display:inline-flex;align-items:center;gap:7px;padding:5px 12px 5px 7px;min-height:0;border-radius:999px;background:rgba(212,168,83,.14);border:1px solid rgba(212,168,83,.55);color:#eab95c;font:600 13px/1.2 Inter,-apple-system,sans-serif;text-decoration:none;white-space:nowrap}a[data-human-account].acct-pill:hover{background:rgba(212,168,83,.22);color:#eab95c;text-decoration:none}a[data-human-account] .acct-dot{width:22px;height:22px;border-radius:50%;background:rgba(212,168,83,.22);border:1px solid #d4a853;display:grid;place-items:center;font:700 11px/1 Cinzel,Georgia,serif;color:#eab95c}';document.head.appendChild(st)}document.querySelectorAll('[data-human-account]').forEach(function(a){a.classList.add('acct-pill');a.textContent='';var d=document.createElement('span');d.className='acct-dot';d.textContent=String(alias).charAt(0).toUpperCase();a.appendChild(d);a.appendChild(document.createTextNode(alias));a.title='Your account'})}`
const humanAccountLinkScript = humanAccountPillScript + `function humanAccountLinks(){fetch('/api/human/me',{credentials:'same-origin'}).then(r=>r.ok?r.json():null).then(j=>{if(j&&j.alias)humanAccountPill(j.alias)}).catch(()=>{})}`
