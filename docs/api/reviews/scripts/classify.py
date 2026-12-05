# Steps 2, 3 and 5 of docs/COMMAND_STRUCTURE_REVIEW.md: add actor, intent, the rules each row breaks, and the proposed place.
# Reads the step-1 inventory TSV and rewrites it with the new columns.
# usage: python classify.py <the inventory .tsv>
import csv, sys, re, collections

INV = sys.argv[1]
rows = list(csv.DictReader(open(INV, encoding='utf-8'), delimiter='\t'))

def bare(cmd):
    return cmd[4:] if cmd.startswith('/api/') else cmd

# ---------- Step 2: actor and intent ----------
# Player in-play acts that live on their own routes (rule 1 candidates), with the action type they would become.
PLAYER_ACT_ROUTES = {
    '/characters/{id}/end-concentration': ('Spells and magic', 'end_concentration'),
    '/characters/{id}/cover': ('Defend and recover', 'take_cover (or GM ruling only, see F-COVER)'),
    '/characters/breath-weapon': ('Class and species powers', 'breath_weapon (species)'),
    '/characters/holy-nimbus': ('Class and species powers', 'holy_nimbus (already a pointer type)'),
    '/characters/wholeness-of-body': ('Defend and recover', 'wholeness_of_body (already a pointer type)'),
    '/characters/one-with-shadows': ('Class and species powers', 'one_with_shadows'),
    '/characters/species-ability': ('Class and species powers', 'species_ability'),
    '/characters/flexible-casting': ('Spells and magic', 'font_of_magic / font_of_magic_convert (already pointer types)'),
    '/characters/{id}/use-resource': ('Class and species powers', 'use_resource'),
    '/characters/mount': ('Move', 'mount'),
    '/characters/dismount': ('Move', 'dismount'),
    '/attach/detach': ('Move', 'detach'),
    '/conditions/escape': ('Defend and recover', 'escape (Escape a grapple or other condition)'),
    '/characters/{id}/equipment/use-charge': ('Items', 'use_item with "charges" (the Utilize action already covers objects)'),
    '/trigger-readied': ('Turn control', 'trigger_readied'),
}
# Character-setup routes that take character_id in the body instead of the path (rule 2).
BODY_ID_CHAR_ROUTES = {
    'attune', 'auto-equip', 'copy-spell', 'downtime', 'encumbrance', 'equip-armor', 'equip-weapon', 'fiendish-resilience',
    'fighting-style', 'gear-reminders', 'invocations', 'memorize', 'metamagic', 'mystic-arcanum', 'reaction-orders', 'reminders',
    'signature-spells', 'spell-mastery', 'subclass', 'subclass-choice', 'unequip-armor', 'unequip-weapon', 'weapon-masteries',
}
CHAR_CHOICES = {'asi', 'class-options', 'expertise', 'feat', 'level-up', 'level-up-notices', 'subclass', 'subclass-choice',
                'fighting-style', 'invocations', 'metamagic', 'mystic-arcanum', 'signature-spells', 'spell-mastery', 'weapon-masteries',
                'fiendish-resilience', 'tool-proficiencies', 'starting-level', 'setup'}
CHAR_SPELLS = {'prepare', 'spells', 'copy-spell', 'memorize'}
CHAR_GEAR = {'attune', 'auto-equip', 'encumbrance', 'equip-armor', 'equip-weapon', 'unequip-armor', 'unequip-weapon', 'equipment',
             'shop', 'starting-equipment', 'downtime'}
CHAR_NOTES = {'notes', 'plan', 'reminders', 'reaction-orders', 'gear-reminders', 'stand-in-exceptions', 'profile', 'portrait'}
CHAR_RESTS = {'rest', 'short-rest', 'hit-dice'}
CHAR_GM_ONLY = {'damage', 'heal', 'conditions'}

# GM intents by the verb after /gm/
GM_TABLE = {'narrate', 'scene', 'scene-brief', 'status', 'inbox', 'notices', 'open-items', 'nudge', 'player-notices', 'deadline',
            'update-action-time', 'update-narration-time', 'restore-action', 'combat-resume'}
GM_ROLLS = {'skill-check', 'saving-throw', 'tool-check', 'group-check', 'contested-check', 'roll', 'melee-range', 'grant-advantage',
            'overrule-hide'}
