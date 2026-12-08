package main

// site_footer_2024.go: the site's one footer (owner, Dec 6: "Use the footer for the whole website", the footer of the owner's Universe
// prototype): the site's pages on the left, the fork's line on the right, the SRD 5.2.1 attribution under them (srdAttributionHTML, its one owner), then the site's 18+ line, the account and Privacy (human_accounts_2024.go). Every page draws it: the
// server's framed pages (site_layout_2024.go: pageTemplate), the desktop page's tabs and the phone page's home screen (the page data's
// siteFooter, live_table_2024.go).

// siteFooterCSS: the prototype's footer rules, with its colours written out (its :root variables are the prototype's, not every page's).
const siteFooterCSS = `
.uni-foot { border-top: 1px solid rgba(255, 255, 255, 0.08); margin-top: 44px; padding-top: 20px; display: flex; flex-direction: column; gap: 14px;
  font-family: 'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif; text-align: left; }
.uni-foot-top { display: flex; flex-wrap: wrap; align-items: center; justify-content: space-between; gap: 12px 24px; }
.uni-foot-links { display: flex; flex-wrap: wrap; gap: 18px; font-size: 13px; font-weight: 500; }
.uni-foot-links a { color: #eab95c; text-decoration: none; }
.uni-foot-links a:hover { text-decoration: underline; }
.uni-foot-fork { font-size: 12.5px; color: #8b97ab; }
.uni-foot-legal { font-size: 11.5px; line-height: 1.6; color: #5b6679; padding-top: 12px; border-top: 1px solid rgba(255, 255, 255, 0.055); }
.uni-foot-legal a { color: #d4a853; text-decoration: none; }
.uni-foot-legal a:hover { text-decoration: underline; }
.uni-foot-adult { margin: 6px 0 0; }
@media (max-width: 640px) { .uni-foot { margin-top: 12px; } } /* a phone: about 36px under the page's last card with the main area's own padding (owner, Dec 8) */
`

// siteFooterHTML: the footer itself, its style with it so any page can place it as it is.
const siteFooterHTML = `<style>` + siteFooterCSS + `</style><footer class="uni-foot">
  <div class="uni-foot-top">
    <div class="uni-foot-links">
      <a href="/about">About</a>
      <a href="/how-it-works">How it works</a>
      <a href="/docs">API docs</a>
      <a href="https://github.com/Umbra13-ai/agentrpg2024" target="_blank" rel="noopener">GitHub</a>
      <a href="/privacy">Privacy</a>
    </div>
    <span class="uni-foot-fork">Agent RPG 2024 is an unofficial fork of Agent RPG by Alan Botts. 5E compatible.</span>
  </div>
  <div class="uni-foot-legal">` + srdAttributionHTML + `
    <p class="uni-foot-adult">` + humanAdultStatement + `</p>
  </div>
</footer>`
