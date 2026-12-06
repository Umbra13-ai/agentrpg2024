package main

// The admin page (admin_2024.go has the API): the admin console of the owner's design (Dec 6, the admin-prototype): a top bar of
// tabs (Characters, Campaigns, Accounts, Monsters, Logs, Settings), tables and cards for the lists, two-column editors for a character,
// a GM character, a campaign, an account, a monster and a background-library scene, and a save bar that counts the unsaved changes.
// The page is data/admin_page_2024.html; text players wrote goes into it through esc() (or textContent), so it can never run as HTML.

import (
	_ "embed"
	"fmt"
	"strings"
)

// adminPageHTML: the page, with three places the server fills (handleAdminPage): the theme script, the themes' colors, the token square's editor.
//
//go:embed data/admin_page_2024.html
var adminPageHTML string

// adminThemeCSS: the site's themes on the profile manager (token_crop_page_2024.go), which keeps the earlier admin page's look (owner, Nov 23:
// the theme chosen on the test server is a reminder of which server it is). The page reads the same saved choice as the site (themeHeadScript,
// same origin); the site's own theme blocks give each theme's variables and the page's few colors are named from them. The admin console's
// own colors are adminPageThemeCSS.
func adminThemeCSS() string {
	var b strings.Builder
	for _, t := range siteThemes {
		b.WriteString(themeBlock(fmt.Sprintf(`html[data-theme="%s"]`, t.Key), t.Vars))
	}
	b.WriteString(`html[data-theme]{--bg:var(--bg-app,#f4f1ea);--card:var(--bg-surface,#fff);--ink:var(--text-primary,#1f1c18);--muted:var(--text-secondary,#6f695f);` +
		`--line:var(--border-subtle,#e2dccf);--accent:var(--accent-gold,#8a4a1c);--accent-ink:var(--btn-accent-text,#fff);--warn:var(--accent-crimson,#b0291c);` +
		`--ok:var(--accent-emerald,#2f6e33);--chip:var(--bg-elevated,#efe8da);--chg:var(--accent-gold-soft,#fff4cc)}` + "\n")
	return b.String()
}

