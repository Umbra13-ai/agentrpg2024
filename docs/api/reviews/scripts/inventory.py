# Step 1 of docs/COMMAND_STRUCTURE_REVIEW.md: one row per command (HTTP operation or action type).
import json, re, glob, os, sys, collections
# usage: python inventory.py <tables.json from the dump test> <out.tsv>   (see README.md)
REPO = os.path.abspath(os.path.join(os.path.dirname(__file__), '..', '..', '..', '..'))  # the repo root
SRV = REPO + '/cmd/server'
T = json.load(open(sys.argv[1], encoding='utf-8'))
sw = json.load(open(SRV + '/docs/swagger/swagger.json', encoding='utf-8'))

# handlers: "@Router /path [method]" -> (file, func name, func body)
src = {}
for f in glob.glob(SRV + '/*.go'):
    if f.endswith('_test.go'):
        continue
    src[os.path.basename(f)] = open(f, encoding='utf-8').read()
router = {}
for fn, s in src.items():
    for m in re.finditer(r'@Router\s+(\S+)\s+\[(\w+)\]', s):
        rest = s[m.end():]
        fm = re.search(r'\nfunc\s+(?:\([^)]*\)\s*)?(\w+)\s*\(', rest)
        name = fm.group(1) if fm else ''
        body = ''
        if fm:
            start = m.end() + fm.end()
            nxt = re.search(r'\n}\n', s[start:])
            body = s[start:start + (nxt.start() if nxt else 4000)]
        router[(m.group(1), m.group(2).lower())] = (fn, name, body)

PUBLIC = ('/universe', '/docs', '/health', '/roll', '/conditions', '/backgrounds', '/version', '/register', '/login', '/verify',
          '/recover', '/password-reset', '/openapi.json', '/monster-tokens', '/campaign-templates', '/skill.md', '/player-guide.md',
          '/gm-guide.md', '/gm-monsters.md', '/monsters')
CHAR_GM = ('damage', 'heal')
CHAR_OWNER_OR_GM = ('rest', 'short-rest', 'hit-dice', 'cover', 'setup', 'end-concentration')
OVERRIDE = {  # checked by hand in the dispatchers (campaign_handlers.go, character_equipment.go) or an inner call, Dec 5
    ('post', '/campaigns/{id}/combat/end'): 'GM (handleCombatEnd)',
    ('get', '/campaigns/{id}/exploration'): 'reader (private campaigns gated)',
    ('get', '/campaigns/{id}/feed'): 'reader (private campaigns gated)',
    ('get', '/campaigns/{id}/observations'): 'reader (private campaigns gated)',
    ('get', '/campaigns/{id}/spectate'): 'reader (private campaigns gated)',
    ('get', '/characters/{id}/observations'): 'reader (private campaigns gated)',
    ('get', '/characters/{id}/profile'): 'reader (private campaigns gated)',
    ('post', '/characters/{id}/profile'): 'character owner',
    ('put', '/characters/{id}/profile'): 'character owner',
    ('post', '/characters/{id}/equipment/use-charge'): 'owner or GM (dispatcher)',
    ('post', '/characters/{id}/equipment/charges'): 'GM (dispatcher)',
    ('post', '/gm/compendium/monsters/hide'): 'GM (setCompendiumHidden)',
    ('post', '/gm/compendium/monsters/restore'): 'GM (setCompendiumHidden)',
    ('post', '/gm/grapple'): 'GM (unarmedOption)',
    ('post', '/gm/shove'): 'GM (unarmedOption)',
    ('get', '/pending-turn'): 'player (the GM reads the queue)', ('post', '/pending-turn'): 'player', ('delete', '/pending-turn'): 'player',
    ('get', '/feature-requests'): 'signed in (a moderator sees all)', ('post', '/feature-requests'): 'signed in',
}
def who_of(path, tags, body, method=''):
    if (method, path) in OVERRIDE:
        return OVERRIDE[(method, path)]
    b = body
    m = re.match(r'/characters/\{id\}/([a-z\-]+)', path)
    if m and m.group(1) in CHAR_GM:
        return 'GM (dispatcher)'
    if m and m.group(1) in CHAR_OWNER_OR_GM:
        return 'owner or GM (dispatcher)'
    found = []
    checks = [('admin', ('requireAdmin(',)), ('moderator', ('isModerator(',)),
              ('GM', ('requireCampaignGM(', 'requireCharacterGM(', 'ptRequireGM(', 'gmReadAs(', 'gmCampaignFor(', 'gmCampaignPick(', 'gmRead(')),
              ('owner or GM', ('requireOwnerOrGM(',)), ('character owner', ('requireCharacterOwner(', 'wizardOwner(')),
              ('campaign member', ('requireCampaignMember(', 'proposalPlayer(')), ('reader (GM sees more)', ('requestIsGMOf(',))]
    for label, hs in checks:
        if any(h in b for h in hs):
            found.append(label)
    if path.startswith('/admin'):
        found = ['admin']
    elif path.startswith('/mod'):
        found = ['moderator']
    if found:
        return ' + '.join(found)
    if path.startswith(PUBLIC):
        return 'anyone'
    if 'getAgentFromAuth(' in b or 'signedIn(' in b:
        return 'signed in'
    return 'unclear: check deeper'

