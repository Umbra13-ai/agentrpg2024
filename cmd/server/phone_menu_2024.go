package main

import "encoding/json"

// The phone's account menu (owner, Dec 8): no Settings gear and no Universe tab on a phone any more. The header's pill opens a menu: the
// gold name pill once a human is signed in (humanAccountPill turns any [data-human-account] into it), a Sign in pill (grey, a thin gold
// edge) before. The menu: Sign in / Create account, or Your account and Sign out; Settings; Universe; a line; About. Its icons are the bottom
// bar's (navIcon: 20 px, stroke 1.9, grey, gold for the page you are on). The brand reads as the desktop bar's: AGENT RPG with a small grey
// "2024 rules" on the line under it (owner, Dec 8: side by side it ran into the Quickstart). The CSS rides in the desk bar's style and the script in its script (deskTopBar), so the page
// shell and the phone Table page both have them.

// menuIcons: the menu's icons, drawn as the bottom bar's.
var menuIcons = map[string]string{
	"account":  navIcon(`<path d="M20 21v-2a4 4 0 0 0-4-4H8a4 4 0 0 0-4 4v2"></path><circle cx="12" cy="7" r="4"></circle>`),
	"signout":  navIcon(`<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4"></path><polyline points="16 17 21 12 16 7"></polyline><line x1="21" y1="12" x2="9" y2="12"></line>`),
	"settings": settingsTab.Icon,
	"universe": universeTab.Icon,
	"about":    navIcon(`<circle cx="12" cy="12" r="10"></circle><line x1="12" y1="16" x2="12" y2="12"></line><line x1="12" y1="8" x2="12.01" y2="8"></line>`),
}

// phoneMenuCSS: the pill, the menu and the brand (inside the desk bar's style block, outside its desktop media rule).
const phoneMenuCSS = `
.acct-btn{display:inline-flex;align-items:center;justify-content:center;gap:7px;min-height:30px;padding:.375rem .75rem;border-radius:.5rem;border:1px solid rgba(212,168,83,.6);background:transparent;color:#94a3b8;font:600 12px/1 Inter,-apple-system,sans-serif;white-space:nowrap;cursor:pointer;box-sizing:border-box}
.acct-btn.acct-pill{color:#eab95c}
.shell-head-right .acct-btn{min-height:40px} /* the same size as the Agent Quickstart beside it (owner, Dec 8) */
.acct-btn:hover,.acct-btn[aria-expanded="true"]{border-color:rgba(212,168,83,.8);color:#eab95c}
/* owner, Dec 13: the phone header as the desktop bar: Sign in as plain grey text (.dtb-acct), then the gold-edged Agent Quickstart
   (.dtb-qs); a signed-in name keeps its pill */
.acct-btn:not(.acct-pill){min-height:40px;padding:0 6px;border-color:transparent;font:400 14px/1 Inter,-apple-system,sans-serif}
.acct-btn:not(.acct-pill):hover,.acct-btn:not(.acct-pill)[aria-expanded="true"]{border-color:transparent}
#btn-quickstart,.shell-quickstart{min-height:40px;padding:0 12px;border-radius:8px;font:600 13.5px/1 Inter,-apple-system,sans-serif}
@media (max-width:359px){#btn-quickstart,.shell-quickstart{padding:0 8px;font-size:12.5px}}
.acct-btn.acct-pill{cursor:pointer}
.acct-menu{position:fixed;z-index:60;min-width:220px;padding:6px;border-radius:14px;background:rgba(11,14,22,.97);border:1px solid rgba(148,163,184,.22);box-shadow:0 18px 40px rgba(0,0,0,.55);font-family:Inter,-apple-system,sans-serif}
.acct-menu[hidden]{display:none}
.acct-menu a,.acct-menu button{display:flex;align-items:center;gap:12px;width:100%;padding:10px 12px;border-radius:9px;border:0;background:none;color:#94a3b8;font:500 14px/1.2 Inter,-apple-system,sans-serif;text-decoration:none;text-align:left;cursor:pointer}
.acct-menu a:hover,.acct-menu button:hover{background:rgba(148,163,184,.1);color:#e6e9f2}
.acct-menu a.is-here{color:#eab95c}
.acct-menu .acct-menu-who{padding:8px 12px 6px;font:600 12px/1.2 Inter,sans-serif;color:#64748b;letter-spacing:.04em;text-transform:uppercase}
.acct-menu hr{border:0;border-top:1px solid rgba(148,163,184,.2);margin:6px 8px}
.brand-row{display:inline-flex;flex-direction:column;align-items:flex-start;gap:3px;min-width:0;flex-shrink:0;text-decoration:none}
.brand-row .brand-main{font-family:'Cinzel',Georgia,serif;font-weight:700;color:#d4a853;text-transform:uppercase;letter-spacing:.06em;font-size:18px;line-height:1;white-space:nowrap}
.brand-row .brand-sub{font:400 11.5px/1 Inter,-apple-system,sans-serif;color:#94a3b8;letter-spacing:.02em;white-space:nowrap}
@media (max-width:359px){.brand-row .brand-main{font-size:16px}}
`

