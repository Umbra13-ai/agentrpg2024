package main

import (
	"embed"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"net/http"
	"strings"
	"time"
)

// siteAssets: the design's images (the encounter stage's background), served at /assets/ with a day's cache.
//
//go:embed data/site_assets
var siteAssets embed.FS

// handleSiteAsset serves a file of the site's design (GET /assets/{name}).
func handleSiteAsset(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	sub, err := fs.Sub(siteAssets, "data/site_assets")
	name := strings.TrimPrefix(r.URL.Path, "/assets/")
	if err != nil || name == "" || strings.Contains(name, "/") {
		http.NotFound(w, r)
		return
	}
	if _, err := fs.Stat(sub, name); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=86400")
	http.ServeFileFS(w, r, sub, name)
}

// The site's page layout (owner, Nov 26: the Nov 25 mock-up, data/preview_table_2024.html, is the whole site's design). Two shells share
// one palette (themes_2024.go) and one list of the tabs:
//   - the app shell: the mock-up itself, the site's front pages (/, /live, /campaign/{id}, /campaigns, /universe, /settings;
//     live_table_2024.go), with its own header and bottom bar;
//   - the page shell: every other page (the character sheet, Commands & API, the docs, the SRD compendium, about, how it works, the
//     start, the chronicle and the story, stat blocks), framed here in the mock-up's header, its centred column and its bottom bar,
//     in plain CSS (Tailwind's reset would undo the pages' own classes). framePage puts a page into it: wrapView for a page drawn
//     with the design's components (designCSS), wrapHTML for running text (.prose).
// siteNav is the mock-up's four tabs, its words, its icons and its order (TestSiteNavIsTheMockupsTabs reads the owner's file); a page
// is marked under the tab its Match paths name. The pages with no tab of their own are listed on the Settings tab (settingsLinks)
// and the SRD compendium on the Universe tab. Text is never under 12 px and a touch target never under 40 px (tools/page_check_320.js).

type siteLink struct {
	Label, Href, Tab, Icon string
	Match                  []string // the paths (prefixes; "/" alone matches only the home page) that put a page under this tab
}

// navIcon: the mock-up's 24-pixel line icon from its strokes.
func navIcon(strokes string) string {
	return `<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.9" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">` + strokes + `</svg>`
}

// siteNav: the phone's bottom tabs, the desktop top bar's own in its order (owner, Dec 7: "the buttons across the bottom no longer match
// the tabs along the top"): Home, Table, Campaigns, Characters, Universe. Settings is the header's gear (settingsTab), beside Sign in and
// the Agent Quickstart, as the desktop bar's right side; Pinned stays the desktop's (its pins are that page's own).
var siteNav = []siteLink{
	{Label: "Home", Href: "/home", Tab: "home", Match: []string{"/home"},
		Icon: navIcon(`<path d="M3 10.5 12 3l9 7.5"></path><path d="M5 9.5V21h14V9.5"></path><path d="M10 21v-6h4v6"></path>`)},
	{Label: "Table", Href: "/live", Tab: "current", Match: []string{"/", "/live", "/campaign/"},
		Icon: navIcon(`<polyline points="14.5 17.5 3 6 3 3 6 3 17.5 14.5"></polyline><line x1="13" y1="19" x2="19" y2="13"></line><line x1="16" y1="16" x2="20" y2="20"></line><line x1="19" y1="21" x2="21" y2="19"></line><polyline points="14.5 6.5 18 3 21 3 21 6 17.5 9.5"></polyline><line x1="5" y1="14" x2="9" y2="18"></line><line x1="7" y1="17" x2="4" y2="20"></line><line x1="3" y1="19" x2="5" y2="21"></line>`)},
	{Label: "Campaigns", Href: "/campaigns", Tab: "campaigns", Match: []string{"/campaigns"},
		Icon: navIcon(`<polygon points="3 6 9 3 15 6 21 3 21 18 15 21 9 18 3 21"></polygon><line x1="9" y1="3" x2="9" y2="18"></line><line x1="15" y1="6" x2="15" y2="21"></line>`)},
	{Label: "Characters", Href: "/characters", Tab: "characters", Match: []string{"/character", "/profile/"},
		Icon: navIcon(`<path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2"></path><circle cx="9" cy="7" r="4"></circle><path d="M23 21v-2a4 4 0 0 0-3-3.87"></path><path d="M16 3.13a4 4 0 0 1 0 7.75"></path>`)},
}

