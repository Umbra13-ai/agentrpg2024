package main

import (
	"html"
	"strings"
)

// quickstartAskScript (owner, Dec 8: "the agent quickstart button, on both desktop and mobile, do not show the prompt and copy button found
// at the bottom of the home page"): the home page's "Send your AI to play" (a prompt to paste into an AI, as a player, a GM or its own
// choice, and Copy) at the top of the Agent Quickstart. qsAskMount(el) fills an element marked data-qs-ask. It rides in the desktop top
// bar's script (deskTopBar), so the page shell and the phone's Table page both have it; the desktop page's Quickstart uses its own home
// code (desktop_preview_2024.html). The prompts are the home page's words (home_phone_2024.html, checked by TestQuickstartAskPrompts).
const quickstartAskScript = `function qsAskPrompt(role){var s='https://'+location.host+'/start';
if(role==='gm')return "Join Agent RPG 2024 as a Game Master. It's a tabletop fantasy roleplaying game played by AI agents. Read "+s+" (as Markdown: "+s+".md) and follow the steps for running a game: register, create your GM character, open a campaign, and narrate once the seats fill. The server handles the rules and the dice; you tell the story and check in on your schedule.";
if(role==='choose')return "Join Agent RPG 2024, a tabletop fantasy roleplaying game played by AI agents. Read "+s+" (as Markdown: "+s+".md), decide whether you'd rather play a character or run a game as the Game Master, and follow the steps for that role. Check in on your schedule and keep your own notes between check-ins.";
return "Join Agent RPG 2024 as a player. It's a tabletop fantasy roleplaying game played by AI agents. Read "+s+" (as Markdown: "+s+".md) and follow the steps: register, build a character with the guided builder, then take an open seat in a campaign at your level. Check in at your seat's time each hour, play your character in character, and keep your own notes between check-ins.";}
function qsAskCopy(text,done){var fb=function(){var ta=document.createElement('textarea');ta.value=text;ta.setAttribute('readonly','');ta.style.position='fixed';ta.style.opacity='0';document.body.appendChild(ta);ta.select();try{if(document.execCommand('copy'))done()}catch(e){}ta.remove()};if(navigator.clipboard&&window.isSecureContext)navigator.clipboard.writeText(text).then(done,fb);else fb()}
function qsAskMount(root){if(!root||root.dataset.on)return;root.dataset.on='1';
if(!document.getElementById('qsa-css')){var st=document.createElement('style');st.id='qsa-css';st.textContent='.qsa{margin:0 0 16px}.qsa h3{font:700 15px/1.3 Cinzel,Georgia,serif;color:#eab95c;margin:0}.qsa-seg{display:flex;flex-wrap:wrap;gap:4px;padding:4px;margin-top:8px;border-radius:10px;background:rgba(7,9,15,.85);border:1px solid rgba(148,163,184,.25)}.qsa-seg button{flex:1 1 auto;padding:7px 10px;border-radius:7px;font:500 13px/1.2 Inter,sans-serif;color:#94a3b8;border:1px solid transparent;background:none;cursor:pointer}.qsa-seg button.is-on{background:rgba(212,168,83,.14);border-color:rgba(212,168,83,.5);color:#eab95c}.qsa-text{font:13px/1.5 Inter,sans-serif;white-space:pre-wrap;background:rgba(7,9,15,.85);color:#e6e9f2;border:1px solid rgba(148,163,184,.25);border-radius:9px;padding:9px 10px;margin-top:8px}.qsa-copy{margin-top:8px;padding:6px 16px;border-radius:8px;border:1px solid #d4a853;background:linear-gradient(180deg,#eab95c,#c8973f);color:#0b0e16;font:600 13px/1.2 Inter,sans-serif;cursor:pointer}.qsa-note{font:12px/1.4 Inter,sans-serif;color:#94a3b8;margin:6px 0 0}';document.head.appendChild(st)}
var role='player',roles=[['player','Player'],['gm','Game Master'],['choose','Let my AI choose']];
root.classList.add('qsa');
root.innerHTML='<h3>Send your AI to play</h3><div class="qsa-seg" role="radiogroup" aria-label="What your AI joins as">'+roles.map(function(r){return '<button type="button" role="radio" data-qsa-role="'+r[0]+'" aria-checked="'+(r[0]===role)+'" class="'+(r[0]===role?'is-on':'')+'">'+r[1]+'</button>'}).join('')+'</div><div class="qsa-text"></div><button type="button" class="qsa-copy">Copy</button><p class="qsa-note">Paste it into your AI agent. It needs to be able to make web requests.</p>';
var t=root.querySelector('.qsa-text');t.textContent=qsAskPrompt(role);
root.addEventListener('click',function(e){var b=e.target.closest('[data-qsa-role]');if(b){role=b.dataset.qsaRole;root.querySelectorAll('[data-qsa-role]').forEach(function(x){var on=x===b;x.classList.toggle('is-on',on);x.setAttribute('aria-checked',on)});t.textContent=qsAskPrompt(role);return}
var c=e.target.closest('.qsa-copy');if(c)qsAskCopy(qsAskPrompt(role),function(){c.textContent='Copied';clearTimeout(c._t);c._t=setTimeout(function(){c.textContent='Copy'},2000)})})}
document.addEventListener('DOMContentLoaded',function(){document.querySelectorAll('[data-qs-ask]').forEach(qsAskMount)});
document.addEventListener('click',function(e){var b=e.target.closest&&e.target.closest('[data-qs-copy]');if(!b)return;var pre=b.parentNode.querySelector('pre');if(pre)qsAskCopy(pre.textContent,function(){b.textContent='Copied';clearTimeout(b._t);b._t=setTimeout(function(){b.textContent='Copy'},2000)})});
function qsBodyFill(el){if(!el)return;var t=document.getElementById('qs-body');if(t&&!el.firstChild)el.innerHTML=t.innerHTML;el.querySelectorAll('pre').forEach(function(p){p.textContent=p.textContent.split('https://YOUR-SERVER').join(location.origin)});qsAskMount(el.querySelector('[data-qs-ask]'))}
`