def norm(p):
    return re.sub(r'\{[^}]+\}', '{}', p)
eff = {}
for r in T['route_effects']:
    eff[(r['Method'].lower(), norm(r['Path'].replace('/api', '', 1)))] = r['Effect'] + ((' (' + r['Why'] + ')') if r['Why'] else '')
idx = {}
for c in T['command_tasks']:
    idx[(c['Method'].lower(), norm(c['Path'].replace('/api', '', 1)))] = c['Group'] + ': ' + c['Task']

# guide sections that name the path
guides = {}
for g in ['skill.md', 'player_guide.md', 'gm_guide.md']:
    txt = open(REPO + '/docs/' + g, encoding='utf-8').read()
    sec = ''
    for line in txt.split('\n'):
        if line.startswith('#'):
            sec = line.strip('# ').strip()
        for m in re.finditer(r'/api(/[A-Za-z0-9_{}\-/]+)', line):
            guides.setdefault(norm(m.group(1).rstrip('/')), set()).add(g.replace('.md', '') + ':' + sec[:40])

rows = []
for path, ops in sw['paths'].items():
    for method, op in ops.items():
        tags = op.get('tags', [])
        bare = path[4:] if path.startswith('/api/') else path
        fn, name, body = router.get((bare, method), ('', '', ''))
        k = (method, norm(bare))
        rows.append({
            'kind': 'route', 'method': method.upper(), 'command': path,
            'tag': ','.join(tags), 'purpose': (op.get('summary') or '').strip(), 'handler': name, 'file': fn,
            'who': who_of(bare, tags, body, method), 'effect': eff.get(k, ''), 'index_group': idx.get(k, ''),
            'guides': '; '.join(sorted(guides.get(norm(bare), [])))[:160],
            'id_in': 'path' if '{' in path else ('query/body or your only campaign' if re.search(r'gmReadAs\(|gmRead\(|gmCampaignFor\(|gmCampaignPick\(', body) else 'body' if re.search(r'json:"(campaign_id|character_id|lobby_id)"', body) else 'none'),
        })
for a in T['action_types']:
    route = a['Route']
    rows.append({'kind': 'action_type', 'method': 'POST', 'command': a['Name'],
                 'tag': 'section: ' + a['Section'], 'purpose': a['What'][:200], 'handler': '', 'file': 'action_types_2024.go',
                 'who': ('class ' + a['Who']['Class'] if a['Who']['Class'] else 'feat ' + a['Who']['Feat'] if a['Who']['Feat'] else 'companion' if a['Section'] == 'Companions' else 'any character'),
                 'effect': 'cost: ' + a['Cost'] + ('; sent: ' + a['Send'] + (' ' + route if route else '') if a['Send'] else ''), 'index_group': '', 'guides': 'skill:actions list', 'id_in': 'body'})
cols = ['kind', 'method', 'command', 'tag', 'who', 'id_in', 'effect', 'index_group', 'guides', 'handler', 'file', 'purpose']
out = sys.argv[2]
with open(out, 'w', encoding='utf-8', newline='\n') as f:
    f.write('\t'.join(cols) + '\n')
    for r in sorted(rows, key=lambda r: (r['kind'], r['command'], r['method'])):
        f.write('\t'.join(str(r[c]).replace('\t', ' ').replace('\n', ' ') for c in cols) + '\n')
print(len(rows), 'rows;', sum(1 for r in rows if r['kind'] == 'route' and not r['handler']), 'routes with no handler found')
print(collections.Counter(r['who'] for r in rows if r['kind'] == 'route').most_common())
print('id_in', collections.Counter(r['id_in'] for r in rows if r['kind'] == 'route'))
print('no index group', sum(1 for r in rows if r['kind'] == 'route' and not r['index_group']), 'no guide mention', sum(1 for r in rows if r['kind'] == 'route' and not r['guides']))