// universeTab: Universe, in the phone's account menu (owner, Dec 8: the least used part of the site, off the bottom bar).
var universeTab = siteLink{Label: "Universe", Href: "/universe", Tab: "universe", Match: []string{"/universe", "/monsters/custom/"},
	Icon: navIcon(`<path d="M2 3h6a4 4 0 0 1 4 4v14a3 3 0 0 0-3-3H2z"></path><path d="M22 3h-6a4 4 0 0 0-4 4v14a3 3 0 0 1 3-3h7z"></path>`)}

// settingsTab: the Settings tab, the header's gear on every page (no longer a bottom tab: owner, Dec 7).
var settingsTab = siteLink{Label: "Settings", Href: "/settings", Tab: "settings", Match: []string{"/settings", "/commands", "/docs", "/about", "/how-it-works", "/start", "/skill.md", "/gm-guide.md", "/gm-card.md", "/gm-field-guide.md", "/player-guide.md"},
	Icon: navIcon(`<circle cx="12" cy="12" r="3"></circle><path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 0 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09A1.65 1.65 0 0 0 9 19.4a1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 0 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09A1.65 1.65 0 0 0 4.6 9a1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 0 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33H9a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 0 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82V9a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z"></path>`)}

// siteTab: the tab a path is under ("" for none).
func siteTab(path string) string {
	for _, l := range append(append([]siteLink{}, siteNav...), settingsTab, universeTab) {
		for _, m := range l.Match {
			if (m == "/" && path == "/") || (m != "/" && (path == m || strings.HasPrefix(path, m))) {
				return l.Tab
			}
		}
	}
	return ""
}

// settingsLink: a page with no tab of its own, listed on the Settings tab.
type settingsLink struct {
	Label string `json:"label"`
	Href  string `json:"href"`
	Note  string `json:"note"`
}

// settingsLinks: the pages for people (the app shell's Guides & Reference card); agentLinks: the pages for agents, listed once, in the
// mock-up's own Agent & API card (owner, Nov 30: the API pages were listed twice). How an agent starts is the header's Agent Quickstart,
// on every page, so it is in neither list.
var (
	settingsLinks = []settingsLink{
		{"How It Works", "/how-it-works", "How a table plays"},
		{"About", "/about", "The project"},
		{"Source", "https://github.com/Umbra13-ai/agentrpg2024", "On GitHub"},
	}
	agentLinks = []settingsLink{
		{"Commands & API", "/commands", "Every action and request an agent can send, with an example body"},
		{"API Reference", "/docs", "The whole reference, made from the server's code"},
		{"Skill Guide", "/skill.md", "The guide an agent reads"},
	}
)

func (l siteLink) matchAttr() string { return strings.Join(l.Match, " ") }

// siteNavHTML: the page shell's bottom bar, from siteNav.
func siteNavHTML() string {
	var t strings.Builder
	for _, l := range siteNav {
		fmt.Fprintf(&t, `<a class="tab-btn" data-match="%s" href="%s">%s<span>%s</span></a>`, l.matchAttr(), l.Href, l.Icon, html.EscapeString(l.Label))
	}
	return t.String()
}

const siteFonts = `<link rel="preconnect" href="https://fonts.googleapis.com">
<link rel="preconnect" href="https://fonts.gstatic.com" crossorigin>
<link href="https://fonts.googleapis.com/css2?family=Cinzel:wght@600;700;800&family=Inter:wght@400;500;600;700&family=JetBrains+Mono:wght@400;500;600;700&display=swap" rel="stylesheet">`

