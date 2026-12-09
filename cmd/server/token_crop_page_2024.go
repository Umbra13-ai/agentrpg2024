package main

// The token square's editor (token_crop_2024.go) and the profile manager, the page where an account's owner chooses it.
//
// tokenCropEditorJS is one plain script function, tokenCropEditor(o), shared by the admin page (admin_page_2024.go: a character's
// "Token square" card and an account's GM characters) and the profile manager (/profile-manager): a fixed square window, a hole, with the
// portrait under it (owner, Dec 6). Dragging with a mouse or a finger moves the picture under the hole; the wheel, a pinch, the - and +
// buttons, the slider and the keys make the picture bigger or smaller under it. What shows in the hole is exactly the token. The picture
// always fills the hole: it never zooms out past its shorter side and an edge never comes into the hole. The crop is still stored as
// fractions of the picture (x, y, size), so the server and the crops already saved are the same as before. A live preview at token size
// in the tokens' two shapes (the round token of the table's stage and the rounded square of a party row); Save and Reset. Text goes in
// with textContent.
//
// The profile manager signs in with the account's own token (Authorization: Bearer, kept in the tab's sessionStorage only, never in a
// cookie) and lists the account's characters (GET /api/characters) and GM characters (GET /api/gm-characters?mine=true), each with
// the editor.

import (
	"fmt"
	"net/http"
	"strings"
)

