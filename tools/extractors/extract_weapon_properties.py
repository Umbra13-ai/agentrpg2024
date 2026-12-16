"""Extract the weapon Properties and Mastery Properties of the SRD 5.2.1 (CC-BY-4.0) word for word: pages 89 and 90.

Structure (fonts): section 14 pt ("Properties", "Mastery Properties"), property name 12 pt (GillSans SemiBold), body Cambria
10 pt, a paragraph starting with a tab. Two columns per page; the Properties section starts in the right column of page 89.
Output: {"properties": {"intro": [paragraph], "entries": [{"name", "text": [paragraph]}]}, "mastery": {...}}.
Usage: python extract_weapon_properties.py [out.json]
"""
import json
import sys
import warnings

warnings.filterwarnings("ignore")
import pymupdf

PDF = r"<workspace>\agentrpg-reference\SRD_CC_v5.2.1.pdf"
OUT = sys.argv[1] if len(sys.argv) > 1 else "srd521_weapon_properties.json"
doc = pymupdf.open(PDF)
SECTIONS = {"Properties": "properties", "Mastery Properties": "mastery"}

lines = []  # reading order: page, column, then top to bottom as printed
for pno in (88, 89):
    cols = {0: [], 1: []}
    for b in doc[pno].get_text("dict")["blocks"]:
        if b.get("type") != 0:
            continue
        for l in b["lines"]:
            if l["bbox"][1] > 735:
                continue  # the page number
            spans = [s for s in l["spans"] if s["text"].strip()]
            if not spans:
                continue
            raw = "".join(s["text"] for s in l["spans"]).replace(" ", " ")
            f0, size = spans[0]["font"], round(spans[0]["size"], 1)
            kind = "section" if "SemiBold" in f0 and 13 <= size < 17 else "name" if "SemiBold" in f0 and 11.5 <= size < 13 else \
                "head" if "SemiBold" in f0 and size >= 17 else "body"
            cols[0 if l["bbox"][0] < 300 else 1].append((kind, raw))
    lines += cols[0] + cols[1]

out = {v: {"intro": [], "entries": []} for v in SECTIONS.values()}
section, entry, para = None, None, None


def target():
    return entry["text"] if entry is not None else out[section]["intro"]


for kind, raw in lines:
    t = raw.strip()
    if kind in ("section", "head"):
        section = SECTIONS.get(t) if kind == "section" else None
        if kind == "section" and section is None and t not in SECTIONS:
            section = None
        entry, para = None, None
        continue
    if section is None:
        continue
    if kind == "name":
        entry = {"name": t, "text": []}
        out[section]["entries"].append(entry)
        para = None
        continue
    tx = target()
    if raw.startswith("\t") or raw.startswith(" \t") or not tx:
        tx.append(t)
    elif tx[-1].endswith("-") and t[:1].islower():
        tx[-1] = tx[-1][:-1] + t  # a word broken at the end of the line
    else:
        tx[-1] += " " + t

json.dump(out, open(OUT, "w", encoding="utf-8", newline="\n"), indent=1, ensure_ascii=False)
print("%d properties, %d mastery properties" % (len(out["properties"]["entries"]), len(out["mastery"]["entries"])))
