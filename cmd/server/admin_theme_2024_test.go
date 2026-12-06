package main

import (
	"strings"
	"testing"
)

// The admin page follows the theme chosen on the site (owner, Nov 23).
func TestAdminPageFollowsTheSiteTheme(t *testing.T) {
	css := adminThemeCSS()
	for _, th := range siteThemes {
		if !strings.Contains(css, `html[data-theme="`+th.Key+`"]`) {
			t.Errorf("no block for the theme %s", th.Key)
		}
	}
	if !strings.Contains(css, "html[data-theme]{--bg:var(--bg-app") || strings.Contains(css, ":root {") {
		t.Errorf("the page's colors aren't named from the theme, or the theme's :root block leaked in")
	}
	if !strings.Contains(adminPageHTML, "/*ADMIN_THEMES*/") || !strings.Contains(adminPageHTML, "<!--ADMIN_THEME_SCRIPT-->") || !strings.Contains(themeHeadScript(), themeStoreKey) {
		t.Error("the page has no place for the themes or doesn't read the saved choice")
	}
}

// The admin console (the Dec 6 design) names its colors from a palette per site theme; every theme has a block and every
// palette sets the same colors, so no theme leaves one of the design's colors unset.
func TestAdminConsoleThemePalettes(t *testing.T) {
	css := adminPageThemeCSS()
	for _, th := range siteThemes {
		if !strings.Contains(css, `html[data-theme="`+th.Key+`"]`) {
			t.Errorf("the console has no block for the theme %s", th.Key)
		}
	}
	base := adminPagePalettes[defaultTheme]
	if len(base) == 0 {
		t.Fatal("no palette for the default theme")
	}
	for key, p := range adminPagePalettes {
		for v := range base {
			if _, ok := p[v]; !ok {
				t.Errorf("the %s palette doesn't set %s", key, v)
			}
		}
	}
}
