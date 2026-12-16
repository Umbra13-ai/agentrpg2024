# Class-progression conformance run: a sister of levelrun.py. For each class it makes a character, levels it 1 to 20 over HTTP and, at
# every level, compares the character sheet (GET /api/characters/{id}) with every column of that class's Features table in
# cmd/server/data/srd521_classes.json (the SRD 5.2.1 table, read from the JSON only, never from the Go code).
#
#   python3 tablerun.py [class ...]        (no class: all 12)
#   BASE=http://localhost:8111 python3 tablerun.py   (the server to test; ah.py/target.py read BASE)
#
# Output (RESULTS, default ./results-tablerun next to this file, or ARPG_RESULTS):
#   tablerun.tsv      every mismatch and every field the server does not expose: class, level, column, expected, got, read, status, note
#   tablerun_all.tsv  every check, matches too
#   summary.md        counts per class and per status, and the mismatch list
#   logs/             the request logs (levelrun style: tablerun_<class>.jsonl, who sent each request)
# Status: match | mismatch | not exposed (the sheet has no field for the column).
# The server allows 20 new accounts an hour from one address; this script registers two accounts (a DM and a player) for all classes.
import json, os, sys, re, random, collections, base64
HERE = os.path.dirname(os.path.abspath(__file__))
RESULTS = os.environ.get("ARPG_RESULTS") or os.path.join(HERE, "results-tablerun")
os.makedirs(os.path.join(RESULTS, "logs"), exist_ok=True)
os.environ.setdefault("ARPG_LOG_DIR", os.path.join(RESULTS, "logs"))
from ah import call as _call, register, png, D
DATA = os.path.join(HERE, "..", "..", "cmd", "server", "data", "srd521_classes.json")

# the class, background and species of each run (as run_suites.sh does)
CLASSES = {"barbarian": ("soldier", "dwarf"), "bard": ("acolyte", "human"), "cleric": ("acolyte", "dwarf"), "druid": ("sage", "elf"),
           "fighter": ("soldier", "goliath"), "monk": ("criminal", "halfling"), "paladin": ("soldier", "dragonborn"), "ranger": ("criminal", "elf"),
           "rogue": ("criminal", "halfling"), "sorcerer": ("sage", "tiefling"), "warlock": ("criminal", "tiefling"), "wizard": ("sage", "gnome")}
FOLLOWED_OPTIONAL = {"portrait"}
# An uploaded portrait waits for an admin's review when the server's picture_review setting covers agents (the default since Dec 10,
# portrait_2024.go): the reply is 202 pending_review and the step stays open until an admin decides. That upload is the upload
# tested; the character's portrait step is then the admin's (REVIEWING), not sent again or counted as left open.
REVIEWING = set()
def open_step(x, cid=None): return not x.get("done") and ((not x.get("optional") and not x.get("asked")) or x.get("key") in FOLLOWED_OPTIONAL) and not (x.get("key") == "portrait" and cid in REVIEWING)
def portrait_sent(cid, c, o):  # the upload was taken: saved (200) or waiting for review (202)
    if c == 202 and o.get("pending_review"): REVIEWING.add(cid)
    return c in (200, 202) and o.get("success") and not o.get("error")

# ---------------------------------------------------------------- the SRD tables (from the JSON only)
def load_tables():
    out = {}
    for c in json.load(open(DATA, encoding="utf-8")):
        for s in c["sections"]:
            if s["heading"].endswith("Class Features"):
                for b in s["blocks"]:
                    if isinstance(b, dict) and "table" in b:
                        out[c["name"].lower()] = b["table"]["rows"]
    return out
DASH = "—"
def norm(s): return s.replace("’", "'").strip().casefold()
def num(s):  # "+2" -> 2, "—" -> 0, "2" -> 2, "+10 ft." -> 10
    s = s.strip()
    if s in (DASH, "-", ""): return 0
    return int(re.search(r"-?\d+", s).group())
def table_features(cell):
    """('names', set of normalised feature names, number of 'Subclass feature' entries)"""
    names, sub = set(), 0
    if cell.strip() in (DASH, ""): return names, sub
    for part in cell.split(", "):
        part = re.sub(r"\s*\(.*?\)", "", part).strip()
        if part == "Subclass feature": sub += 1
        elif part: names.add(norm(part))
    return names, sub