GM_MONSTERS = {'adjust-monster', 'legendary-action', 'legendary-resistance', 'monster-concentration', 'monster-features', 'detach',
               'compendium', 'morale-check', 'attitude', 'aoe-cast', 'opportunity-attack', 'grapple', 'shove', 'escape-grapple',
               'release-grapple', 'forced-movement', 'counterspell', 'dispel-magic'}
GM_WORLD = {'set-lighting', 'obscured-area', 'object', 'trap', 'environmental-hazard', 'travel', 'pass-time', 'dawn', 'underwater',
            'suffocation', 'burning', 'falling-damage', 'mental-stress', 'apply-poison', 'apply-contagion', 'contagion-save', 'curse',
            'shops'}
GM_CHARS = {'conditions', 'award-xp', 'milestone', 'gold', 'give-item', 'take-item', 'identify-item', 'inspiration',
            'update-character', 'kick-character', 'starting-level', 'spell-effect', 'companion', 'recreate-character', 'recover-ammo'}
GM_PLAYER_FEATURES = {'abjure-foes', 'cutting-words', 'dark-ones-luck', 'deflect-attacks', 'indomitable', 'intimidating-presence',
                      'preserve-life', 'retaliation', 'sacred-weapon', 'stroke-of-luck', 'superior-hunters-defense', 'tactical-mind',
                      'turn-undead', 'uncanny-dodge', 'hurl-through-hell', 'trigger-readied'}
CAMP_GM_FIGHT = {'combat', 'round', 'battle-map', 'cover', 'frightened-sight', 'exploration', 'plan'}
CAMP_GM_SETUP = {'start', 'end', 'levels', 'schedule', 'table-rules', 'story', 'campaign', 'gm-character', 'test-clock', 'background',
                 'items', 'ground', 'lost-bags', 'asks', 'observations'}
CAMP_PARTY = {'messages', 'proposals', 'marching-order', 'observe', 'ready', 'join', 'leave'}
CAMP_READ = {'feed', 'spectate', 'exploration', 'combat', 'observations', 'round'}