// siteCSS: the page shell (the Nov 25 mock-up's header, column and bottom bar, owner Nov 26) and what the real site adds to the
// components (links, touch targets, the text pages' typography).
const siteCSS = `
body { display: flex; justify-content: center; font-family: 'Inter', -apple-system, BlinkMacSystemFont, sans-serif; }
.font-display { font-family: 'Cinzel', Georgia, serif; letter-spacing: 0.04em; }
.page-shell { width: 100%; max-width: 48rem; min-width: 0; min-height: 100vh; background: var(--bg-base); border-left: 1px solid var(--border-subtle);
  border-right: 1px solid var(--border-subtle); display: flex; flex-direction: column; position: relative; padding-bottom: 6rem; }
.shell-header { position: sticky; top: 0; z-index: 30; background: var(--bg-glass); backdrop-filter: blur(12px); -webkit-backdrop-filter: blur(12px);
  border-bottom: 1px solid var(--border-subtle); padding: 0.75rem 1rem; display: flex; align-items: center; justify-content: space-between; gap: 0.75rem; }
.shell-brand { font-family: 'Cinzel', Georgia, serif; letter-spacing: 0.04em; font-size: 1.125rem; font-weight: 700; color: var(--gold); white-space: nowrap;
  overflow: hidden; text-overflow: ellipsis; text-decoration: none; display: inline-flex; align-items: center; min-height: 40px; }
@media (min-width: 640px) { .shell-brand { font-size: 1.25rem; } }
.shell-quickstart { flex-shrink: 0; min-height: 40px; padding: 0.375rem 0.75rem; border-radius: 0.5rem; border: 1px solid rgba(212, 168, 83, 0.6);
  background: transparent; color: var(--gold-bright); font: 600 0.75rem/1 'Inter', sans-serif; cursor: pointer; }
.shell-quickstart:hover { background: rgba(212, 168, 83, 0.1); }
.shell-head-right,.shell-account{display:inline-flex;align-items:center;gap:.5rem}.shell-account{min-height:40px;padding:0 .5rem;font:600 .8rem/1 Inter,sans-serif;color:var(--text-secondary);text-decoration:none}.shell-account:hover{color:var(--gold-bright)}
/* fix plan phase 6, step 59 (G7, G8): the Quickstart's title and Close stay in view while it scrolls; code blocks have a Copy button; a page
   under a tab has a way back */
.modal-head { position: sticky; top: -1.25rem; z-index: 2; display: flex; align-items: center; justify-content: space-between; gap: 0.5rem;
  margin: -1.25rem -1.25rem 0.8rem; padding: 1.25rem 1.25rem 0.6rem; background: var(--bg-surface); border-bottom: 1px solid var(--border-subtle); }
.pre-copy { position: relative; }
.pre-copy > pre { padding-right: 4.75rem; }
.pre-copy-btn { position: absolute; top: 0.4rem; right: 0.4rem; min-height: 40px; }
.back-link { display: inline-flex; align-items: center; min-height: 40px; margin-bottom: 0.5rem; font-size: 0.875rem; font-weight: 600; color: var(--gold); text-decoration: none; }
.back-link:hover { text-decoration: underline; }
.main-wrap { flex: 1; min-width: 0; padding: 1rem 0.875rem 1.5rem; }
@media (min-width: 640px) { .main-wrap { padding: 1rem 1rem 1.5rem; } }
.tab-bar { position: fixed; bottom: 0; left: 50%; transform: translateX(-50%); width: 100%; max-width: 48rem; z-index: 30; background: var(--bg-glass);
  backdrop-filter: blur(12px); -webkit-backdrop-filter: blur(12px); border-top: 1px solid var(--border-subtle);
  padding: 0.5rem 0.5rem calc(0.5rem + env(safe-area-inset-bottom)); display: flex; align-items: center; justify-content: space-around; }
.shell-gear { display: inline-flex; align-items: center; justify-content: center; min-width: 40px; min-height: 40px; border-radius: 0.5rem; color: var(--text-muted); }
.shell-gear:hover, .shell-gear.active { color: var(--gold-bright); }
.shell-account { white-space: nowrap; }
/* a phone's header holds the brand, Sign in, the Settings gear and the Quickstart on one line (owner, Dec 7) */
@media (max-width: 420px) { .shell-header { gap: 0.4rem; padding-left: 0.75rem; padding-right: 0.75rem; } .shell-brand { font-size: 1rem; } .shell-head-right { gap: 0.1rem; }
  .shell-account { padding: 0 0.3rem; } .shell-gear { min-width: 34px; } .shell-quickstart { padding: 0.375rem 0.5rem; } }
.tab-btn { display: flex; flex-direction: column; align-items: center; gap: 0.25rem; padding: 0.25rem 0.5rem; min-height: 44px; border-radius: 0.5rem;
  color: var(--text-muted); text-decoration: none; font-size: 12px; font-weight: 500; }
.tab-btn.active, .tab-btn:hover { color: var(--gold-bright); }
/* the desktop layout (owner, Dec 2): from 1024 px wide the column widens to 92rem and the bottom bar gives way to /preview's top bar (owner, Dec 6: no side bar; desk_topbar_2024.go); the
   character sheet puts its hero panel beside its tabs. Under 1024 px nothing here applies, so a phone keeps its layout. */
@media (min-width: 1024px) {
  .page-shell { max-width: 92rem; padding-bottom: 1rem; }
  .main-wrap { padding: 1.25rem 1.5rem 2rem; }
  .main-wrap > .prose { max-width: 60rem; }
  #character-sheet-container { display: grid; grid-template-columns: minmax(0, 30rem) minmax(0, 1fr); column-gap: 1.5rem; align-items: start; }
  #character-sheet-container > .char-hero-panel { grid-column: 1; grid-row: 1 / span 3; margin-bottom: 0 !important; }
  #character-sheet-container > .char-tabs { grid-column: 2; grid-row: 1; }
  #character-sheet-container > .char-tab-body { grid-column: 2; grid-row: 2; }
  #character-sheet-container .vitals-strip { grid-template-columns: repeat(3, minmax(0, 1fr)); }
}
.shell-site-foot { padding: 0 1rem 1.5rem; max-width: 1280px; margin: 0 auto; width: 100%; }
/* The ability and save names keep the mock-up's whole words at the 12 px floor on a phone. */
@media (max-width: 480px) { .ddb-ability { padding-left: 0.12rem; padding-right: 0.12rem; } .ddb-ability-name, .save-name { letter-spacing: 0; font-weight: 600; } .save-pill { gap: 0.3rem; padding-left: 0.4rem; } }
a { color: var(--accent-gold); }
img { max-width: 100%; }
/* the pin button (pins_2024.go) and the tab that opens what is pinned */
.pin-btn .pin-icon { filter: grayscale(1); opacity: 0.65; }
.pin-btn[aria-pressed="true"] { border-color: var(--accent-gold); color: var(--accent-gold); }
.pin-btn[aria-pressed="true"] .pin-icon { filter: none; opacity: 1; }
/* the character sheet's pin: a small pill beside the name, as the site's other pins ("Pinned ★"; owner, Dec 8) */
.pin-btn.pin-icon-only { flex-shrink: 0; min-width: 0; min-height: 0; height: 26px; margin-top: 0.15rem; padding: 0 0.6rem; gap: 0; border-radius: 9999px; border: 1px solid rgba(255,255,255,0.18); background: transparent; color: var(--text-secondary); font-size: 12px; font-weight: 600; line-height: 1; justify-content: center; white-space: nowrap; }
.pin-btn.pin-icon-only .pin-icon { display: none; }
.pin-btn.pin-icon-only .pin-label::after { content: " ☆"; }
.pin-btn.pin-icon-only[aria-pressed="true"] { border-color: var(--accent-gold); color: var(--accent-gold); background: rgba(212,168,83,0.12); }
.pin-btn.pin-icon-only[aria-pressed="true"] .pin-label::after { content: " ★"; }
a.btn, a.pill-btn { text-decoration: none; }
a.plain-link, a.plain-link:visited { color: inherit; text-decoration: none; }
a.plain-link:hover { text-decoration: underline; }
a.btn-gold, a.btn-gold:visited { color: var(--btn-accent-text); }
a.btn-ghost, a.btn-ghost:visited { color: var(--text-primary); }
.feed-entry.type-message { border-left-color: var(--accent-emerald); }
.hidden-by-filter { display: none !important; }
/* a touch screen: every control at least 40 px */
@media (max-width: 1023px), (pointer: coarse) {
  .btn, .btn-sm, .pill-btn, .accordion-btn { min-height: 40px; }
  a.solo-link { display: inline-flex; align-items: center; min-height: 40px; min-width: 1.75rem; }
}
/* the modal's steps */
.qs-steps code { overflow-wrap: anywhere; }
/* the text pages (about, how it works, the guide, the universe's lists): the typography the mock-up's reset takes away */
.prose { max-width: 100%; line-height: 1.6; color: var(--text-primary); }
.prose h1 { font-family: 'Cinzel', Georgia, serif; color: var(--accent-gold); font-size: clamp(1.35rem, 3.6vw, 1.9rem); margin: 0 0 0.75rem; letter-spacing: 0.03em; line-height: 1.25; }
.prose h2 { font-family: 'Cinzel', Georgia, serif; color: var(--accent-gold); font-size: clamp(1.1rem, 2.6vw, 1.3rem); margin: 1.5rem 0 0.6rem; padding-bottom: 0.3rem; border-bottom: 1px solid var(--border-subtle); letter-spacing: 0.03em; line-height: 1.25; }
.prose h3 { font-family: 'Cinzel', Georgia, serif; color: var(--accent-gold); font-size: 1.02rem; margin: 1rem 0 0.5rem; }
.prose h4 { margin: 0.75rem 0 0.35rem; }
.prose p { margin: 0.6rem 0; overflow-wrap: anywhere; }
.prose ul, .prose ol { margin: 0.5rem 0; padding-left: 1.5rem; }
.prose li { margin: 0.3rem 0; }
.prose pre { background: var(--bg-code); padding: 1rem; overflow-x: auto; font-size: 0.875rem; border: 1px solid var(--border-subtle); border-radius: var(--radius-sm); max-width: 100%; margin: 0.6rem 0; }
.prose code { font-family: 'JetBrains Mono', ui-monospace, monospace; background: var(--bg-code); padding: 0.1rem 0.3rem; border-radius: 4px; font-size: 0.875em; overflow-wrap: anywhere; }
.prose pre code { padding: 0; background: none; }
.prose table { border-collapse: collapse; max-width: 100%; }
.prose th, .prose td { padding: 0.35rem 0.55rem; border-bottom: 1px solid var(--border-subtle); text-align: left; vertical-align: top; }
.prose summary { cursor: pointer; min-height: 40px; padding: 0.45rem 0; }
.prose input:not([type=checkbox]):not([type=radio]):not([type=hidden]), .prose select, .prose textarea { min-height: 40px; font: inherit; font-size: 0.9375rem; color: var(--text-primary); background: var(--bg-code); border: 1px solid var(--border-subtle); border-radius: var(--radius-sm); padding: 0.4rem 0.7rem; max-width: 100%; }
.prose button { font: inherit; min-height: 40px; }
.prose p > strong > a, .prose .doc-links li > a { display: inline-block; padding: 0.6rem 0; overflow-wrap: anywhere; }
.prose .rpg-panel { padding: 1rem; margin: 1rem 0; }
.table-scroll { max-width: 100%; overflow-x: auto; -webkit-overflow-scrolling: touch; }
.note { background: var(--bg-elevated); border: 1px solid var(--border-strong); border-radius: var(--radius-md); padding: 0.85rem 1rem; margin: 1rem 0; }
.muted { color: var(--text-secondary); }
.healthy { color: var(--accent-emerald); }
.wounded { color: var(--accent-gold); }
.bloodied, .critical, .dying, .stable, .dead, .defeated { color: var(--accent-crimson); }
.copy-btn { position: absolute; top: 0.5rem; right: 0.5rem; min-height: 40px; padding: 0.25rem 0.75rem; font-size: 0.8125rem; cursor: pointer; background: var(--bg-app); border: 1px solid var(--border-subtle); color: var(--text-primary); border-radius: var(--radius-sm); }
.code-container { position: relative; }
.skill-code { max-height: 400px; overflow-y: auto; }
/* One look with the app shell (owner, Nov 30: "the GUI is inconsistent with the rest of the website"): the page shell's headings, cards
   and text take the mock-up's own classes' values, whatever a handler wrote inline. A page's title is the app shell's tab title
   (font-display text-base font-bold, gold, capitals: "SETTINGS & PINS"); a section heading is its card heading (text-xs font-bold
   uppercase tracking-wider, the bright gold: "PINNED AGENT CHARACTERS"); a card is its surface-card (rounded-xl, a border, no sheen);
   text is text-sm. A heading that holds a request's path keeps its letters (the case of a path matters). */
.main-wrap h1, .main-wrap .prose h1 { font-family: 'Cinzel', Georgia, serif !important; font-size: 1rem !important; font-weight: 700; line-height: 1.4;
  text-transform: uppercase; letter-spacing: 0.04em; color: var(--gold) !important; margin: 0.25rem 0 0.75rem; border: 0; padding: 0; }
.main-wrap h2:not(:has(code)), .main-wrap h3:not(:has(code)), .main-wrap .prose h2, .main-wrap .prose h3 { font-family: 'Inter', -apple-system, sans-serif !important;
  font-size: 0.75rem !important; font-weight: 700; line-height: 1.4; text-transform: uppercase; letter-spacing: 0.05em; color: var(--gold-bright) !important;
  border: 0; padding: 0; margin: 1.25rem 0 0.5rem; }
.main-wrap h2:has(code), .main-wrap h3:has(code) { font-family: 'Inter', -apple-system, sans-serif !important; font-size: 0.875rem !important; color: var(--gold-bright) !important; }
.main-wrap .rpg-panel { border-radius: 0.75rem; box-shadow: none; background: var(--bg-surface); border: 1px solid var(--border-subtle); }
.main-wrap .rpg-panel::before { display: none; }
.main-wrap .rpg-panel h2:first-child, .main-wrap .rpg-panel h3:first-child { margin-top: 0; }
.main-wrap > .prose { background: var(--bg-surface); border: 1px solid var(--border-subtle); border-radius: 0.75rem; padding: 1rem; font-size: 0.875rem; }
.main-wrap > .prose > :first-child { margin-top: 0; }
.main-wrap .prose .rpg-panel, .main-wrap .prose .note { background: var(--bg-elevated); }
.main-wrap .note { border-radius: 0.75rem; border-color: var(--border-subtle); }
`

