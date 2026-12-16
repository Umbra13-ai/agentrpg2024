"""Extract the SRD 5.2.1 (CC-BY-4.0) service tables of "Equipment" into cmd/server/data/srd521_services.json.

Pages 101-102 of the SRD PDF, after Mounts and Vehicles: Lifestyle Expenses (the 14 pt headings "Squalid (1 SP per Day)"),
the Food, Drink, and Lodging table, the Hirelings table and the Spellcasting Services table, verbatim. extract_equipment.py
stops at page 101's Mounts and Vehicles, so these tables had no data before (Dec 14 2026).

The Food, Drink, and Lodging table is printed in four Item/Cost column pairs across both pages; an italic row ("Inn Stay per Day",
"Meal", "Wine (bottle)") heads the indented rows under it, and a group runs on into the next column pair.

Usage: python -I tools/extractors/extract_services.py <path to SRD_CC_v5.2.1.pdf>
"""
import json
import os
import re
import sys
import warnings

warnings.filterwarnings("ignore")
import pymupdf

PDF = sys.argv[1] if len(sys.argv) > 1 else r"<workspace>\agentrpg-reference\SRD_CC_v5.2.1.pdf"
OUT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "cmd", "server", "data", "srd521_services.json")
doc = pymupdf.open(PDF)


def lines(pno):
    """Every text line of a page (1-based): x, y, font, size, text."""
    out = []
    for b in doc[pno - 1].get_text("dict")["blocks"]:
        if b.get("type") != 0:
            continue
        for l in b["lines"]:
            sp = l["spans"]
            text = "".join(s["text"] for s in sp).strip()
            if text:
                out.append({"x": l["bbox"][0], "y": l["bbox"][1], "font": sp[0]["font"], "size": round(sp[0]["size"], 1), "text": text})
    return out


def title_y(ls, title):
    """The y of a table's 10.5 pt title."""
    for l in ls:
        if l["text"] == title and l["size"] == 10.5:
            return l["y"]
    raise SystemExit(f"table title not found: {title}")


def cells_below(ls, y0, y1, x0=0, x1=1000):
    """The table's body lines (GillSans, not the SemiBold header) between y0 and y1."""
    return [l for l in ls if y0 < l["y"] < y1 and x0 <= l["x"] < x1 and l["font"].startswith("GillSans") and "SemiBold" not in l["font"]]


def rows_by_y(cells):
    """Cells grouped into rows by their height, each row's cells left to right."""
    rows = {}
    for c in cells:
        rows.setdefault(round(c["y"] / 4), []).append(c)
    return [sorted(r, key=lambda c: c["x"]) for _, r in sorted(rows.items())]


result = {"source": "SRD 5.2.1 (CC-BY-4.0), Equipment, pages 101-102", "lifestyle_expenses": [], "food_drink_and_lodging": [],
          "hirelings": [], "spellcasting_services": []}

p101, p102 = lines(101), lines(102)

# Lifestyle Expenses: "Squalid (1 SP per Day)", "Wretched (Free)"
for l in p101:
    m = re.match(r"^(Wretched|Squalid|Poor|Modest|Comfortable|Wealthy|Aristocratic) \((.+)\)$", l["text"])
    if m and l["size"] == 14.0:
        result["lifestyle_expenses"].append({"lifestyle": m.group(1), "cost": m.group(2)})

# Food, Drink, and Lodging: the Item/Cost header pairs give each column pair's left edge
pairs = []  # (page lines, pair's item x, next pair's item x, body top y, body bottom y)
for page, ls, y0, y1 in ((101, p101, title_y(p101, "Food, Drink, and Lodging"), 740), (102, p102, 0, title_y(p102, "Hirelings") - 30)):
    item_xs = sorted(l["x"] for l in ls if l["text"] == "Item" and y0 < l["y"] < y1)
    for i, x in enumerate(item_xs):
        pairs.append((ls, x, item_xs[i + 1] if i + 1 < len(item_xs) else 1000, y0, y1))
group = ""
for ls, x0, x1, y0, y1 in pairs:
    for row in rows_by_y(cells_below(ls, y0, y1, x0 - 2, x1 - 2)):
        name = row[0]
        cost = row[1]["text"] if len(row) > 1 else ""
        if "Italic" in name["font"]:
            group = name["text"]  # a group heading: its rows follow, indented
            continue
        if name["x"] <= x0 + 2:
            group = ""  # back at the column's edge: a row of its own
        result["food_drink_and_lodging"].append({"group": group, "item": name["text"], "cost": cost} if group else {"item": name["text"], "cost": cost})

# Hirelings: Service, Cost
y0 = title_y(p102, "Hirelings")
for row in rows_by_y(cells_below(p102, y0, title_y(p102, "Spellcasting Services"))):
    if len(row) == 2:
        result["hirelings"].append({"service": row[0]["text"], "cost": row[1]["text"]})

# Spellcasting Services: Spell Level, Availability, Cost
y0 = title_y(p102, "Spellcasting Services")
for row in rows_by_y(cells_below(p102, y0, y0 + 140, 0, 300)):
    if len(row) == 3:
        result["spellcasting_services"].append({"spell_level": row[0]["text"], "availability": row[1]["text"], "cost": row[2]["text"]})

with open(OUT, "w", encoding="utf-8", newline="\n") as f:
    json.dump(result, f, indent=1, ensure_ascii=False)
    f.write("\n")
print({k: len(v) for k, v in result.items() if isinstance(v, list)}, file=sys.stderr)
