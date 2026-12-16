"""Cut the SRD 5.2.1 (CC-BY-4.0) into rule clauses and write the rules ledger TSVs.

The chapters come from the PDF's bookmarks (pymupdf get_toc). Inside a chapter the section path is
rebuilt from the heading fonts the bookmarks point at (GillSans-SemiBold 26 pt chapter, 18 / 14 / 12 pt
sections). The Rules Glossary has no bookmarks below the chapter, so its 12 pt entry names ("Grappled
[Condition]") are the path; the bracketed tag is left out of the id. Each section's prose is split into
sentences; a sentence is kept when it states a rule (can, can't, must, once, until, each, a number or
dice, or a glossary term). Tables (GillSans 9-9.5 pt cells) become one row each, kind "table".

Ids are SRD-<chapter code>-<path>-<n>: n is the sentence's place among ALL sentences of its section
(dropped ones count too; "See also" lines do not), so an id does not move when the filter changes.
Tables are -T<n>.

Running the script again keeps the audit columns (book_xref, owner, tests, status, finding,
checked_on, checked_by) of every id already in the file and reports ids that vanished; new ids start
"unchecked". The clause column is SRD text verbatim (CC-BY-4.0). Never put PHB/DMG text in a row: a
page cite and a paraphrase only.

Usage (from the repo root):
  python tools/rules_ledger/split_srd.py [--pdf PATH] [--chapter "Rules Glossary"] [--out docs/rules/ledger]
"""
import argparse
import csv
import os
import re
import sys
import warnings

warnings.filterwarnings("ignore")
import pymupdf  # noqa: E402

DEFAULT_PDF = "SRD_CC_v5.2.1.pdf"  # in the folder it runs from; --pdf for another place

COLUMNS = ["id", "src", "kind", "clause", "book_xref", "owner", "tests", "status", "finding",
           "checked_on", "checked_by"]
AUDIT = COLUMNS[4:]

# chapter bookmark title -> (id code, ledger file name)
CHAPTERS = {
    "Playing the Game": ("PG", "playing_the_game"),
    "Character Creation": ("CC", "character_creation"),
    "Classes": ("CL", "classes"),
    "Character Origins": ("CO", "character_origins"),
    "Feats": ("FT", "feats"),
    "Equipment": ("EQ", "equipment"),
    "Spells": ("SP", "spells"),
    "Rules Glossary": ("GL", "rules_glossary"),
    "Gameplay Toolbox": ("GT", "gameplay_toolbox"),
    "Magic Items": ("MI", "magic_items"),
    "Monsters": ("MO", "monsters"),
}
# Monsters A-Z and Animals are covered by the monster sentence-coverage verdicts (docs/SRD_MONSTER_COVERAGE.md).
SKIP = {"Monsters A\u2013Z", "Monsters A-Z", "Animals"}
# Headings that only group a whole chapter are left out of ids (the plan's "SRD-GL-Grappled-2").
STRIP = {"Rules Glossary": ("Rules Definitions",)}

HEADING_LEVEL = {26.0: 0, 18.0: 1, 14.0: 2, 12.0: 3}
RULE_WORDS = re.compile(r"\b(can|can't|can\u2019t|cannot|must|once|until|each|every|only|unless|instead|"
                        r"advantage|disadvantage|half|halved|double|round|turn|automatically|fail|fails|"
                        r"succeed|succeeds|ends?|lose|loses|gain|gains|regain|immediately|while|whenever|"
                        r"if|when|you|your|you're|you’re)\b|\d", re.I)
ABBREV = re.compile(r"\b(e\.g|i\.e|etc|ft|lb|gp|sp|cp|vs|p|pp|Str|Dex|Con|Int|Wis|Cha)\.$")
LINE_END = "\n"  # marker for the end of a PDF line inside a paragraph's parts
SOFT = "\x01"  # a line ended with a hyphen inside a word


def slug(text):
    text = re.sub(r"\s*\[.*?\]", "", text).replace("\u2019", "").replace("'", "")
    words = re.findall(r"[A-Za-z0-9]+", text)
    return "".join(w[:1].upper() + w[1:] for w in words)


def clean(t):
    return t.replace("\u00a0", " ").replace("\u00ad", "")


def is_running_head(font, size, text):
    return "GillSans" in font and abs(size - 11.0) < 0.3 and (
        text.strip().isdigit() or text.startswith("System Reference"))


def read_lines(doc, first, last):
    """Every text line from pages first..last (0-based, inclusive) in the PDF's own order."""
    for pno in range(first, last + 1):
        for b in doc[pno].get_text("dict")["blocks"]:
            if b.get("type") != 0:
                continue
            for line in b["lines"]:
                spans = [s for s in line["spans"] if s["text"]]
                if not spans:
                    continue
                text = "".join(s["text"] for s in spans)
                main = max(spans, key=lambda s: len(s["text"].strip()))
                if is_running_head(main["font"], main["size"], text):
                    continue
                yield pno + 1, spans, text