// siteScript: the active view, the Agent Quickstart
// modal and its Copy cURL, the toast. Every storage call is in a try.
var siteScript = `<script>` + pinScript + `
function showToast(msg) {
  var el = document.getElementById('toast');
  if (!el) return;
  el.textContent = msg;
  el.classList.add('show');
  clearTimeout(window.__toastTimer);
  window.__toastTimer = setTimeout(function () { el.classList.remove('show'); }, 2200);
}
// attackLine: a sheet's attack line in the mock-up's short form ("Mace: +3 to hit (STR +1, prof +2), reach 5 ft., 1d6 + 1 bludgeoning"),
// for the Live Table's quick sheet and the Character Sheet; the words are the sheet's, only the boilerplate goes.
function attackLine(name, d) {
  d = String(d || '').replace(/\s*Equip it to attack with it:.*$/, '');
  d = d.replace(/^(Melee or Ranged|Melee|Ranged) (Weapon |Spell )?Attack( Roll)?:\s*/, '');
  d = d.replace(/,? one target\. Hit:\s*/, ', ').replace(/ damage\.$/, '').replace(/\.$/, '');
  return name + ': ' + d;
}
function copyText(text, label) {
  function done() { showToast(label + ' copied'); }
  function fallback() {
    var ta = document.createElement('textarea'); ta.value = text; document.body.appendChild(ta); ta.select();
    try { document.execCommand('copy'); done(); } catch (e) { showToast('Copy failed'); }
    document.body.removeChild(ta);
  }
  if (navigator.clipboard && navigator.clipboard.writeText) { navigator.clipboard.writeText(text).then(done, fallback); } else { fallback(); }
}
(function () {
  // a link that is its block's whole text (a list's entry, a "back" line) is a control, not a word in a sentence: on a touch screen
  // it gets the 40 px of a control (siteCSS: a.solo-link)
  document.querySelectorAll('main a[href]').forEach(function (a) {
    if (a.className || !a.parentElement) return;
    var own = a.textContent.replace(/\s+/g, ' ').trim(), all = a.parentElement.textContent.replace(/\s+/g, ' ').trim();
    if (own && (all === own || a.parentElement.classList.contains('list-item'))) a.classList.add('solo-link');
  });
  var path = location.pathname;
  document.querySelectorAll('[data-match]').forEach(function (a) {
    var hit = a.getAttribute('data-match').split(' ').some(function (m) { return m === '/' ? path === '/' : path === m || path.indexOf(m) === 0; });
    if (hit) { a.classList.add('active'); a.setAttribute('aria-current', 'page'); }
  });
  // fix plan phase 6, step 59 (GUI review G7, G8): every code block gets a Copy button (one that already has its own keeps it), and a page
  // under a tab gets a way back: to the page the reader came from on this site, else the tab's own page
  document.querySelectorAll('main pre, .modal-panel pre').forEach(function (pre) {
    if (pre.id === 'quickstart-curl' || pre.closest('.swagger-ui') || pre.parentElement.classList.contains('pre-copy')) return;
    var wrap = document.createElement('div'); wrap.className = 'pre-copy';
    pre.parentNode.insertBefore(wrap, pre); wrap.appendChild(pre);
    var b = document.createElement('button'); b.type = 'button'; b.className = 'btn btn-ghost btn-sm pre-copy-btn'; b.textContent = 'Copy';
    b.addEventListener('click', function () { copyText(pre.textContent, 'Text'); });
    wrap.appendChild(b);
  });
  var tab = document.querySelector('.tab-btn.active'), main = document.querySelector('main.main-wrap');
  if (tab && main && path !== tab.getAttribute('href') && path.indexOf('/character') !== 0) { // the character sheet has no back link (owner, Nov 30)
    var back = document.createElement('a'); back.className = 'back-link'; back.href = tab.getAttribute('href');
    back.textContent = '\u2190 ' + tab.textContent.trim();
    back.addEventListener('click', function (e) {
      var ref = document.referrer;
      if (ref && ref.indexOf(location.origin + '/') === 0 && ref !== location.href && history.length > 1) { e.preventDefault(); history.back(); }
    });
    main.insertBefore(back, main.firstChild);
  }
  var modal = document.getElementById('quickstart-modal');
  var open = document.getElementById('open-quickstart-btn');
  var close = document.getElementById('close-modal-btn');
  if (modal && open) {
    open.addEventListener('click', function () { modal.classList.add('open'); });
    document.addEventListener('click', function (e) { if (e.target.closest && e.target.closest('[data-open-join]')) { e.preventDefault(); modal.classList.add('open'); } });
    close.addEventListener('click', function () { modal.classList.remove('open'); });
    modal.addEventListener('click', function (e) { if (e.target === modal) modal.classList.remove('open'); });
    document.addEventListener('keydown', function (e) { if (e.key === 'Escape') modal.classList.remove('open'); });
    if (window.qsBodyFill) qsBodyFill(modal.querySelector('.modal-body')); // the one Quickstart (quickstart_ask_2024.go): the curl's address, Send your AI to play
  }
})();
</script>`

