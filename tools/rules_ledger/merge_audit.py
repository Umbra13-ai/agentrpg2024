"""Merge an audit pass into a rules ledger TSV.

An audit file is a TSV with the header `id  book_xref  owner  tests  status  finding`, one line per audited row.
Each audited row's six columns replace the ledger's; checked_on and checked_by are set from the arguments.
Ids not in the ledger are an error; the ledger's other rows are kept as they are.

Usage (from the repo root):
  python tools/rules_ledger/merge_audit.py docs/rules/ledger/rules_glossary.tsv audit1.tsv [audit2.tsv ...] \
      --on 2026-12-05 --by "agent (glossary pass 1)"
"""
import argparse
import csv
import sys

COLUMNS = ["id", "src", "kind", "clause", "book_xref", "owner", "tests", "status", "finding", "checked_on", "checked_by"]
AUDIT = ["book_xref", "owner", "tests", "status", "finding"]
STATUSES = {"matches", "differs", "partial", "not-implemented", "gm-adjudicated", "n/a", "unchecked"}


def read(path):
    with open(path, encoding="utf-8", newline="") as f:
        return list(csv.DictReader(f, delimiter="\t", quoting=csv.QUOTE_NONE))


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("ledger")
    ap.add_argument("audits", nargs="+")
    ap.add_argument("--on", required=True)
    ap.add_argument("--by", required=True)
    args = ap.parse_args()
    rows = read(args.ledger)
    index = {r["id"]: r for r in rows}
    bad = 0
    for path in args.audits:
        for a in read(path):
            rid = (a.get("id") or "").strip()
            if rid not in index:
                print("%s: id %r is not in the ledger" % (path, rid))
                bad += 1
                continue
            if a["status"].strip() not in STATUSES:
                print("%s: %s has unknown status %r" % (path, rid, a["status"]))
                bad += 1
                continue
            for c in AUDIT:
                index[rid][c] = (a.get(c) or "").strip()
            index[rid]["checked_on"], index[rid]["checked_by"] = args.on, args.by
    if bad:
        sys.exit("%d problems; ledger not written" % bad)
    with open(args.ledger, "w", encoding="utf-8", newline="\n") as f:
        f.write("\t".join(COLUMNS) + "\n")
        for r in rows:
            f.write("\t".join((r.get(c) or "").replace("\t", " ").replace("\n", " ") for c in COLUMNS) + "\n")


if __name__ == "__main__":
    main()