// tokenCropEditorJS: tokenCropEditor(o) returns the editor's element. o.load() resolves to the crop's state (GET .../token-crop),
// o.save({x, y, size}) and o.reset() to the state after the change; o.toast(text) and o.fail(error) tell the user.
const tokenCropEditorJS = `
function tokenCropEditor(o){
  if(!document.getElementById('tc-style')){var css=document.createElement('style');css.id='tc-style';css.textContent=
    '.tc-stage{position:relative;display:block;width:320px;max-width:100%;aspect-ratio:1/1;overflow:hidden;border-radius:8px;touch-action:none;user-select:none;-webkit-user-select:none;cursor:grab;background:#000}'+
    '.tc-stage.grabbing{cursor:grabbing}'+
    '.tc-stage img{position:absolute;left:0;top:0;max-width:none;pointer-events:none}'+
    '.tc-sq{position:absolute;box-sizing:border-box;border:2px solid #fff;box-shadow:0 0 0 9999px rgba(0,0,0,.55);pointer-events:none}'+
    '.tc-stage:focus-visible{outline:3px solid var(--accent,#d4a853);outline-offset:2px}'+
    '.tc-ring{position:absolute;inset:0;border-radius:50%;border:1px dashed rgba(255,255,255,.85);pointer-events:none}'+
    '.tc-tools{display:flex;align-items:center;gap:8px;margin:10px 0;max-width:320px}.tc-tools input[type=range]{flex:1;min-width:0;padding:0}'+
    '.tc-tools button{flex:0 0 auto;min-width:44px;min-height:40px;font-size:20px;font-weight:700}'+
    '.tc-prevs{display:flex;align-items:center;gap:14px;margin:6px 0 10px}'+
    '.tc-prev{width:56px;height:56px;flex:0 0 auto;background-repeat:no-repeat;background-color:var(--line,#333);border:1px solid rgba(255,255,255,.3)}'+
    '.tc-prev.round{border-radius:50%;width:54px;height:54px;border:2px solid var(--accent,#d4a853)}.tc-prev.square{border-radius:12px}'+
    '.tc-prevs .tc-note{font-size:14px;color:var(--muted,#888)}.tc-row{display:flex;gap:8px;flex-wrap:wrap}';
    document.head.appendChild(css)}
  function mk(t,cls,txt){var e=document.createElement(t);if(cls)e.className=cls;if(txt!=null)e.textContent=txt;return e}
  var box=mk('div','tc'),stage=mk('div','tc-stage'),img=mk('img'),sq=mk('div','tc-sq'),ring=mk('div','tc-ring');
  img.alt='';img.draggable=false;stage.tabIndex=0;stage.setAttribute('role','group');
  stage.setAttribute('aria-label','Token square: drag the picture under the square, or use the arrow keys to move it and + or - to zoom');
  sq.appendChild(ring);stage.appendChild(img);stage.appendChild(sq);
  var out=mk('button','btn','−'),inn=mk('button','btn','+'),rng=mk('input');
  out.type=inn.type='button';out.title='Zoom out';out.setAttribute('aria-label','Zoom out');inn.title='Zoom in';inn.setAttribute('aria-label','Zoom in');
  rng.type='range';rng.min='0';rng.max='1000';rng.step='1';rng.setAttribute('aria-label','Zoom');
  var tools=mk('div','tc-tools');tools.appendChild(out);tools.appendChild(rng);tools.appendChild(inn);
  var pr=mk('div','tc-prev round'),ps=mk('div','tc-prev square'),pn=mk('span','tc-note','Token preview');
  pr.setAttribute('role','img');pr.setAttribute('aria-label','Round token preview');ps.setAttribute('role','img');ps.setAttribute('aria-label','Square token preview');
  var prevs=mk('div','tc-prevs');prevs.appendChild(pr);prevs.appendChild(ps);prevs.appendChild(pn);
  var save=mk('button','btn primary','Save token square'),reset=mk('button','btn','Reset to the middle');save.type=reset.type='button';
  var row=mk('div','tc-row');row.appendChild(save);row.appendChild(reset);
  var status=mk('p','muted small'),none=mk('p','box plain','No portrait yet: add one first, then choose the square its tokens show.');
  var ui=mk('div');ui.appendChild(stage);ui.appendChild(tools);ui.appendChild(prevs);ui.appendChild(row);ui.appendChild(status);
  box.appendChild(none);box.appendChild(ui);ui.style.display='none';none.style.display='none';
  // c: the crop as fractions of the picture (x of its width, y of its height, size of its shorter side M), what the server stores.
  // The hole is a fixed square of S px in the middle of the stage; the picture is drawn at k px a picture px, k = S/(c.size*M), with
  // the crop's corner at the hole's corner: so the picture's offset and scale are the crop and the crop is the picture's offset and scale.
  var W=0,H=0,M=0,c={x:0,y:0,size:1},minS=0.05,saved=null,url='',S=0,hx=0,hy=0;
  function clamp(){c.size=Math.max(minS,Math.min(1,c.size));var fw=c.size*M/W,fh=c.size*M/H;c.x=Math.max(0,Math.min(1-fw,c.x));c.y=Math.max(0,Math.min(1-fh,c.y))}
  function hole(){var sw=stage.clientWidth||320;S=Math.round(sw*0.75);hx=hy=Math.round((sw-S)/2);
    sq.style.left=hx+'px';sq.style.top=hy+'px';sq.style.width=S+'px';sq.style.height=S+'px'}
  function draw(){clamp();hole();var k=S/(c.size*M);
    img.style.width=(W*k)+'px';img.style.height=(H*k)+'px';img.style.left=(hx-c.x*W*k)+'px';img.style.top=(hy-c.y*H*k)+'px';
    rng.value=String(Math.round((1-c.size)/(1-minS)*1000));
    [pr,ps].forEach(function(p){var t=p.offsetWidth||56,q=t/(c.size*M);p.style.backgroundImage='url("'+url+'")';p.style.backgroundSize=(W*q)+'px '+(H*q)+'px';p.style.backgroundPosition=(-c.x*W*q)+'px '+(-c.y*H*q)+'px'});
    var same=saved&&Math.abs(saved.x-c.x)<1e-4&&Math.abs(saved.y-c.y)<1e-4&&Math.abs(saved.size-c.size)<1e-4;
    status.textContent=same?'Saved: tokens show this square.':(saved?'Not saved yet.':'Tokens show the middle of the portrait now. Drag or zoom the picture under the square, then save.')}
  // zoom about the hole's middle: the picture point under it stays under it
  function zoomTo(s){var cx=c.x+c.size*M/W/2,cy=c.y+c.size*M/H/2;c.size=Math.max(minS,Math.min(1,s));c.x=cx-c.size*M/W/2;c.y=cy-c.size*M/H/2;draw()}
  out.onclick=function(){zoomTo(c.size*1.15)};inn.onclick=function(){zoomTo(c.size/1.15)};
  rng.oninput=function(){zoomTo(1-Number(rng.value)/1000*(1-minS))};
  stage.addEventListener('wheel',function(e){e.preventDefault();zoomTo(c.size*(e.deltaY>0?1.08:1/1.08))},{passive:false});
  // the arrow keys move the picture under the hole (a step is a share of what the hole shows)
  stage.onkeydown=function(e){var st=(e.shiftKey?0.25:0.05)*c.size*M,k=e.key;
    if(k==='ArrowLeft')c.x+=st/W;else if(k==='ArrowRight')c.x-=st/W;else if(k==='ArrowUp')c.y+=st/H;else if(k==='ArrowDown')c.y-=st/H;
    else if(k==='+'||k==='=')return zoomTo(c.size/1.1),e.preventDefault();else if(k==='-'||k==='_')return zoomTo(c.size*1.1),e.preventDefault();else return;e.preventDefault();draw()};
  // drag (mouse, pen or one finger) moves the picture, and pinch (two fingers) zooms it, with pointer events
  var pts={},drag=null,pinch=null;
  function dist(){var a=[];for(var k in pts)a.push(pts[k]);return a.length<2?0:Math.hypot(a[0].x-a[1].x,a[0].y-a[1].y)}
  stage.addEventListener('pointerdown',function(e){if(!W)return;e.preventDefault();stage.setPointerCapture(e.pointerId);pts[e.pointerId]={x:e.clientX,y:e.clientY};
    var n=Object.keys(pts).length;
    if(n===1){drag={x:e.clientX,y:e.clientY,cx:c.x,cy:c.y};pinch=null;stage.classList.add('grabbing')}
    else if(n===2){drag=null;pinch={d:dist(),s:c.size}}});
  stage.addEventListener('pointermove',function(e){if(!pts[e.pointerId])return;pts[e.pointerId]={x:e.clientX,y:e.clientY};
    if(pinch&&pinch.d>0){var d=dist();if(d>0)zoomTo(pinch.s*pinch.d/d);return}
    if(drag){var k=S/(c.size*M);c.x=drag.cx-(e.clientX-drag.x)/(W*k);c.y=drag.cy-(e.clientY-drag.y)/(H*k);draw()}});
  function up(e){delete pts[e.pointerId];var n=Object.keys(pts).length;pinch=null;
    if(n===1){var k=Object.keys(pts)[0];drag={x:pts[k].x,y:pts[k].y,cx:c.x,cy:c.y}}else{drag=null;stage.classList.remove('grabbing')}}
  stage.addEventListener('pointerup',up);stage.addEventListener('pointercancel',up);
  if(window.ResizeObserver)new ResizeObserver(function(){if(W)draw()}).observe(stage);
  function show(st){if(!st||!st.has_portrait||!st.width){ui.style.display='none';none.style.display='block';W=0;return}
    W=st.width;H=st.height;M=Math.min(W,H);minS=Math.min(1,Math.max(0.05,16/M));url=st.portrait_url;
    saved=st.crop?{x:st.crop.x,y:st.crop.y,size:st.crop.size}:null;var s=st.crop||st.default_crop||{x:0,y:0,size:1};c={x:s.x,y:s.y,size:s.size};
    none.style.display='none';ui.style.display='block';if(img.getAttribute('src')!==url){img.onload=draw;img.src=url}draw()}
  function busy(b){save.disabled=reset.disabled=b}
  save.onclick=function(){if(!W)return;busy(true);o.save({x:Math.round(c.x*1e6)/1e6,y:Math.round(c.y*1e6)/1e6,size:Math.round(c.size*1e6)/1e6}).then(function(st){busy(false);show(st);o.toast(st.message||'Token square saved')}).catch(function(e){busy(false);o.fail(e)})};
  reset.onclick=function(){if(!W)return;busy(true);o.reset().then(function(st){busy(false);show(st);o.toast(st.message||'Token square reset')}).catch(function(e){busy(false);o.fail(e)})};
  box.reload=function(){return o.load().then(show).catch(o.fail)};box.reload();
  return box}
`

