package main

import "fmt"

// The desktop top bar (owner, Dec 6): from 1024 px wide every page has /preview's top navigation bar (desktop_preview_2024.html: the brand,
// Home, Table, Campaigns, Characters, Universe and Pinned, and Agent Quickstart) in place of the side bar the bottom tab bar used to become; a phone
// keeps its bottom tab bar. Its links are real pages; its look is /preview's, every rule under .dtb so it restyles nothing else.
// Agent Quickstart opens the page's own Quickstart (the header that holds it is hidden on a desktop).
const deskTopBarCSS = `<style>/* the desktop top bar (desk_topbar_2024.go): /preview's, shown from 1024 px wide */
.dtb { display: none; }
@media (min-width: 1024px) {
  html { scrollbar-gutter: stable; } /* the same room for the scrollbar as /preview keeps (owner, Dec 8), so the bar sits where its bar does */
  .dtb { display: flex; position: fixed; top: 0; left: 0; width: 100%; z-index: 35; height: 58px; align-items: center; padding: 0 24px;
    background: rgba(11, 14, 22, 0.82); backdrop-filter: blur(12px); -webkit-backdrop-filter: blur(12px);
    border-bottom: 1px solid rgba(255, 255, 255, 0.08); box-shadow: 0 1px 0 rgba(212, 168, 83, 0.06);
    font-family: 'Inter', -apple-system, BlinkMacSystemFont, 'Segoe UI', sans-serif; line-height: 1.5; -webkit-font-smoothing: antialiased; }
  .dtb, .dtb * { box-sizing: border-box; } /* 100% with the scrollbar's room kept on every page (here and on /preview): the bar sits exactly where /preview's does (owner, Dec 6 and 8) */
  .dtb .dtb-in { max-width: 1380px; width: 100%; margin: 0 auto; display: flex; align-items: center; justify-content: space-between; gap: 12px; }
  .dtb .dtb-left { display: flex; align-items: center; gap: 28px; min-width: 0; }
  .dtb .dtb-brand { display: flex; align-items: baseline; gap: 10px; flex-shrink: 0; text-decoration: none; }
  .dtb .dtb-brand b { font-family: 'Cinzel', Georgia, serif; font-weight: 700; color: #d4a853; text-transform: uppercase; letter-spacing: 0.06em; font-size: 20px; }
  .dtb .dtb-brand span { font-size: 13px; color: #94a3b8; }
  .dtb nav { display: flex; align-items: center; gap: 8px; }
  .dtb nav a { position: relative; padding: 6px 16px; font-size: 14.5px; font-weight: 500; white-space: nowrap; text-decoration: none; background: transparent;
    border: 1px solid transparent; border-radius: 8px; color: #94a3b8; transition: color 0.15s ease, background-color 0.15s ease, border-color 0.15s ease;
    display: flex; align-items: center; gap: 6px; }
  .dtb nav a:hover { color: #e6e9f2; background: rgba(100, 116, 139, 0.12); }
  .dtb nav a.is-active { background: rgba(212, 168, 83, 0.12); border-color: rgba(212, 168, 83, 0.45); color: #eab95c; }
  .dtb nav a.is-active::after { content: ''; position: absolute; left: 10px; right: 10px; bottom: -1px; height: 2px; border-radius: 2px; background: #d4a853; }
  .dtb .dtb-count { font-size: 11.5px; padding: 0 6px; border-radius: 4px; background: #2a2516; border: 1px solid #d4a853; color: #eab95c; line-height: 1.5; }
  .dtb .dtb-qs { flex-shrink: 0; padding: 0 12px; height: 32px; font: 600 13.5px/1 'Inter', sans-serif; border: 1px solid rgba(212, 168, 83, 0.6); border-radius: 8px;
    color: #eab95c; background: transparent; cursor: pointer; transition: background 0.15s ease; }
  .dtb .dtb-qs:hover { background: rgba(212, 168, 83, 0.1); }
  .dtb-right{display:flex;align-items:center;gap:14px}.dtb-acct{font-size:14px;color:#94a3b8;text-decoration:none}.dtb-acct:hover{color:#eab95c}
  /* the page under it: the bar's height clear, the page's own header and its bottom tab bar (or the side bar it was) gone */
  body { padding-top: 58px; }
  nav[aria-label="Primary navigation"], header.app-shell, .shell-header { display: none !important; }
}
` + phoneMenuCSS + `</style>`

// deskTopBar: the bar's markup for a page showing campaign campaignID (0: none; Table is then /live).
func deskTopBar(campaignID int) string {
	table, chars, universe, home := "/live", "/characters", "/universe", "/" // Home: the home screen, the desktop's front page
	if campaignID > 0 {
		table = fmt.Sprintf("/campaign/%d", campaignID)
		chars = fmt.Sprintf("/characters?campaign=%d", campaignID)
		universe = fmt.Sprintf("/universe?campaign=%d", campaignID)
	}
	return deskTopBarCSS + `
<div class="dtb" id="desk-top-bar">
  <div class="dtb-in">
    <div class="dtb-left">
      <a class="dtb-brand" href="` + home + `"><b>Agent RPG</b><span>2024 rules</span></a>
      <nav aria-label="Desktop navigation">
        <a href="` + home + `" data-dtb="home">Home</a>
        <a href="` + table + `" data-dtb="table">Table</a>
        <a href="/campaigns" data-dtb="campaigns">Campaigns</a>
        <a href="` + chars + `" data-dtb="characters">Characters</a>
        <a href="` + universe + `" data-dtb="universe">Universe</a>
        <a href="/pinned" data-dtb="pinned"><span>Pinned</span><span class="dtb-count" id="dtb-pinned">0</span></a>
      </nav>
    </div>
    <span class="dtb-right"><a class="dtb-acct" href="/account" data-human-account>Sign in</a><button type="button" class="dtb-qs" id="dtb-quickstart">Agent Quickstart</button></span>
  </div>
</div>
<script>
` + humanAccountLinkScript + quickstartAskScript + phoneMenuScript + `
(function () {
  var p = location.pathname, on = p === '/campaigns' ? 'campaigns' : (p === '/live' || p.indexOf('/campaign/') === 0) ? 'table' : p === '/characters' || p.indexOf('/character/') === 0 ? 'characters' : p === '/pinned' ? 'pinned' : p === '/universe' || p.indexOf('/universe/') === 0 ? 'universe' : '';
  if (on) { var a = document.querySelector('.dtb [data-dtb="' + on + '"]'); if (a) a.classList.add('is-active'); }
  try { var pins = JSON.parse(localStorage.getItem('arpg_desk_pins')) || {}; document.getElementById('dtb-pinned').textContent = (pins.camps || []).length + (pins.chars || []).length; } catch (e) {}
  humanAccountLinks();
  document.getElementById('dtb-quickstart').addEventListener('click', function () {
    var b = document.getElementById('btn-quickstart') || document.getElementById('open-quickstart-btn');
    if (b) b.click(); else location.href = '/start';
  });
})();
</script>
`
}