# ---------------------------------------------------------------- the readers: how the sheet shows each column
MISSING = object()  # the sheet has no field for it (at this level)
def res_max(sh, key):
    for r in sh.get("class_resources") or []:
        if r.get("key") == key: return r.get("max"), f"class_resources[key={key}].max"
    return MISSING, f"class_resources[key={key}].max"
RES_KEY = {"Rages": "rage", "Second Wind": "second_wind", "Focus Points": "focus", "Channel Divinity": "channel_divinity", "Wild Shape": "wild_shape",
           "Sorcery Points": "sorcery_points", "Favored Enemy": "favored_enemy"}
NOT_ON_SHEET = {"Rage Damage": "(no field on the sheet)", "Martial Arts": "(no field on the sheet)", "Sneak Attack": "(no field on the sheet)",
                "Bardic Die": "(no field on the sheet)"}

def problems_of(tag, msg, problems): problems.append(f"{tag}: {msg}")

BASE_SPEED = {}  # class -> the speed at level 1 (the species' speed), for a sheet that has no species_speed
def checks_for_level(cls, L, row, header, sh, earlier=()):
    """The list of (column, expected, got, read, note) for one level. got is MISSING when the sheet has no field."""
    out = []
    def add(col, exp, got, read, note=""): out.append((col, exp, got, read, note))
    slots = (sh.get("spell_slots") or {}).get("total") or {}
    for i, h in enumerate(header):
        cell = row[i]
        if h in ("Level", "Class Features"): continue
        if h == "Proficiency Bonus":
            add(h, num(cell), sh.get("proficiency_bonus", MISSING), "proficiency_bonus")
        elif h.isdigit() and i >= 3:  # spell slots of that spell level
            add(f"Spell Slots L{h}", num(cell), int(slots.get(h, 0)) if "spell_slots" in sh else MISSING, f"spell_slots.total[{h}]")
        elif h == "Cantrips":
            got = sum(1 for s in sh.get("prepared_spells") or [] if s.get("level") == 0) if "prepared_spells" in sh else MISSING
            note = ""
            exp = num(cell)
            # Divine Order: Thaumaturge and Primal Order: Magician each add one cantrip on top of the table (class features, not the table's column)
            bonus = (cls == "cleric" and sh.get("divine_order") == "thaumaturge") or (cls == "druid" and sh.get("primal_order") == "magician")
            if bonus and got is not MISSING and got == exp + 1: note, got = f"table {exp} + 1 from {'Thaumaturge' if cls == 'cleric' else 'Magician'}", exp
            add(h, exp, got, "count of level-0 prepared_spells", note)
        elif h == "Prepared Spells":
            add("Prepared Spells (max)", num(cell), sh.get("max_prepared", MISSING), "max_prepared")
            add("Prepared Spells (count)", num(cell), sh.get("prepared_count", MISSING), "prepared_count")
        elif h in RES_KEY:
            got, read = res_max(sh, RES_KEY[h])
            add(h, num(cell), got, read)
        elif h == "Weapon Mastery":
            add(h, num(cell), len(sh["weapon_masteries"]) if "weapon_masteries" in sh else MISSING, "len(weapon_masteries)")
        elif h == "Eldritch Invocations":
            ei = sh.get("eldritch_invocations") or {}
            add("Eldritch Invocations (known_count)", num(cell), ei.get("known_count", MISSING), "eldritch_invocations.known_count")
            add("Eldritch Invocations (max)", num(cell), ei.get("max_invocations", MISSING), "eldritch_invocations.max_invocations")
        elif h == "Spell Slots":  # Warlock: the number of slots
            add(h, num(cell), sum(int(v) for v in slots.values()) if "spell_slots" in sh else MISSING, "sum of spell_slots.total")
        elif h == "Slot Level":
            add(h, num(cell), (max([int(k) for k in slots] or [0])) if "spell_slots" in sh else MISSING, "highest key of spell_slots.total")
            add("Slot Levels (distinct)", 1, len(slots) if "spell_slots" in sh else MISSING, "number of keys of spell_slots.total")
        elif h == "Unarmored Movement":
            sp, base = sh.get("speed"), sh.get("species_speed")
            if L == 1 and not isinstance(base, int) and isinstance(sp, int): BASE_SPEED[cls] = sp  # level 1 has no Unarmored Movement
            if not isinstance(base, int): base = BASE_SPEED.get(cls)
            add(h, num(cell), (sp - base) if isinstance(sp, int) and isinstance(base, int) else MISSING, "speed - species_speed")
        elif h in NOT_ON_SHEET:
            add(h, cell, MISSING, NOT_ON_SHEET[h])
        else:
            add(h, cell, MISSING, "(this script has no reader for the column)")
    # the feature names gained at this level
    names, sub = table_features(row[2])
    cf = sh.get("class_features")
    if cf is None: add("Class Features", sorted(names), MISSING, "class_features")
    else:
        gained = {norm(f["name"]) for f in cf if f.get("level") == L}
        sub_got = {norm(f["name"]) for f in ((sh.get("subclass") or {}).get("active_features") or []) if f.get("level") == L}
        # the table lists a feature again at later levels (Ability Score Improvement at 4, 8, 12, 16; Action Surge (two uses)); the sheet lists a
        # feature once, at the level of its first section. A repeat is checked as "listed at this level or earlier".
        again = names & set(earlier)
        names -= again
        if again:
            listed = {norm(f["name"]) for f in cf if isinstance(f.get("level"), int) and f["level"] <= L}
            add("Class Features (repeat of an earlier level's feature)", sorted(again), sorted(again & listed), "class_features[level<=L].name")
        exp_names = sorted(names)
        gained -= again
        add("Class Features", exp_names, sorted(gained), "class_features[level==L].name")
        if sub: add("Subclass feature", f"{sub}+ at level {L}", len(sub_got) if (sh.get("subclass") or {}).get("name") else MISSING, "subclass.active_features[level==L]")
        future = sorted(norm(f["name"]) for f in cf if isinstance(f.get("level"), int) and f["level"] > L)
        add("Class Features (listed beyond this level)", [], future, "class_features[level>L].name")
    return out