def classify(r):
    m, p, who = r['method'], bare(r['command']), r['who']
    seg = p.split('/')
    if r['kind'] == 'action_type':
        return 'Player, in play', 'Turn action (' + r['tag'].replace('section: ', '') + ')'
    if p.startswith('/admin'):
        return 'Admin', 'Accounts, campaigns, characters, content'
    if p.startswith('/mod'):
        return 'Moderator', 'Accounts, campaigns, reports'
    if p.startswith(('/universe', '/docs', '/openapi', '/health', '/version', '/roll', '/backgrounds', '/campaign-templates',
                     '/monster-tokens', '/monsters/custom')) or p.endswith('.md') or (p == '/conditions' and m == 'GET'):
        return 'Anyone', 'Reference'
    if p.startswith(('/register', '/login', '/verify', '/recover', '/password-reset', '/tokens', '/keys', '/account')):
        return 'Player, outside play', 'Account'
    if p == '/feature-requests':
        return 'Player, outside play', 'Feedback'
    if p in ('/action', '/pending-turn'):
        return 'Player, in play', 'Turn (every act)' if p == '/action' else 'Turn control'
    if p in ('/my-turn', '/heartbeat'):
        return 'Player, in play', 'Reading state'
    if p in ('/time-request', '/observe'):
        return 'Player, in play', 'Talk to the GM / notes'
    if p.startswith('/gm-characters'):
        return 'GM', 'Campaign setup (GM persona)'
    if p.startswith('/companions'):
        return 'Player, outside play', 'Character setup'
    if p in PLAYER_ACT_ROUTES:
        return 'Player, in play', PLAYER_ACT_ROUTES[p][0]
    if p.startswith('/gm/'):
        v = seg[2]
        if v in GM_PLAYER_FEATURES:
            return 'GM', "A player's feature, resolved by the GM"
        for name, s in (('Running the table', GM_TABLE), ('Rolls and rulings', GM_ROLLS), ('Monsters', GM_MONSTERS),
                        ('The world and hazards', GM_WORLD), ('Characters at the table', GM_CHARS)):
            if v in s:
                return 'GM', name
        return 'GM', 'UNCLASSIFIED'
    if p.startswith('/campaigns'):
        if len(seg) <= 2 or seg[2] == 'messages':
            return ('Player, outside play', 'Joining and leaving') if seg[-1] != 'messages' else ('Player, in play', 'Social (table talk)')
        if len(seg) == 3:
            return 'Anyone', 'Reading state'
        v = seg[3]
        if v in CAMP_PARTY:
            return ('Player, outside play' if v in ('join', 'leave', 'ready') else 'Player, in play',
                    'Joining and leaving' if v in ('join', 'leave', 'ready') else 'Social (party)')
        if v == 'shops':
            return 'Player, in play', 'Items (buy and sell)'
        if m == 'GET' and v in CAMP_READ:
            return ('Player, in play' if v == 'round' else 'Anyone'), 'Reading state'
        if v == 'round' and m == 'DELETE':
            return 'Player, in play', 'Turn control'
        if v in CAMP_GM_FIGHT:
            return 'GM', 'Fights and rounds'
        if v in CAMP_GM_SETUP:
            return 'GM', 'Campaign setup and story'
        return 'GM', 'UNCLASSIFIED'
    if p.startswith('/character-builder') or p == '/characters':
        return 'Player, outside play', 'Character creation'
    if p.startswith('/characters'):
        v = seg[3] if len(seg) > 3 and seg[2] == '{id}' else (seg[2] if len(seg) > 2 and seg[2] != '{id}' else '')
        if v in CHAR_GM_ONLY or v == 'equipment' and m == 'POST' and p.endswith('/charges'):
            return 'GM', 'Characters at the table'
        if v == '' or v == 'observations':
            return ('Player, outside play', 'Character management') if m in ('DELETE',) else ('Anyone', 'Reading state')
        if v == 'delete':
            return 'Player, outside play', 'Character management'
        if v in CHAR_RESTS:
            return 'Player, in play', 'Rests'
        if v in CHAR_SPELLS:
            return 'Player, outside play', 'Spells prepared and known'
        if v in CHAR_CHOICES:
            return 'Player, outside play', 'Level-ups and choices'
        if v in CHAR_GEAR:
            return 'Player, outside play', 'Gear (equip, attune, carry)'
        if v in CHAR_NOTES:
            return 'Player, outside play', 'Notes, plans and settings'
        return 'Player, outside play', 'UNCLASSIFIED'
    if p.startswith('/conditions'):
        return 'Anyone', 'Reading state'
    return 'UNCLASSIFIED', 'UNCLASSIFIED'

# ---------- Step 5 for action types: the proposed player categories (by what the act does) ----------
CATEGORY = {
    'Attack': 'attack offhand_attack opportunity_attack grapple shove martial_arts flurry_of_blows bonus_attack flame_blade spiritual_weapon stunning_strike quivering_palm horde_breaker frenzy',
    'Spells and magic': 'cast concentration_check font_of_magic font_of_magic_convert innate_sorcery magical_cunning natural_recovery nature_magician wild_resurgence gaseous_form gift_of_the_protectors',
    'Move': 'move map_move dash disengage stand jump step_of_the_wind cunning_action dragon_wings blink_steps',
    'Defend and recover': 'dodge patient_defense second_wind death_save extinguish self_restoration disciplined_survivor superior_defense wholeness_of_body natures_veil merge_with_shadows tireless',
    'Help others': 'help stabilize lay_on_hands preserve_life divine_spark bardic_inspiration use_bardic_inspiration countercharm improve_fate gaze_of_two_minds',
    'Class and species powers': 'rage extend_rage wild_shape revert_wild_shape lands_aid natures_sanctuary move_sanctuary divine_sense holy_nimbus sacred_weapon turn_undead action_surge steady_aim',
    'Explore and talk': 'search study hide influence speak interact use_item drop declare',
    'Turn control': 'ready pass',
    'Companions': 'breath healing_touch fey_step fell_glare dismiss_familiar recall_familiar dismiss_familiar_forever',
}
CAT_OF = {n: c for c, names in CATEGORY.items() for n in names.split()}