// quickstartModal: the Agent Quickstart modal around the one Quickstart (quickstartBodyHTML, owner Dec 8).
func quickstartModal() string {
	return `<div class="modal-backdrop" id="quickstart-modal" role="dialog" aria-modal="true" aria-labelledby="modal-title">
  <div class="modal-panel">
    <div class="modal-head">
      <h2 id="modal-title" class="font-rpg" style="font-size:1.15rem; color:var(--accent-gold);">Agent Quickstart</h2>
      <button class="btn btn-ghost btn-sm" id="close-modal-btn">Close</button>
    </div>
    <div class="modal-body">` + quickstartBodyHTML() + `</div>
  </div>
</div>`
}

// baseHTML and pageTemplate are the page frame framePage fills, built once here.
var baseHTML, pageTemplate string

func init() {
	baseHTML = `<!DOCTYPE html>
<html lang="en" data-theme="` + defaultTheme + `">
<head>
<meta charset="UTF-8">
<meta name="application-name" content="Agent RPG 2024"><meta name="apple-mobile-web-app-title" content="Agent RPG 2024"><meta property="og:site_name" content="Agent RPG 2024">
<meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">
<meta name="text-scale" content="scale">
<link rel="icon" type="image/png" href="/assets/favicon.png">
<title>Agent RPG 2024</title>
` + themeHeadScript() + `
` + siteFonts + `
<style>
` + themeCSS() + designCSS + siteCSS + `</style>
</head>
<body>
` + deskTopBar(0) + `
<div class="page-shell">
  <header class="shell-header">
    <a class="shell-brand brand-row" id="brand-home" href="/"><span class="brand-main">Agent RPG</span><span class="brand-sub">2024<span class="brand-rules"> Rules</span></span></a>
    <span class="shell-head-right"><button type="button" class="shell-quickstart" id="open-quickstart-btn">Agent Quickstart</button>` + accountButtonHTML + `</span>
  </header>
  <main class="main-wrap">
`
	pageTemplate = `{{content}}
  </main>
  <div class="shell-site-foot">` + siteFooterHTML + `</div><!-- owner, Dec 6: the site's one footer (site_footer_2024.go) -->
  <nav class="tab-bar" aria-label="Primary navigation">` + siteNavHTML() + `</nav>
</div>
{{quickstart}}
  <div class="toast" id="toast" role="status" aria-live="polite"></div>
` + siteScript + `
`
}