def same(exp, got, col):
    if col == "Subclass feature": return isinstance(got, int) and got >= int(str(exp).split("+")[0])
    return exp == got

# ---------------------------------------------------------------- the run of one class (the creation and level-up path of levelrun.py)
def run_class(cls, bg, sp, G, T, rows, problems):
    OUT = open(os.path.join(D, f"tablerun_{cls}.jsonl"), "w")
    def call(who, m, p, b=None, tok=None, note=""):
        c, j = _call(m, p, b, tok, f"tablerun {cls}")
        rb = b
        if isinstance(b, dict) and "image_base64" in b: rb = {"image_base64": "(a 1024 x 1280 PNG image, base64 encoded)"}
        OUT.write(json.dumps({"who": who, "method": m, "path": p, "body": rb, "status": c, "reply": j, "note": note}) + "\n"); OUT.flush()
        return c, j
    def mark(text): OUT.write(json.dumps({"section": text}) + "\n"); OUT.flush()
    probs = []
    TRIED = set()
    mark("Character creation")
    name = f"{cls.title()} Table {random.randint(100000, 999999)}"
    c, d = call("player", "POST", "/api/character-builder", {"name": name}, T)
    P = "/api/character-builder/%d" % d["draft_id"]
    first = {"class": {"class": cls}, "background": {"background": bg}, "species": {"species": sp}}
    for i in range(25):
        cs = d.get("current_step") or {}
        key = cs.get("key")
        if "Every step is done" in (d.get("next") or ""): break
        if key in first: body = first.pop(key)
        elif key == "details": body = dict(cs.get("suggestion") or {}); body["alignment"] = "Neutral Good"
        elif key == "backstory": body = {"backstory": f"{name} grew up at the edge of the wild.\n\nA hard winter taught them to fight.\n\nNow they look for a place to belong."}
        else: body = cs.get("suggestion") or {}
        if not body: probs.append(f"creation step {key}: no suggestion to send"); break
        c, d = call("player", "POST", P, body, T)
        if d.get("error"): probs.append(f"creation step {key}: {d.get('error')} {d.get('message')}"); break
    c, f = call("player", "POST", P + "/finish", {}, T)
    cid = f.get("character_id")
    if not cid: probs.append("FINISH FAILED " + json.dumps(f)[:300]); problems.extend(f"{cls}: {x}" for x in probs); return
    def follow_setup(stage):
        for rnd in range(8):
            c, s = call("player", "GET", f"/api/characters/{cid}/setup", None, T)
            op = [x for x in s.get("steps", []) if open_step(x, cid)]
            if not op: return []
            acted = False
            for st in op:
                k = st["key"]
                if k == "portrait":
                    c, o = call("player", "POST", f"/api/characters/{cid}/portrait", {"image_base64": base64.b64encode(png(1024, 1280)).decode()}, T); acted = True
                    if not portrait_sent(cid, c, o): probs.append(f"{stage}: portrait upload: {o.get('error')} {o.get('message')}")
                elif k == "auto_equip":
                    c, o = call("player", "POST", f"/api/characters/{cid}/auto-equip", {"answer": "yes"}, T)
                    if o.get("needs_choices"):
                        call("player", "POST", f"/api/characters/{cid}/auto-equip", {"answer": "yes", "choices": {q["key"]: q["options"][0]["value"] for q in o["needs_choices"]}}, T)
                    acted = True
                elif isinstance(st.get("request"), dict) and st["request"].get("method"):
                    rq = st["request"]; c, o = call("player", rq["method"], rq["path"], rq.get("body"), T); acted = True
                    if c >= 400 or o.get("error"): probs.append(f"{stage}: step {k}: {o.get('error')} {o.get('message')}")
                    if st.get("then"):
                        t = st["then"]["request"]; c, o = call("player", t["method"], t["path"], t.get("body"), T)
                        if c >= 400 or o.get("error"): probs.append(f"{stage}: step {k} (then): {o.get('error')} {o.get('message')}")
            if not acted: return [(x["key"], x.get("title")) for x in op]
        c, s = call("player", "GET", f"/api/characters/{cid}/setup", None, T)
        return [(x["key"], x.get("title")) for x in s.get("steps", []) if not x.get("done")]
    table = TABLES[cls]; header = table[0]
    def compare(L):
        c, sh = call("player", "GET", f"/api/characters/{cid}", None, T, note=f"table check, level {L}")
        if sh.get("level") != L: probs.append(f"level {L}: sheet says level {sh.get('level')}")
        if not sh.get("character_finished"): probs.append(f"level {L}: not finished: {sh.get('to_finish')}")
        earlier = set()
        for r_ in table[1:L]: earlier |= table_features(r_[2])[0]
        for col, exp, got, read, note in checks_for_level(cls, L, table[L], header, sh, earlier):
            rows.append({"class": cls, "level": L, "column": col, "expected": exp, "got": got, "read": read, "note": note})
    mark("Finishing the new character (setup)")
    left = follow_setup("level 1")
    if left: probs.append(f"level 1: setup left open with no request to follow: {left}")
    compare(1)
    mark("Joining a campaign")
    c, camp = call("dm", "POST", "/api/campaigns", {"name": f"{cls.title()} Table {random.randint(1000, 9999)}", "setting": "A test of every level's table.", "max_players": 4}, G)
    cmp_ = camp.get("campaign_id")
    if not cmp_: probs.append(f"campaign: {camp}"); problems.extend(f"{cls}: {x}" for x in probs); return
    call("player", "POST", f"/api/campaigns/{cmp_}/join", {"character_id": cid}, T)
    call("dm", "POST", f"/api/campaigns/{cmp_}/start", None, G)
    for L in range(2, 21):
        mark(f"Level {L}")
        c, j = call("dm", "POST", f"/api/campaigns/{cmp_}/gm/update-character", {"character_id": cid, "level": L}, G)
        if j.get("error"): probs.append(f"level {L}: DM set level: {j}"); break
        left = follow_setup(f"level {L}")
        if left: probs.append(f"level {L}: open with no request to follow: {left}")
        call("player", "POST", f"/api/characters/{cid}/level-up-notices", {"seen": True}, T)
        compare(L)
    problems.extend(f"{cls}: {x}" for x in probs)