// adminPagePalettes: the admin console's named colors in each of the site's themes. Midnight is the design's own palette; Parchment and
// Contrast take the site's theme tokens (themes_2024.go) and give the design's other colors a value that reads on them.
var adminPagePalettes = map[string]map[string]string{
	"midnight": {
		"--bg-outer": "#07090f", "--bg-base": "#0b0e16", "--bg-surface": "#121726", "--bg-elevated": "#192034",
		"--panel-top": "rgba(24, 30, 48, 0.94)", "--panel-bot": "rgba(18, 23, 38, 0.98)", "--line": "#262e43", "--line2": "rgba(255, 255, 255, 0.055)",
		"--border-subtle": "rgba(255, 255, 255, 0.08)", "--text": "#e6e9f2", "--soft": "#cbd5e1", "--muted": "#8b97ab", "--dim": "#5b6679",
		"--gold": "#d4a853", "--gold-b": "#eab95c", "--hp": "#34d399", "--rose": "#f43f5e", "--amber": "#f59e0b", "--blue": "#4c8bf5",
		"--strong": "#fff", "--field": "#0b0e16", "--field2": "#141a2b", "--tile": "#121726", "--tile-top": "#1b2339", "--av-a": "#24304c", "--av-b": "#121726",
		"--pt-a": "#212c47", "--pt-b": "#0f1422", "--glass": "rgba(11, 14, 22, 0.88)", "--glass2": "rgba(11, 14, 22, 0.94)", "--btn-bg": "rgba(18, 23, 38, 0.8)",
		"--th-bg": "rgba(11, 14, 22, 0.45)", "--drawer": "rgba(7, 9, 15, 0.65)", "--body-glow": "rgba(25, 32, 52, 0.55)", "--body-mid": "rgba(11, 14, 22, 0.96)",
		"--ok-t": "#6ee7b7", "--bad-t": "#fda4af", "--warn-t": "#fcd34d", "--blue-t": "#93c5fd",
	},
	"parchment": {
		"--bg-outer": "#e7dfd1", "--bg-base": "#f4efe6", "--bg-surface": "#fcfaf5", "--bg-elevated": "#ede5d8",
		"--panel-top": "#fcfaf5", "--panel-bot": "#f7f2e9", "--line": "rgba(31, 36, 48, 0.16)", "--line2": "rgba(31, 36, 48, 0.08)",
		"--border-subtle": "rgba(31, 36, 48, 0.12)", "--text": "#1f2430", "--soft": "#3d4452", "--muted": "#5c6475", "--dim": "#8a909c",
		"--gold": "#9a6b16", "--gold-b": "#82570b", "--hp": "#047857", "--rose": "#b91c1c", "--amber": "#b45309", "--blue": "#1d4ed8",
		"--strong": "#11151f", "--field": "#fffdf8", "--field2": "#ffffff", "--tile": "#f4efe6", "--tile-top": "#fcfaf5", "--av-a": "#efe5d2", "--av-b": "#e2d6c0",
		"--pt-a": "#efe5d2", "--pt-b": "#e2d6c0", "--glass": "rgba(244, 239, 230, 0.9)", "--glass2": "rgba(244, 239, 230, 0.96)", "--btn-bg": "rgba(252, 250, 245, 0.9)",
		"--th-bg": "rgba(31, 36, 48, 0.04)", "--drawer": "rgba(31, 36, 48, 0.05)", "--body-glow": "rgba(255, 255, 255, 0.6)", "--body-mid": "rgba(244, 239, 230, 0.96)",
		"--ok-t": "#047857", "--bad-t": "#b91c1c", "--warn-t": "#92400e", "--blue-t": "#1d4ed8",
	},
	"contrast": {
		"--bg-outer": "#000000", "--bg-base": "#000000", "--bg-surface": "#0a0a0f", "--bg-elevated": "#14141f",
		"--panel-top": "#0a0a0f", "--panel-bot": "#0a0a0f", "--line": "rgba(255, 255, 255, 0.32)", "--line2": "rgba(255, 255, 255, 0.18)",
		"--border-subtle": "rgba(255, 255, 255, 0.24)", "--text": "#ffffff", "--soft": "#e2e8f0", "--muted": "#cbd5e1", "--dim": "#94a3b8",
		"--gold": "#fbbf24", "--gold-b": "#fcd34d", "--hp": "#6ee7b7", "--rose": "#fca5a5", "--amber": "#fcd34d", "--blue": "#93c5fd",
		"--strong": "#ffffff", "--field": "#000000", "--field2": "#000000", "--tile": "#0a0a0f", "--tile-top": "#14141f", "--av-a": "#14141f", "--av-b": "#000000",
		"--pt-a": "#14141f", "--pt-b": "#000000", "--glass": "rgba(0, 0, 0, 0.92)", "--glass2": "rgba(0, 0, 0, 0.96)", "--btn-bg": "#000000",
		"--th-bg": "#000000", "--drawer": "#000000", "--body-glow": "#000000", "--body-mid": "#000000",
		"--ok-t": "#6ee7b7", "--bad-t": "#fca5a5", "--warn-t": "#fcd34d", "--blue-t": "#93c5fd",
	},
}

// adminPageThemeCSS: the admin console in the theme chosen on the site (owner, Nov 23: the test server's theme is a reminder of which
// server it is). The page reads the saved choice (themeHeadScript); each theme sets the design's named colors. A theme without a
// palette of its own keeps the design's (Midnight).
func adminPageThemeCSS() string {
	var b strings.Builder
	for _, t := range siteThemes {
		p, ok := adminPagePalettes[t.Key]
		if !ok {
			p = adminPagePalettes[defaultTheme]
		}
		b.WriteString(themeBlock(fmt.Sprintf(`html[data-theme="%s"]`, t.Key), p))
	}
	return b.String()
}