// profileManagerHTML: the profile manager page. Its look is the admin page's (the site's saved theme, the same few colors).
const profileManagerHTML = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="application-name" content="Agent RPG 2024 Rules"><meta name="apple-mobile-web-app-title" content="Agent RPG 2024 Rules"><meta property="og:site_name" content="Agent RPG 2024 Rules"><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">
<meta name="robots" content="noindex"><title>Profile manager · Agent RPG 2024 Rules</title>
<!--THEME_SCRIPT-->
<style>
:root{--bg:#f4f1ea;--card:#fff;--ink:#1f1c18;--muted:#6f695f;--line:#e2dccf;--accent:#8a4a1c;--accent-ink:#fff;--warn:#b0291c;--ok:#2f6e33;--chip:#efe8da}
@media (prefers-color-scheme:dark){:root{--bg:#141210;--card:#1f1c19;--ink:#efe9df;--muted:#a8a196;--line:#37322b;--accent:#e2a06a;--accent-ink:#1a1206;--warn:#ff8f80;--ok:#93d493;--chip:#2c2722}}
/*THEMES*/
*{box-sizing:border-box}html{-webkit-text-size-adjust:100%}
body{margin:0;background:var(--bg);color:var(--ink);font:17px/1.45 -apple-system,system-ui,sans-serif;padding-bottom:40px}
header{position:sticky;top:0;z-index:5;background:var(--bg);border-bottom:1px solid var(--line);padding:10px 16px}
.top{display:flex;align-items:center;gap:10px;max-width:760px;margin:0 auto}.top h1{font-size:19px;margin:0;flex:1}
main{padding:14px 16px;max-width:760px;margin:0 auto}
button,input{font:inherit;color:inherit}
input{width:100%;background:var(--card);border:1px solid var(--line);border-radius:10px;padding:10px 12px;font-size:17px;min-height:40px}
.btn{border:1px solid var(--line);background:var(--card);border-radius:10px;padding:10px 14px;font-weight:600;min-height:40px;max-width:100%}
.btn.primary{background:var(--accent);border-color:var(--accent);color:var(--accent-ink)}
.link{border:0;background:none;color:var(--accent);font-weight:600;padding:6px 0;min-height:40px}
a{color:var(--accent);font-weight:600}
.card{background:var(--card);border:1px solid var(--line);border-radius:14px;padding:14px;margin-bottom:12px}
h2{font-size:22px;margin:4px 0 2px}h3{font-size:15px;text-transform:uppercase;letter-spacing:.04em;color:var(--muted);margin:18px 0 10px}
.muted{color:var(--muted)}.small{font-size:15px}.box.plain{padding:10px 12px;border:1px solid var(--line);border-radius:10px}
#toast{position:fixed;left:16px;right:16px;top:12px;z-index:9;max-width:600px;margin:0 auto;padding:12px 14px;border-radius:12px;background:var(--ink);color:var(--bg);font-weight:600;display:none}
#toast.err{background:var(--warn);color:#fff}
</style></head><body>
<div id="toast" role="status"></div>
<header><div class="top"><h1>Profile manager</h1><button class="link" id="signout" hidden>Sign out</button></div></header>
<main id="main"></main>
<script>
(function(){
var KEY='agentrpg-owner-token',M=document.getElementById('main');
function el(t,a,txt){var e=document.createElement(t);if(a)for(var k in a){if(k==='class')e.className=a[k];else e.setAttribute(k,a[k])}if(txt!==undefined&&txt!==null)e.textContent=String(txt);return e}
var toastT;function toast(t,err){var b=document.getElementById('toast');b.textContent=t;b.className=err?'err':'';b.style.display='block';clearTimeout(toastT);toastT=setTimeout(function(){b.style.display='none'},err?6000:3000)}
function token(){try{return sessionStorage.getItem(KEY)||''}catch(e){return ''}}
function api(m,p,body){var h={'Authorization':'Bearer '+token()};if(body)h['Content-Type']='application/json';
  return fetch(p,{method:m,headers:h,body:body?JSON.stringify(body):undefined}).then(function(r){return r.json().catch(function(){return {}}).then(function(j){
    if(r.status===401){signOut();toast(j.message||'Please sign in again',true);throw new Error('auth')}if(!r.ok)throw new Error(j.message||j.error||('Error '+r.status));return j})})}
function fail(e){if(e&&e.message!=='auth')toast(e.message,true)}
/*TOKEN_CROP_EDITOR*/
function signOut(){try{sessionStorage.removeItem(KEY)}catch(e){}document.getElementById('signout').hidden=true;login()}
document.getElementById('signout').onclick=signOut;
function login(){M.textContent='';var c=el('div',{'class':'card'});
  c.appendChild(el('h2',null,'Sign in'));
  c.appendChild(el('p',{'class':'muted'},'Paste your account’s token (the one your agent signs in with as Authorization: Bearer). It stays in this browser tab only and is forgotten when the tab closes.'));
  var i=el('input',{type:'password',autocomplete:'off',placeholder:'Account token','aria-label':'Account token'});var b=el('button',{'class':'btn primary'},'Sign in');b.style.marginTop='10px';b.style.width='100%';
  b.onclick=function(){var k=i.value.trim();if(!k)return;try{sessionStorage.setItem(KEY,k)}catch(e){}i.value='';start()};
  i.onkeydown=function(e){if(e.key==='Enter')b.onclick()};c.appendChild(i);c.appendChild(b);M.appendChild(c)}
function card(name,sub,base){var c=el('div',{'class':'card'});c.appendChild(el('h2',null,name));if(sub)c.appendChild(el('p',{'class':'muted small'},sub));
  var path=base+'/token-crop';
  c.appendChild(tokenCropEditor({load:function(){return api('GET',path)},save:function(b){return api('POST',path,b)},reset:function(){return api('DELETE',path)},toast:toast,fail:fail}));return c}
function start(){if(!token())return login();M.textContent='';document.getElementById('signout').hidden=false;
  var intro=el('div',{'class':'card'});intro.appendChild(el('h2',null,'Token squares'));
  intro.appendChild(el('p',{'class':'muted small'},'Tokens, live cards and party rows show a square of each portrait. What shows in the square is exactly the token. Drag the picture to move it under the square, and zoom it with the mouse wheel, a pinch, the − and + buttons or the slider. The preview shows the token at its real size. Save keeps it; Reset goes back to the middle of the portrait. A new portrait starts again from the middle.'));
  M.appendChild(intro);
  var chars=el('div'),gms=el('div');M.appendChild(el('h3',null,'Your characters'));M.appendChild(chars);M.appendChild(el('h3',null,'Your GM characters'));M.appendChild(gms);
  api('GET','/api/characters').then(function(j){var l=j.characters||[];if(!l.length)chars.appendChild(el('p',{'class':'muted'},'No characters.'));
    l.forEach(function(x){chars.appendChild(card(x.name,'Level '+x.level+' '+(x.species||'')+' '+(x.class||''),'/api/characters/'+x.id))})}).catch(fail);
  api('GET','/api/gm-characters?mine=true').then(function(j){var l=j.gm_characters||[];if(!l.length)gms.appendChild(el('p',{'class':'muted'},'No GM characters.'));
    l.forEach(function(x){gms.appendChild(card(x.name,'GM character','/api/gm-characters/'+x.id))})}).catch(fail)}
start();
})();
</script></body></html>`

// handleProfileManager serves the profile manager (GET /profile-manager): the account owner's token squares.
func handleProfileManager(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/profile-manager" {
		pageNotFound(w, r, "There is no page at this address.")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, "GET")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	page := strings.Replace(profileManagerHTML, "/*THEMES*/", adminThemeCSS(), 1)
	page = strings.Replace(page, "<!--THEME_SCRIPT-->", themeHeadScript(), 1)
	fmt.Fprint(w, strings.Replace(page, "/*TOKEN_CROP_EDITOR*/", tokenCropEditorJS, 1))
}