# ---------------------------------------------------------------- run, classify, write
def fmt(v):
    if v is MISSING: return "(no field)"
    if isinstance(v, (list, dict)): return json.dumps(v, ensure_ascii=False)
    return str(v)

def main():
    global TABLES
    TABLES = load_tables()
    want = [a.lower() for a in sys.argv[1:]] or list(CLASSES)
    G = register("TableDM")["token"]; T = register("TablePlayer")["token"]
    rows, problems = [], []
    for cls in want:
        bg, sp = CLASSES[cls]
        n0 = len(rows)
        try: run_class(cls, bg, sp, G, T, rows, problems)
        except Exception as e: problems.append(f"{cls}: script error {type(e).__name__}: {e}")
        print(cls, "checks", len(rows) - n0, flush=True)
    # a column the sheet never shows in a class (at any level where the table has a value) is "not exposed", not a mismatch
    seen = collections.defaultdict(lambda: [False, False])  # (class, column) -> [ever had a field, ever expected non-zero]
    for r in rows:
        k = (r["class"], r["column"])
        if r["got"] is not MISSING: seen[k][0] = True
    for r in rows:
        k = (r["class"], r["column"])
        if r["got"] is MISSING and r["read"].startswith("class_resources[key="):
            # a resource the class has no use of at this level is absent from the sheet: that is a 0, when the table says 0 (the dash)
            if not seen[k][0]:
                r["status"] = "not exposed" if any(x["expected"] not in (0,) for x in rows if (x["class"], x["column"]) == k) else "match"
                if r["status"] == "match": r["got"] = 0
            elif r["expected"] == 0: r["status"], r["got"] = "match", 0
            else: r["status"] = "mismatch"
        elif r["got"] is MISSING: r["status"] = "not exposed"
        else: r["status"] = "match" if same(r["expected"], r["got"], r["column"]) else "mismatch"
    cols = ["class", "level", "column", "expected", "got", "read", "status", "note"]
    def tsv(path, rs):
        with open(path, "w", encoding="utf-8", newline="") as f:
            f.write("\t".join(cols) + "\n")
            for r in rs: f.write("\t".join(fmt(r[c]).replace("\t", " ").replace("\n", " ") for c in cols) + "\n")
    tsv(os.path.join(RESULTS, "tablerun_all.tsv"), rows)
    bad = [r for r in rows if r["status"] != "match"]
    tsv(os.path.join(RESULTS, "tablerun.tsv"), bad)
    cnt = collections.Counter(r["status"] for r in rows)
    with open(os.path.join(RESULTS, "summary.md"), "w", encoding="utf-8") as f:
        f.write("# Class table conformance run (tablerun.py)\n\nThe server's character sheet at each level 1-20 against the Features table of each class in `cmd/server/data/srd521_classes.json`.\n\n")
        f.write(f"Checks: {len(rows)}. match {cnt['match']}, mismatch {cnt['mismatch']}, not exposed {cnt['not exposed']}.\n\n")
        f.write("## Per class\n\n| class | checks | match | mismatch | not exposed |\n|---|---|---|---|---|\n")
        for cls in want:
            c = collections.Counter(r["status"] for r in rows if r["class"] == cls)
            f.write(f"| {cls} | {sum(c.values())} | {c['match']} | {c['mismatch']} | {c['not exposed']} |\n")
        f.write("\n## Fields the sheet does not expose (class, column)\n\n")
        ne = collections.OrderedDict()
        for r in rows:
            if r["status"] == "not exposed": ne.setdefault((r["class"], r["column"], r["read"]), []).append(r["level"])
        for (cls, col, read), lv in ne.items(): f.write(f"- {cls}: {col} ({read}), {len(lv)} levels\n")
        f.write("\n## Mismatches (class, level, column: expected, got, read)\n\n")
        for r in rows:
            if r["status"] == "mismatch": f.write(f"- {r['class']} L{r['level']} {r['column']}: expected {fmt(r['expected'])}, got {fmt(r['got'])} ({r['read']})\n")
        f.write("\n## Classes that did not level, and other problems\n\n")
        for p in problems: f.write(f"- {p[:400]}\n")
        if not problems: f.write("- none\n")
    print(f"checks {len(rows)} match {cnt['match']} mismatch {cnt['mismatch']} not exposed {cnt['not exposed']}; problems {len(problems)}")
    for p in problems: print(" -", p[:300])
    sys.exit(1 if cnt["mismatch"] or problems else 0)

if __name__ == "__main__": main()