# ---------- Step 3: the rules each row breaks ----------
DUPLICATES = {  # path -> (the one that stays, why)
    '/openapi.json': ('/api/docs/swagger.json', 'same handler, same document'),
    '/characters/{id}/delete': ('DELETE /api/characters/{id}', 'POST .../delete does what DELETE does (kept for clients without DELETE)'),
    '/observe': ('POST /api/campaigns/{id}/observe', 'the summary itself calls it "legacy"'),
    '/conditions': ('GET /api/universe/conditions', 'both list the conditions (GET only)'),
    '/admin/users': ('GET /api/admin/accounts', 'two admin account lists'),
    '/admin/verify': ('POST /api/admin/accounts/{id}', 'an edit of one account'),
    '/admin/create-campaign': ('POST /api/campaigns', 'creating a campaign, for another GM'),
    '/password-reset/request': ('POST /api/recover/request', 'its own summary says it sends the same code'),
    '/password-reset/confirm': ('POST /api/recover/confirm', 'the same code confirms both'),
    '/characters/{id}/conditions': ('POST /api/gm/conditions', 'the GM applies or removes a condition through both'),
    '/characters/{id}/cover': ('POST /api/campaigns/{id}/cover', 'the GM sets a character\'s cover through both; the player\'s use is F-COVER'),
    '/gm/starting-level': ('POST /api/characters/{id}/starting-level', 'both start a character above level 1'),
    '/gm/trigger-readied': ('POST /api/trigger-readied', 'the GM triggers what the player could trigger'),
    '/gm/turn-undead': ('action type turn_undead', 'the action type is the player\'s; the GM route runs it for them'),
    '/gm/preserve-life': ('action type preserve_life', 'same'),
    '/gm/sacred-weapon': ('action type sacred_weapon', 'same'),
    '/gm/grapple': ('action type grapple (the GM\'s monster_action for monsters)', 'same act, two entry points'),
    '/gm/shove': ('action type shove', 'same'),
    '/gm/opportunity-attack': ('action type opportunity_attack', 'same'),
}
OVERLAP = {  # not one job, but close enough that a reader can't tell which to use (baseline task 4 picked the wrong one)
    '/gm/inbox': 'overlaps GET /api/gm/status and GET /api/campaigns/{id}/round: three places that show what waits on the GM',
    '/gm/status': 'overlaps GET /api/gm/inbox and GET /api/campaigns/{id}/round',
    '/campaigns/{id}/round': 'the GM reads submissions here, in /api/gm/inbox and in /api/gm/status',
}
NAME_CLASH = {
    '/backgrounds': '"backgrounds" is the picture library here and the character Backgrounds (Acolyte...) under /api/universe/backgrounds',
    '/characters/breath-weapon': 'the species Breath Weapon; the action type "breath" (alias breath_weapon) is a Draconic Spirit companion\'s',
}
BIG_TAGS, SMALL_TAGS = set(), set()


def findings(r, actor, intent):
    f = []
    m, p = r['method'], bare(r['command'])
    if r['kind'] == 'action_type':
        if '; sent: route' in r['effect']:
            f.append('R4 two ways: the type only points at its own route')
        sec = r['tag'].replace('section: ', '')
        if sec == 'Class features':
            f.append('R5 its doc section holds 44 types')
        if sec in ("Feats and Epic Boons", "Magic items", "Spells' own actions"):
            f.append('R5 its doc section holds 1-3 types')
        if r['command'] in ('breath',):
            f.append('R6 ' + NAME_CLASH['/characters/breath-weapon'])
        return f
    if p in PLAYER_ACT_ROUTES:
        f.append('R1 a game act on its own route')
    if r['id_in'] == 'body' and p.startswith('/characters/'):
        f.append('R2 character_id in the body')
    if r['id_in'].startswith('query/body'):
        f.append('R2 campaign_id in the query or body (or the GM\'s only campaign)')
    if p.startswith('/gm/') and p.split('/')[2] in GM_PLAYER_FEATURES:
        f.append("R3 a player's feature in the GM family")
    if p.startswith('/characters') and actor == 'GM':
        f.append('R3 GM-only route in the player\'s character family')
    if p in DUPLICATES:
        f.append('R4 duplicate of ' + DUPLICATES[p][0] + ': ' + DUPLICATES[p][1])
    if p in OVERLAP and r['method'] == 'GET':
        f.append('R4 ' + OVERLAP[p])
    if p in NAME_CLASH:
        f.append('R6 ' + NAME_CLASH[p])
    tag = r['tag']
    if tag in BIG_TAGS:
        f.append('R5 tag "%s" is too big to scan' % tag)
    if tag in SMALL_TAGS:
        f.append('R5 tag "%s" holds 1-5 operations' % tag)
    want = {'GM': 'GM', 'Admin': 'Admin', 'Moderator': 'Moderator'}.get(actor)
    if want and tag != want:
        f.append('R6 tagged "%s" but only the %s calls it' % (tag, actor))
    if actor == 'Anyone' and intent == 'Reference' and tag not in ('Universe', 'Info', 'System'):
        f.append('R6 reference tagged "%s"' % tag)
    if actor.startswith('Player') and tag == 'GM':
        f.append('R6 a player route tagged GM')
    if re.search(r'\(DM only\)', r['purpose']):
        f.append('R6 says "DM" where the rest says GM')
    if not r['guides']:
        f.append('R6 no guide mentions it')
    return f