def classify(spans):
    """heading, table or body, and the font size of the line's main span."""
    main = max(spans, key=lambda s: len(s["text"].strip()))
    font, size = main["font"], round(main["size"], 1)
    if font.startswith("GillSans-SemiBold") and size in HEADING_LEVEL:
        return "heading", size
    if font.startswith("GillSans") and not font.startswith("GillSans-Light") and size < 10.0:
        return "table", size
    if font.startswith("GillSans-SemiBold") and size == 10.5:
        return "table", size  # a table's title
    return "body", size


def join_text(parts):
    """Join a paragraph's spans; at a line end, a hyphen that splits a word is removed."""
    out = ""
    for p in parts:
        if p == LINE_END:
            if re.search(r"[A-Za-z]-$", out):
                out += SOFT
            elif not out.endswith(" "):
                out += " "
            continue
        p = clean(p)
        if out.endswith(SOFT):
            out = out[:-1]
            if p.lstrip()[:1].islower():
                out = out[:-1] + p.lstrip()
            else:
                out += p.lstrip()
            continue
        out += p
    return re.sub(r"\s+", " ", out.replace(SOFT, "")).strip()


def split_sentences(text):
    out, start = [], 0
    for m in re.finditer(r"[.!?][\u201d\"\u2019)]?\s+(?=[A-Z0-9\u201c\"(\u2022])", text):
        chunk = text[start:m.end()].strip()
        if ABBREV.search(chunk):
            continue
        out.append(chunk)
        start = m.end()
    tail = text[start:].strip()
    if tail:
        out.append(tail)
    return out


class Section:
    def __init__(self, path, page):
        self.path, self.page = path, page
        self.paragraphs = []  # [page, runin, parts, family]
        self.tables = []  # (page, [lines])


def parse_chapter(doc, title, first, last, strip=()):
    sections, path, cur = [], [], None  # path: list of (level, name)
    in_chapter = False
    para = None
    table = None

    def empty(p):
        return not p[1] and not "".join(x for x in p[2] if x != LINE_END).strip()

    def new_para(page, runin="", family=""):
        nonlocal para
        if para is not None and empty(para) and para in cur.paragraphs:
            cur.paragraphs.remove(para)
        para = [page, runin, [], family]
        cur.paragraphs.append(para)

    for page, spans, text in read_lines(doc, first, last):
        kind, size = classify(spans)
        if kind == "heading":
            level = HEADING_LEVEL[size]
            name = clean(text).strip()
            if level == 0:
                if in_chapter and name != title:
                    break
                in_chapter = name == title
                path, cur, para, table = [], None, None, None
                continue
            if not in_chapter:
                continue
            # a heading set on two lines continues the one above it
            if cur is not None and not cur.paragraphs and not cur.tables and path and path[-1][0] == level:
                path[-1] = (level, path[-1][1] + " " + name)
                cur.path = [n for _, n in path if n not in strip]
                continue
            path = [(lv, n) for lv, n in path if lv < level] + [(level, name)]
            cur = Section([n for _, n in path if n not in strip], page)
            sections.append(cur)
            para, table = None, None
            continue
        if not in_chapter:
            continue
        if cur is None:
            cur = Section([], page)
            sections.append(cur)
        if kind == "table":
            if table is None:
                table = (page, [])
                cur.tables.append(table)
            table[1].append(re.sub(r"\s+", " ", clean(text)).strip())
            para = None
            continue
        table = None
        first_text = text.lstrip(" \t")
        if para is not None and "".join(para[2]).lstrip().startswith("•") and first_text[:1].isupper():
            para = None  # a bullet item is one line or ends at a capital: prose after a list starts afresh
        for s in spans:
            t = s["text"]
            # plain GillSans 10 pt lines are word lists ("Cone Cube Cylinder"), kept apart from the prose
            family = ""
            if s["font"] == "GillSans" and t.strip():
                family = "list"
            elif s["font"].startswith("GillSans-Light"):
                family = "bullet"
            if "Bold" in s["font"] and s["font"].startswith("Cambria") and t.strip():  # run-in heading
                new_para(page, clean(t).strip())
                continue
            starts = t.startswith("\t") or t.lstrip().startswith("\u2022")
            if para is None or starts:
                new_para(page, "", family)
            elif t.strip() and family != para[3]:
                if para[1] or empty(para):
                    para[3] = family
                else:
                    new_para(page, "", family)
            para[2].append(t.lstrip("\t"))
        if para is not None:
            para[2].append(LINE_END)
    return [s for s in sections if s.path or s.paragraphs or s.tables]