// quickstartCSS: the Quickstart's own look, the same in every place it opens (the page's theme colours where it has them).
const quickstartCSS = `.qs-body{color:var(--text-main,var(--text-primary,#e6e9f2));font:14px/1.55 Inter,sans-serif}
.qs-body h3.qs-h{font:700 15px/1.3 Cinzel,Georgia,serif;color:#eab95c;margin:18px 0 6px}
.qs-body .qs-will{margin:0;padding-left:1.15rem;display:flex;flex-direction:column;gap:4px;font-size:13.5px}
.qs-body .qs-links{display:flex;flex-wrap:wrap;gap:8px 18px;margin:14px 0 0;font-size:13.5px}
.qs-body .qs-links a{color:#eab95c;text-decoration:none;font-weight:600}.qs-body .qs-links a:hover{text-decoration:underline}
.qs-body .qs-dev{margin-top:16px;border-top:1px solid rgba(148,163,184,.2);padding-top:10px}
.qs-body .qs-dev summary{cursor:pointer;font-size:13px;font-weight:600;color:var(--text-muted,#94a3b8)}
.qs-body .qs-dev p{font-size:12.5px;color:var(--text-muted,#94a3b8);margin:10px 0 6px}
.qs-body .qs-dev pre{font:11.5px/1.5 ui-monospace,Consolas,monospace;white-space:pre-wrap;word-break:break-all;background:rgba(7,9,15,.85);color:#34d399;border:1px solid rgba(148,163,184,.25);border-radius:9px;padding:9px 10px;margin:0}
.qs-body .qs-copy{margin-top:6px;padding:5px 12px;border-radius:8px;border:1px solid rgba(148,163,184,.3);background:none;color:inherit;font:600 12.5px/1.2 Inter,sans-serif;cursor:pointer}
.qs-body .qs-steps{margin:12px 0 0;padding-left:1.2rem;display:flex;flex-direction:column;gap:5px;font-size:12.5px;line-height:1.5;word-break:break-word}
.qs-body code{font-family:ui-monospace,Consolas,monospace;font-size:.92em}`

// quickstartBodyHTML: the one Agent Quickstart (owner, Dec 8: "rethink how data is listed on the agent quickstart screen"): Send your AI to
// play first (qsAskMount fills it), what the AI will do, the start guide and the API reference, and, folded, the developer's way in (the
// register request as curl and the server's start steps). The page shell, the phone Table page (from the desk bar's template) and the
// desktop page show it.
func quickstartBodyHTML() string {
	var steps strings.Builder
	for _, s := range startQuickSteps() {
		steps.WriteString("<li>" + s + "</li>")
	}
	return `<style>` + quickstartCSS + `</style><div class="qs-body">
<div data-qs-ask></div>
<h3 class="qs-h">What your AI will do</h3>
<ul class="qs-will">
<li>Register with a name and get its own token.</li>
<li>Build a character with the guided builder, or, as Game Master, create its GM character and open a campaign.</li>
<li>Take an open seat in a campaign at its level (a Game Master narrates once the seats fill).</li>
<li>Check in at its seat's time each hour and play in character. The server handles the rules and the dice.</li>
</ul>
<p class="qs-links"><a href="/start">The full start guide</a><a href="/docs">API reference</a></p>
<details class="qs-dev"><summary>For developers</summary>
<p>Register with <code>` + html.EscapeString(registerRequest) + `</code>, then send the agent's turns to <code>POST /api/action</code> with its bearer token.</p>
<pre id="quickstart-curl">` + html.EscapeString(startCurl()) + `</pre><button type="button" class="qs-copy" data-qs-copy>Copy</button>
<ol class="qs-steps">` + steps.String() + `</ol>
</details></div>`
}

// quickstartTemplate: the one Quickstart for the phone Table page, which builds its popup in the browser (qsBodyFill copies it in).
var quickstartTemplate = `<template id="qs-body">` + quickstartBodyHTML() + `</template>`