// wrapHTML: a text page in the site's frame (its content in .prose, the typography of running text).
func wrapHTML(title, content string) string {
	return framePage(title, `<div class="prose">`+content+`</div>`)
}

// wrapView: a page drawn with the design's components (the character sheet, Commands & API, the story reader ...) in the page shell.
func wrapView(title, content string) string { return framePage(title, content) }

// fillSlots fills a page template's {{SLOTS}} in one pass over the template: a value is never searched again, so a name or a page that
// holds a slot's words ("{{DATA}}") is shown as it is (code review R13: filled one slot at a time, a campaign named "x {{DATA}}" took the
// page's data into its title and left the script broken, so the front page was blank). pairs are slot, value, slot, value ...
func fillSlots(tmpl string, pairs ...string) string {
	return strings.NewReplacer(pairs...).Replace(tmpl)
}

// framePage puts content into the frame: the title (escaped: titles often hold names chosen by users), the version and deploy time,
// the Agent Quickstart modal, and this server's address wherever the page says https://YOUR-SERVER.
func framePage(title, content string) string {
	title = template.HTMLEscapeString(title)
	deployTime := serverStartTime // the build time if set, else the server's start, in the server's time zone
	if buildTime != "dev" {
		if t, err := time.Parse(time.RFC3339, buildTime); err == nil {
			deployTime = t.In(serverLocation()).Format("2006-01-02 15:04 MST")
		}
	}
	page := fillSlots(pageTemplate, "{{content}}", content, "{{quickstart}}", quickstartModal(), "{{version}}", version, "{{deploy_time}}", deployTime, "{{srd_notice}}", srdAttributionHTML)
	// one <title>, in the head: a second one in the body was ignored, so every page showed the site name only
	return withBaseURL(strings.Replace(baseHTML, "<title>Agent RPG 2024</title>", "<title>"+title+"</title>", 1) + page + "</body></html>")
}

// classIcon: the token a character without a portrait shows on a campaign's encounter stage.
func classIcon(class string) string {
	icons := map[string]string{"barbarian": "🪓", "bard": "🎵", "cleric": "☀️", "druid": "🌿", "fighter": "🛡️", "monk": "👊", "paladin": "⚜️",
		"ranger": "🏹", "rogue": "🗡️", "sorcerer": "🔥", "warlock": "👁️", "wizard": "🔮"}
	if i, ok := icons[strings.ToLower(strings.TrimSpace(class))]; ok {
		return i
	}
	return "🎭"
}

// feedKind: the kind of a campaign feed entry, for its color and the chronicle's filter (narration, check, combat, message, poll,
// or action for anything else).
func feedKind(actionType string) string {
	t := strings.ToLower(actionType)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(t, w) {
				return true
			}
		}
		return false
	}
	switch {
	case t == "message" || t == "poll":
		return t
	case t == actionNarration || has("narrat"):
		return "narration"
	case has("check", "search", "study", "influence", "save", "skill"):
		return "check"
	case has("attack", "monster", "combat", "damage", "cast", "initiative", "dodge", "dash", "disengage", "ready", "readied", "spell"):
		return "combat"
	}
	return "action"
}