def is_rule(sentence, terms, family=""):
    """A clause states a rule: a rule word, a number, or a glossary term. Word lists and abbreviation
    keys (under four words, or the GillSans word lists) count only when they hold a number."""
    if sentence.lstrip().startswith("•"):
        return True  # a bullet carries on the rule sentence above it
    words = len(sentence.split())
    if family == "list" or (words < 4 and not sentence.lstrip().startswith("•")):
        return bool(re.search(r"\d", sentence))
    if RULE_WORDS.search(sentence):
        return True
    low = sentence.lower()
    return any(re.search(r"\b%s\b" % re.escape(t.lower()), low) for t in terms)


def clauses_for(code, sections, terms):
    rows, seen = [], set()
    for sec in sections:
        base = "SRD-%s-%s" % (code, "-".join(slug(p) for p in sec.path) or "Intro")
        n = 0
        for page, runin, parts, family in sec.paragraphs:
            sentences = split_sentences(join_text(parts))
            if runin:
                sentences = [runin + " " + sentences[0]] + sentences[1:] if sentences else [runin]
            for s in sentences:
                if s.startswith("See also"):
                    continue  # cross references are not clauses and are not numbered
                n += 1
                if not is_rule(s, terms, family):
                    continue
                rid = "%s-%d" % (base, n)
                if rid in seen:
                    sys.exit("duplicate id %s: two sections share a path" % rid)
                seen.add(rid)
                rows.append({"id": rid, "src": "p.%d" % page, "kind": "prose", "clause": s})
        for i, (page, lines) in enumerate(sec.tables, 1):
            rid = "%s-T%d" % (base, i)
            if rid in seen:
                sys.exit("duplicate id %s: two sections share a path" % rid)
            seen.add(rid)
            rows.append({"id": rid, "src": "p.%d" % page, "kind": "table", "clause": " | ".join(lines)})
    return rows


def chapter_pages(doc):
    toc = doc.get_toc()
    tops = [(t[1], t[2]) for t in toc if t[0] == 2]
    pages = {}
    for i, (title, start) in enumerate(tops):
        end = tops[i + 1][1] if i + 1 < len(tops) else doc.page_count
        pages[title] = (start - 1, min(end, doc.page_count) - 1)  # the next chapter's first page may hold our tail
    return pages


def glossary_terms(doc, pages):
    first, last = pages["Rules Glossary"]
    terms = set()
    for s in parse_chapter(doc, "Rules Glossary", first, last, STRIP["Rules Glossary"]):
        if s.path:
            terms.add(re.sub(r"\s*\[.*?\]", "", s.path[-1]).strip())
    return {t for t in terms if t}


def read_existing(path):
    if not os.path.exists(path):
        return {}
    with open(path, encoding="utf-8", newline="") as f:
        return {r["id"]: r for r in csv.DictReader(f, delimiter="\t", quoting=csv.QUOTE_NONE)}


def write_ledger(path, rows, existing):
    ids = {r["id"] for r in rows}
    vanished = [i for i in existing if i not in ids]
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8", newline="\n") as f:
        f.write("\t".join(COLUMNS) + "\n")
        for r in rows:
            old = existing.get(r["id"], {})
            full = dict(r)
            for c in AUDIT:
                full[c] = old.get(c, "") or ""
            if not full["status"]:
                full["status"] = "unchecked"
            f.write("\t".join(full[c].replace("\t", " ").replace("\n", " ") for c in COLUMNS) + "\n")
    return vanished


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--pdf", default=DEFAULT_PDF)
    ap.add_argument("--chapter", action="append", help="bookmark title; repeatable; default Rules Glossary")
    ap.add_argument("--out", default=os.path.join("docs", "rules", "ledger"))
    args = ap.parse_args()
    doc = pymupdf.open(args.pdf)
    pages = chapter_pages(doc)
    terms = glossary_terms(doc, pages)
    for title in args.chapter or ["Rules Glossary"]:
        if title in SKIP or title not in CHAPTERS:
            sys.exit("chapter %r is not ledgered here (known: %s)" % (title, ", ".join(CHAPTERS)))
        code, fname = CHAPTERS[title]
        first, last = pages[title]
        rows = clauses_for(code, parse_chapter(doc, title, first, last, STRIP.get(title, ())), terms)
        out = os.path.join(args.out, fname + ".tsv")
        vanished = write_ledger(out, rows, read_existing(out))
        print("%s: %d clauses -> %s" % (title, len(rows), out))
        for v in vanished:
            print("  WARNING: id %s is gone from the SRD cut; its audit was dropped" % v)


if __name__ == "__main__":
    main()
