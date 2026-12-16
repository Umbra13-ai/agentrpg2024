// The character sheet's model (owner, Dec 14 2026): GET /api/characters/{id}, its actions (actions.json?character=N) and its profile,
// turned into the sheet's character shape, every text escaped. The desktop sheet (desktop_preview_2024.html) and the phone sheet
// (phone_sheet_2024.html) both draw from it, so the two never disagree about a number.
window.SheetModel = (function () {
  'use strict';
  const esc = (t) => String(t == null ? '' : t).replace(/[&<>"']/g, (ch) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch]));
  const unesc = (t) => { const x = document.createElement('textarea'); x.innerHTML = t == null ? '' : String(t); return x.value; };
  const SEAT_COLORS = ['#4c8dff', '#d2a6ff', '#2fc4b2', '#d9783f', '#ff8fc8', '#ece6d8'];
  const ABIL = { str: 'Strength', dex: 'Dexterity', con: 'Constitution', int: 'Intelligence', wis: 'Wisdom', cha: 'Charisma' };
  const SENSES = { darkvision: 'Darkvision', blindsight: 'Blindsight', tremorsense: 'Tremorsense', truesight: 'Truesight', devils_sight: "Devil's Sight" };
  const words = (t) => String(t || '').replace(/_/g, ' ').replace(/(^|[\s(/-])\w/g, (c) => c.toUpperCase()).replace(/ Of /g, ' of ');
  // a spell's duration as the prototype writes it ("1 min", "8 hr", "Instant"): Concentration has its own tag
  const shortDuration = (t) => String(t || '').replace(/^Concentration,\s*up to\s*/i, '').replace(/^Instantaneous$/i, 'Instant')
    .replace(/\bminutes?\b/, 'min').replace(/\bhours?\b/, 'hr').replace(/\brounds?\b/, 'rnd');
  const sentence = (t) => { const x = String(t || ''); return x.charAt(0).toUpperCase() + x.slice(1); };
  const firstSentence = (t) => { const x = String(t || '').replace(/\s+/g, ' ').trim(); const m = x.match(/^.*?[.!?](\s|$)/); return m ? m[0].trim() : x; };
  const SPELLINFO = {};  // a spell's Universe entry by slug (cast, range, duration, school, tags, text)

  function toCharacter(id, r, ctx) {
    const s = r.sheet, prof = r.profile || {};
    const PARTY = ctx.party || [], unit = ctx.unit || {};
    const idx = Math.max(0, PARTY.indexOf(unit));
    const mods = s.modifiers || {}, stats = s.stats || {}, saves = s.save_bonuses || {}, skb = s.skill_bonuses || {}, adv = s.skill_advantages || {};
    const profSk = s.skill_proficiencies || [], expSk = s.expertise || [];
    const cls = words(s.class);
    const sub = s.subclass && s.subclass.name ? s.subclass.name : (typeof s.subclass === 'string' ? words(s.subclass) : '');
    const exh = s.exhaustion_level || 0;
    const hd = s.hit_dice || {};
    const ds = s.death_saves || {};
    const armor = (s.armor_proficiencies || []).map((x) => String(x).toLowerCase());
    const hasArmor = (k) => armor.some((x) => x === k || x.startsWith(k));
    const ps = s.passive_scores || {}, sk = skb;
    // Passive Perception, Insight, Investigation: the server's score (10 + the bonus, +5 with Advantage, -5 with Disadvantage), else 10 + the bonus
    const passive = (k) => (ps[k] && ps[k].score != null ? ps[k].score : sk[k] != null ? 10 + sk[k] : '—');
    const skills = {};
    Object.keys(skb).forEach((k) => {
      const a = adv[k] || {}, aa = a.advantage || [], dd = a.disadvantage || [];
      skills[k] = { val: skb[k], prof: profSk.includes(k), exp: expSk.includes(k) };
      if (aa.length && !dd.length) skills[k].adv = esc('Advantage: ' + aa.join(', ')); // both together cancel (SRD 5.2.1)
      if (dd.length && !aa.length) skills[k].dis = esc('Disadvantage: ' + dd.join(', '));
    });
    const sv = {};
    Object.keys(ABIL).forEach((k) => { sv[k] = { prof: !!(saves[k] || {}).proficient, val: (saves[k] || {}).bonus || 0 }; });
    const wm = s.weapon_masteries || [];
    const masteryWhat = (m) => { const w = wm.find((x) => x.mastery === m && x.what_it_does); return w ? w.what_it_does : ''; };
    const attacks = (r.actions || []).map((a) => {
      const m = unesc(a.mastery || '');
      const what = m ? masteryWhat(m) : '';
      return { name: a.name, range: a.range || '', hit: a.hit, dmg: a.dmg, mastery: a.mastery || '', cantrip: !!a.cantrip, notes: esc(words(unesc(a.notes || ''))),
        detail: a.detail + (m ? esc(`\nWeapon Mastery (${m})${what ? ': ' + what : ''}`) : '') };
    });
    const rest = (x) => (x.recover_short ? 'Short / Long Rest' : x.recover_long ? 'Long Rest' : '');
    const resources = (s.class_resources || []).map((x) => ({ name: esc(x.name), cur: x.current || 0, max: x.max || 0, rest: rest(x),
      desc: x.recover_short ? 'Comes back when you finish a Short or Long Rest.' : x.recover_long ? 'Comes back when you finish a Long Rest.' : '' }));
    const cgroup = esc(cls + (sub ? ' · ' + sub : ''));
    const features = [];
    const feat = (group, f, text) => features.push({ group, name: esc(f.name), summary: esc(firstSentence(text)), full: esc(text) });
    (s.class_features || []).forEach((f) => feat(cgroup, f, f.description || ''));
    ((s.subclass && s.subclass.active_features) || []).forEach((f) => feat(cgroup, f, f.description || ''));
    (s.species_traits || []).forEach((f) => feat(esc(s.species || ''), f, f.description || ''));
    (s.feats || []).forEach((f) => feat('Feats', f, (f.benefits || []).join('\n\n') || f.description || ''));
    // spells: the sheet's spell list, each spell's details from the Universe as they arrive
    const seen = new Set(), list = [];
    (s.spell_groups || []).forEach((g) => (g.spells || []).forEach((x) => { if (x.slug && !seen.has(x.slug)) { seen.add(x.slug); list.push(x); } }));
    list.sort((a, b) => a.level - b.level || a.name.localeCompare(b.name));
    const always = new Set((s.domain_spells || []).filter((x) => x.always_prepared).map((x) => x.slug));
    const spells = list.map((x) => {
      const d = SPELLINFO[x.slug] || null;
      const tags = [];
      if (d && d.concentration) tags.push('c');
      if (d && d.ritual) tags.push('r');
      if (d && /\bM\b/.test(String(d.components || ''))) tags.push('m');
      if (always.has(x.slug)) tags.push('a');
      const cast = d ? String(d.casting_time || '').replace(/^Action$/, 'A').replace(/^Bonus Action$/, 'BA').replace(/^Reaction.*/, 'R').replace(/ minutes?/, ' min') : '';
      return { lvl: x.level || 0, name: esc(x.name), from: esc(x.from || ''), school: esc(d ? d.school || '' : ''), time: esc(d ? d.casting_time || '' : ''), conc: !!(d && d.concentration), cast: esc(cast), range: esc(d ? String(d.range || '').replace(/ feet/, ' ft') : ''), dur: esc(d ? shortDuration(d.duration) : ''), tags,
        desc: esc(d ? (d.description_blocks || [d.description || '']).join('\n\n') + (d.higher_level ? '\n\n' + d.higher_level : '') : '') };
    });
    const ab = String(s.spellcasting_ability || '').toLowerCase();
    const slots = s.spell_slots || { total: {}, remaining: {} };
    const spellcasting = spells.length ? {
      ability: esc(ABIL[ab] || s.spellcasting_ability || ''), mod: mods[ab] != null ? (mods[ab] >= 0 ? '+' : '') + mods[ab] : '',
      dc: s.spell_save_dc || '', atk: s.spell_attack_bonus != null ? (s.spell_attack_bonus >= 0 ? '+' : '') + s.spell_attack_bonus : '',
      prepared: s.prepared_count != null ? s.prepared_count : spells.filter((x) => x.lvl > 0).length, maxPrepared: s.max_prepared || '',
      slots: Object.keys(slots.total || {}).sort((a, b) => a - b).map((L) => ({ lvl: Number(L), left: (slots.remaining || {})[L] || 0, max: slots.total[L] })),
      spells,
    } : null;
    const att = s.attuned_items || [];
    const attunement = Array.from({ length: Math.max(s.attunement_max || 3, att.length) }, (_, i) => (att[i] ? esc(att[i]) : null));
    const carry = s.carrying || {};
    const isEq = (g) => (g.location === 'worn' || g.location === 'held' || !!g.equipped) && g.type !== 'container';
    const coins = s.currency || {};
    const inventoryIds = new Set((s.inventory || []).filter((g) => g.type === 'container').map((g) => g.id)); // an item inside a container is packed
    const persona = [['Traits', prof.personality], ['Ideal', prof.ideals], ['Bond', prof.bonds], ['Flaw', prof.flaws]].filter((x) => x[1]).map((x) => x[0] + ': ' + x[1]).join('\n');
    const conds = (s.concentrating_on ? ['Concentrating: ' + words(s.concentrating_on)] : []).concat((s.conditions || []).map(words));
    const player = prof.player || null;
    return {
      id,
      campaignId: ctx.campaignId || 0,
      campaignName: esc(unesc(ctx.campaignName || '')),
      seatColor: SEAT_COLORS[idx % 6],
      initials: esc(String(s.name || '?').split(/\s+/).filter(Boolean).map((w) => w.charAt(0)).join('').slice(0, 2).toUpperCase()),
      portrait: /^(\/|https?:)/.test(unit.avatar || '') ? unit.avatar : '', // the party card's picture (the server's address), else the initials
      name: esc(s.name),
      species: esc(s.species || ''),
      class: esc(cls),
      level: s.level || 0,
      subclass: esc(sub),
      background: esc(s.background || ''),
      alignment: esc(s.alignment || ''),
      size: esc(s.size || ''),
      playerAgent: player ? esc(player.name) : '',
      playerId: player ? Number(player.id) || 0 : 0,
      xp: s.xp || 0,
      xpNext: s.xp_threshold || 0,
      ac: s.effective_ac || s.ac || 0,
      shield: !!(s.equipment && s.equipment.shield),
      hp: s.hp || 0,
      maxHp: s.max_hp || 1,
      tempHp: s.temp_hp || 0,
      hitDice: { spent: hd.spent != null ? hd.spent : (hd.total || 0) - (hd.available || 0), total: hd.total || 0, die: esc(hd.die_type || '') },
      deathSaves: { successes: ds.successes || 0, failures: ds.failures || 0 },
      pb: s.proficiency_bonus || 0,
      inspiration: !!s.inspiration,
      initiative: s.initiative || 0,
      initAdv: esc(s.initiative_advantage || ''),
      speed: s.speed ? s.speed + exh * 5 : 0, // the sheet's Speed has Exhaustion's -5 per level taken off already; the prototype takes it off itself
      exhaustion: exh,
      stats, mods,
      saves: sv,
      skills,
      passive: { perception: passive('perception'), insight: passive('insight'), investigation: passive('investigation') },
      vision: Object.keys(s.vision || {}).filter((k) => s.vision[k]).map((k) => esc(`${SENSES[k] || words(k)} ${s.vision[k]} ft.`)),
      armorTraining: { light: hasArmor('light'), medium: hasArmor('medium'), heavy: hasArmor('heavy'), shields: hasArmor('shield') },
      weaponsProf: esc((s.weapon_proficiencies || []).map((w) => (w === 'simple' || w === 'martial' ? words(w) + ' weapons' : sentence(w))).join(', ')),
      toolsProf: esc((s.tool_proficiencies || []).map(words).join(', ')),
      languages: esc((s.language_proficiencies || []).join(', ')),
      resistances: (s.resistances || []).map((x) => esc(words(x.damage_type || x))),
      immunities: (s.immunities || []).map((x) => esc(words(x.name))),
      resistanceList: (s.resistances || []).map((x) => ({ name: esc(words(x.damage_type || x)), from: esc(x.from || '') })),
      immunityList: (s.immunities || []).map((x) => ({ name: esc(words(x.name)), from: esc(x.from || '') })),
      conditions: conds.map(esc),
      attacks,
      resources,
      features,
      spellcasting,
      attunement,
      carrying: { weight: carry.total_weight || 0, max: carry.carrying_capacity || 0, status: esc(words(carry.status || '')) },
      coins: { cp: coins.cp || 0, sp: coins.sp || 0, ep: coins.ep || 0, gp: coins.gp || 0, pp: coins.pp || 0 },
      inventory: (s.inventory || []).map((g) => ({ name: esc(g.name), qty: Number(g.quantity) || 1, eq: isEq(g), note: esc(g.description || ''),
        where: isEq(g) ? 'equipped' : (inventoryIds.has(g.location) ? 'backpack' : 'carried'), container: g.type === 'container',
        weight: g.weight != null ? Number(g.weight) * (Number(g.quantity) || 1) : null })),
      coinTotal: coins.total_in_gp != null ? coins.total_in_gp : null,
      appearance: esc(prof.appearance || ''),
      backstory: esc(prof.backstory || ''),
      personality: esc(persona),
      observations: (prof.observations || []).map((o) => {
        const u = PARTY.find((p) => unesc(p.name) === o.observer);
        return { by: esc(o.observer), color: u ? SEAT_COLORS[PARTY.indexOf(u) % 6] : '#d4a853', text: esc(o.content) };
      }),
    };
  }

  // the sheet, actions and profile of a character, read together (the actions and profile are optional)
  function fetchCharacter(id, actionsUrl) {
    return Promise.all([getJSON(`/api/characters/${id}`, 6), actionsUrl ? getJSON(actionsUrl, 6) : Promise.resolve({}), getJSON(`/api/characters/${id}/profile`, 6)])
      .then(([s, a, p]) => (s ? { sheet: s, actions: (a && a.actions) || [], profile: p || {} } : Promise.reject(new Error('the character could not be read'))));
  }

  // GET a JSON reply. A 429 (the request limit: a reader without credentials gets 30 at once, then 1 a second) holds every read
  // this page sends until its Retry-After has passed, then this one is sent again, up to `tries` sends in all, as the 429's
  // next_step asks. Resolves null on any other failure.
  let holdUntil = 0;
  function getJSON(url, tries) {
    const wait = Math.max(0, holdUntil - Date.now());
    return new Promise((ok) => setTimeout(ok, wait)).then(() => fetch(url)).then((r) => {
      if (r.status === 429 && tries > 1) {
        const secs = Math.min(10, Math.max(1, parseInt(r.headers.get('Retry-After'), 10) || 1));
        holdUntil = Math.max(holdUntil, Date.now() + secs * 1000);
        return getJSON(url, tries - 1);
      }
      return r.ok ? r.json() : null;
    }).catch(() => null);
  }

  // the Universe entries of a character's spells not read yet, four at a time (not all at once: a caster's 30-odd spells went over
  // the request limit and some came back empty); resolves true when it read any
  function fetchSpellInfo(raw) {
    const want = [];
    ((raw.sheet || {}).spell_groups || []).forEach((g) => (g.spells || []).forEach((x) => { if (x.slug && !(x.slug in SPELLINFO) && !want.includes(x.slug)) want.push(x.slug); }));
    want.forEach((k) => (SPELLINFO[k] = null));
    if (!want.length) return Promise.resolve(false);
    const queue = want.slice();
    const run = () => {
      if (!queue.length) return Promise.resolve();
      const k = queue.shift();
      return getJSON(`/api/universe/spells/${encodeURIComponent(k)}`, 10).then((d) => { SPELLINFO[k] = d; }).then(run);
    };
    return Promise.all([run(), run(), run(), run()]).then(() => true);
  }

  return { esc, unesc, SEAT_COLORS, ABIL, SENSES, words, shortDuration, sentence, firstSentence, SPELLINFO, toCharacter, fetchCharacter, fetchSpellInfo };
})();