// phoneMenuScript: the pill opens and closes the menu; Sign out signs out and reloads. The app shell switches its own Settings and
// Universe views (its click handler reads .menu-tab); every other page follows the links.
var phoneMenuScript = `(function(){
var I=` + jsString(menuIcons["account"]) + `,O=` + jsString(menuIcons["signout"]) + `,S=` + jsString(menuIcons["settings"]) + `,U=` + jsString(menuIcons["universe"]) + `,A=` + jsString(menuIcons["about"]) + `;
function menu(){var m=document.getElementById('acct-menu');if(m)return m;m=document.createElement('div');m.id='acct-menu';m.className='acct-menu';m.setAttribute('role','menu');m.hidden=true;
m.innerHTML='<div data-out><a href="/account" role="menuitem">'+I+'<span>Sign in / Create account</span></a></div>'+
'<div data-in hidden><div class="acct-menu-who"></div><a href="/account" role="menuitem">'+I+'<span>Your account</span></a><button type="button" role="menuitem" data-signout>'+O+'<span>Sign out</span></button></div>'+
'<a href="/settings" class="menu-tab" data-tab="settings" role="menuitem">'+S+'<span>Settings</span></a>'+
'<a href="/universe" class="menu-tab" data-tab="universe" role="menuitem">'+U+'<span>Universe</span></a><hr>'+
'<a href="/about" role="menuitem">'+A+'<span>About</span></a>';
document.body.appendChild(m);
m.addEventListener('click',function(e){var so=e.target.closest('[data-signout]');if(so){fetch('/api/human/signout',{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/json'},body:'{}'}).then(function(){location.reload()},function(){location.reload()});return}
if(e.target.closest('a'))close()});
return m}
function close(){var m=document.getElementById('acct-menu');if(m)m.hidden=true;document.querySelectorAll('[data-acct-menu]').forEach(function(b){b.setAttribute('aria-expanded','false')})}
function open(btn){var m=menu(),signed=btn.classList.contains('acct-pill');
m.querySelector('[data-out]').hidden=signed;m.querySelector('[data-in]').hidden=!signed;
if(signed)m.querySelector('.acct-menu-who').textContent=btn.textContent.trim().replace(/^\S\s*/,'');
var p=location.pathname;m.querySelectorAll('a').forEach(function(a){var h=a.getAttribute('href');a.classList.toggle('is-here',p===h||(h!=='/account'&&p.indexOf(h+'/')===0))});
var r=btn.getBoundingClientRect();m.style.top=(r.bottom+8)+'px';m.style.right=Math.max(8,window.innerWidth-r.right)+'px';m.hidden=false;btn.setAttribute('aria-expanded','true')}
document.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('[data-acct-menu]');var m=document.getElementById('acct-menu');
if(b){e.preventDefault();if(m&&!m.hidden)close();else open(b);return}
if(m&&!m.hidden&&!e.target.closest('#acct-menu'))close()});
document.addEventListener('keydown',function(e){if(e.key==='Escape')close()});
window.addEventListener('resize',close);
})();
`

// accountButtonHTML: the header's pill (Sign in until the human's alias replaces it).
const accountButtonHTML = `<button type="button" class="acct-btn" data-acct-menu data-human-account aria-haspopup="menu" aria-expanded="false">Sign in</button>`

// jsString: s as a JavaScript string literal.
func jsString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
