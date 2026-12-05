# The rules ledger

The rules ledger checks the server against the SRD 5.2.1, one rule clause at a time. Each row is one sentence (or one table) of the
SRD. It records the code that owns the rule, the tests that check it, and whether the code does what the sentence says. Every
"differs" row becomes a bug with a test that is first shown to fail. The plan behind it is "Rules validation: research and recommended
process (Dec 5, 2026)", in the project notes.

- `ledger/<chapter>.tsv`: one file per SRD chapter, so diffs stay small. The first is `rules_glossary.tsv` (the Rules Glossary).
- `COVERAGE.md`: the number of rows per file and status. `TestRulesLedgerIsTrue` generates it; don't edit it by hand.
- `tools/rules_ledger/split_srd.py` cuts the SRD PDF into rows. `tools/rules_ledger/merge_audit.py` merges an audit pass into a ledger.

## Columns

The files are tab-separated, UTF-8, with LF line endings. Cells never contain tabs or newlines.

| Column | What it holds |
|---|---|
| `id` | `SRD-<chapter>-<path>-<n>`, for example `SRD-GL-Grappled-2`. The path is the bookmark or heading path, without bracket tags such as "[Condition]". `n` is the sentence's place among all the sentences of its section (`-T<n>` for a table). Ids never change: a rerun of the splitter keeps every audit column of an id it still finds. |
| `src` | The SRD 5.2.1 page (`p.181`). |
| `kind` | `prose`, `table` or `example`. |
| `clause` | The SRD text, verbatim, cut to one sentence. A run-in heading ("Can't See.") stays at the front. |
| `book_xref` | A 2024 PHB, DMG or MM page citation (`PHB p.366`), plus a paraphrase of any way the book differs from or adds to the SRD. Never the books' own text. |
| `owner` | The Go function, table or file that owns the rule, separated by `; `. A bare name means `cmd/server`, and `game.Name` means the `game` package. |
| `tests` | The test functions that exercise the rule, separated by `; `. |
| `status` | One of the values below. |
| `finding` | For `differs`, `partial` and `not-implemented`: what the code does compared with the clause, then the BUGS.md id once one is filed. |
| `checked_on`, `checked_by` | The date of the check, and who made it (a person, or an agent and its pass). |

## Status values

| Status | Meaning |
|---|---|
| `matches` | The owner's code was read and does what the clause says, and a named test exercises it. |
| `differs` | Code exists for the rule and does something else. |
| `partial` | Code covers part of the clause; a stated case is missing or wrong. |
| `not-implemented` | A mechanical rule the server should apply, with no code. |
| `gm-adjudicated` | Left to the GM on purpose: the clause says the GM decides, or the server hands it to the GM (like the monster docs' "GM-flagged"). |
| `n/a` | Nothing for a rules engine to do: a definition, flavour, a convention or cross-reference, or a rule the owner ruled out (multiclassing). |
| `unchecked` | Not yet verified. A row that was read but has no test yet stays `unchecked`, with a finding that starts `NO-TEST:` and names the owner that was read. |

## How a row gets checked

1. An auditor, a person or an agent working one section at a time, gets the clauses, the matching PHB/DMG pages (to read only) and
   the owner list in `CLAUDE.md`. The auditor finds the owner and the tests, reads them, and sets `status`, `owner`, `tests`,
   `book_xref` and `finding`. Audit passes are merged with `merge_audit.py`.
2. A second reviewer rechecks every `differs` and `partial` row and a random 10% of the `matches` rows. Disagreements go to the
   owner. So do rules the books leave open, and changes that would alter how players play (`PROJECT_STANDARDS.md` §6).
3. A `differs` row gets a BUGS.md entry with its ledger id. The fix follows the CLAUDE.md method. Its test cites the ledger id
   (`// SRD-GL-Grappled-2`) and is first seen to fail on the old code. The row becomes `matches` only when that test exists.
4. `TestRulesLedgerIsTrue` (`cmd/server/rules_ledger_test.go`, data only, no database) fails when:
   - an id appears twice;
   - a status is unknown;
   - a `matches` row names no test, or names a test or Go owner that `cmd/server` and `game` don't declare;
   - a `differs` or `partial` row has no finding.

   It then rewrites `COVERAGE.md`.

## Regenerating

```
python tools/rules_ledger/split_srd.py                      # the Rules Glossary, into docs/rules/ledger/
python tools/rules_ledger/split_srd.py --chapter "Playing the Game"
```

The splitter reads `C:\AI Workspace\agentrpg-reference\SRD_CC_v5.2.1.pdf` by default (`--pdf` to change it). Monsters A–Z and
Animals are not ledgered here, because `docs/SRD_MONSTER_COVERAGE.md` covers their sentences.

## Attribution

This work includes material from the System Reference Document 5.2.1 ("SRD 5.2.1") by Wizards of the Coast LLC, available at
https://www.dndbeyond.com/srd. The SRD 5.2.1 is licensed under the Creative Commons Attribution 4.0 International License, available
at https://creativecommons.org/licenses/by/4.0/legalcode.

Only SRD text is quoted in the ledger. Player's Handbook, Dungeon Master's Guide and Monster Manual content appears only as a page
citation and a paraphrase.