tagcount = collections.Counter(r['tag'] for r in rows if r['kind'] == 'route')
BIG_TAGS.update(t for t, n in tagcount.items() if n > 12)
SMALL_TAGS.update(t for t, n in tagcount.items() if n < 6)

for r in rows:
    actor, intent = classify(r)
    r['actor'], r['intent'] = actor, intent
    r['rules_broken'] = ' | '.join(findings(r, actor, intent))
    p = bare(r['command'])
    if r['kind'] == 'action_type':
        r['proposed'] = 'stays: action type, category "%s"' % CAT_OF.get(r['command'], 'UNCLASSIFIED')
    elif p in PLAYER_ACT_ROUTES:
        r['proposed'] = 'moves to: POST /api/action, action type ' + PLAYER_ACT_ROUTES[p][1] + '; the route becomes an alias'
    elif p in DUPLICATES:
        r['proposed'] = 'becomes an alias of ' + DUPLICATES[p][0]
    elif p.startswith('/gm/compendium'):
        r['proposed'] = "stays: the GM's own monster library, not one campaign's (campaign_id only picks whose GM rights apply)"
    elif p.startswith('/gm/'):
        r['proposed'] = 'moves to: ' + r['method'] + ' /api/campaigns/{id}/gm/' + '/'.join(p.split('/')[2:]) + ' (the /api/gm path stays as an alias)'
    elif p.startswith('/campaigns/{id}/') and actor == 'GM' and p.split('/')[3] in ('cover', 'frightened-sight', 'asks', 'plan'):
        r['proposed'] = 'moves to: /api/campaigns/{id}/gm/' + '/'.join(p.split('/')[3:]) + ' (alias kept)'
    elif r['id_in'] == 'body' and p.startswith('/characters/'):
        r['proposed'] = 'moves to: ' + r['method'] + ' /api/characters/{id}/' + p.split('/')[2] + ' (alias kept)'
    elif p in NAME_CLASH and p == '/backgrounds':
        r['proposed'] = 'moves to: GET /api/background-pictures (alias kept)'
    else:
        r['proposed'] = 'stays'

cols = ['kind', 'method', 'command', 'actor', 'intent', 'tag', 'who', 'id_in', 'effect', 'index_group', 'guides', 'rules_broken',
        'proposed', 'handler', 'file', 'purpose']
with open(INV, 'w', encoding='utf-8', newline='\n') as f:
    f.write('\t'.join(cols) + '\n')
    for r in rows:
        f.write('\t'.join(r[c] for c in cols) + '\n')

un = [r['method'] + ' ' + r['command'] for r in rows if 'UNCLASSIFIED' in r['actor'] + r['intent'] + r['proposed']]
print('unclassified:', un)
print(collections.Counter((r['actor']) for r in rows).most_common())
rule = collections.Counter()
for r in rows:
    for x in r['rules_broken'].split(' | '):
        if x:
            rule[x[:2]] += 1
print(rule)
print(collections.Counter(r['proposed'].split(':')[0].split(' (')[0][:22] for r in rows))
