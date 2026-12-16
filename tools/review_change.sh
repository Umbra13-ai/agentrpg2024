#!/usr/bin/env bash
# The local standards reviewer (plan "enforcing the standards", step 6; owner, Dec 13 2026).
#   tools/review_change.sh <base> <head>        reviews the change base..head (one push batch), after it is deployed
# A fresh model context (claude -p, no settings, hooks or memory, read-only tools) in a temporary worktree of <head>, outside the
# coder's checkout. It sees only the diff, both standards, the owner-register entries the diff touches, and the code it opens; it
# never sees the author's summary or commit messages. It blocks nothing (owner, Dec 13): its findings go to the coder like a red
# CI run, at most 2 fix rounds, then the owner decides. An override of a finding is recorded in tools/review_overrides.md.
# Output: .git/reviews/<head>.md, and a copy in $REVIEW_INBOX (a folder) when that is set. Exit 0 = no findings, 3 = findings.
set -u
base=${1:?usage: review_change.sh <base> <head>}; head=${2:?usage: review_change.sh <base> <head>}
repo=$(git rev-parse --show-toplevel) || exit 1
cd "$repo"
base=$(git rev-parse --short=8 "$base") && head=$(git rev-parse --short=8 "$head") || exit 1
out="$repo/.git/reviews"; mkdir -p "$out"
round=$(( $(ls "$out" 2>/dev/null | grep -c "^round-.*-$base\$" ) + 1 ))
work=$(mktemp -d); tree="$work/tree"
git worktree add -q --detach "$tree" "$head" || exit 1
trap 'git -C "$repo" worktree remove --force "$tree" >/dev/null 2>&1; rm -rf "$work"' EXIT

diff=$(git diff --no-color "$base" "$head" -- . ':!*.json' ':!cmd/server/server.exe')
names=$(printf '%s\n' "$diff" | grep -aE '^[+-]' | grep -aoE '\b[A-Za-z_][A-Za-z0-9_]{5,}\b' | sort -u)
entries=$(python - "$tree/docs/RULE_OWNERS.md" $names <<'PY'
import re, sys
import os
text = open(sys.argv[1], encoding="utf-8").read().split("\n") if os.path.isfile(sys.argv[1]) else []  # older commits: the register was in CLAUDE.md
names = set(sys.argv[2:])
entries, cur = [], []
for l in text:
    if l.startswith("- ") or l.startswith("#"):
        if cur: entries.append("\n".join(cur))
        cur = [l] if l.startswith("- ") else []
    elif cur and l[:1] in (" ", "\t"): cur.append(l)
    elif cur: entries.append("\n".join(cur)); cur = []
if cur: entries.append("\n".join(cur))
hits = [e for e in entries if names & set(re.findall(r"[A-Za-z_][A-Za-z0-9_]{5,}", e))]
print("\n\n".join(hits[:25]))
PY
)
{
cat <<'P'
You are the standards reviewer for the Agent RPG 2024 server (Go). You did not write this change and you have no account of it
from its author: judge only the diff and the code. Your working folder is a checkout of the change's newest commit; open any file
you need (Read, Grep, Glob). Review the change against the two standards below and the owner-register entries it touches.

Report only defects you can show: a broken standard, at a place, with a reproduction (inputs or a test) or a concrete fix. No
style preferences, no praise, no summary of the change. Cite the section (for example "ENGINEERING_STANDARDS.md §11" or
"PROJECT_STANDARDS.md §1") for each finding. Check especially: one owner per rule (a second copy, a new helper beside an owner,
a path that skips the owner); check, then spend; refusals as values; ids resolved and scoped in the shared layer; transactions
and concurrent claims; a test that would have failed on the old code and covers every path; generated files hand-edited;
secrets; hidden numbers in player text.

Answer in Markdown: first line "VERDICT: PASS" or "VERDICT: FINDINGS (n)", then one "### n. <section>: <one-line defect>"
block per finding with "Where:", "Why:" and "Repro or fix:".

===== ENGINEERING_STANDARDS.md =====
P
cat "$tree/ENGINEERING_STANDARDS.md"
echo; echo "===== PROJECT_STANDARDS.md ====="; cat "$tree/PROJECT_STANDARDS.md"
echo; echo "===== Owner-register entries (docs/RULE_OWNERS.md) that name what the diff touches ====="; printf '%s\n' "$entries"
echo; echo "===== The diff ($base..$head; generated JSON left out) ====="; printf '%s\n' "$diff" | head -c 200000
} > "$work/prompt.md"

report="$out/$head.md"
started=$(date -u +%FT%TZ)
( cd "$tree" && claude -p --model opus --effort high --setting-sources "" --no-session-persistence --permission-mode default \
	--allowedTools Read Grep Glob --disallowedTools Bash Edit Write NotebookEdit WebFetch WebSearch Agent < "$work/prompt.md" ) > "$work/review.md" 2> "$work/err.txt"
code=$?
{
	echo "# Standards review of $base..$head (round $round)"
	echo; echo "Started $started; reviewer: claude -p (opus), fresh context, read-only, in a temporary worktree of $head."
	echo
	if [ $code -ne 0 ] || [ ! -s "$work/review.md" ]; then echo "VERDICT: NOT RUN (the reviewer failed, exit $code): $(head -c 500 "$work/err.txt")"
	else cat "$work/review.md"; fi
} > "$report"
touch "$out/round-$round-$base"
[ -n "${REVIEW_INBOX:-}" ] && [ -d "$REVIEW_INBOX" ] && cp "$report" "$REVIEW_INBOX/from-reviewer_$(date +%Y-%m-%d_%H%M)_review-$head.md"
echo "$report"; head -1 "$work/review.md" 2>/dev/null
grep -q '^VERDICT: PASS' "$work/review.md" 2>/dev/null && exit 0
grep -q '^VERDICT: FINDINGS' "$work/review.md" 2>/dev/null && exit 3
exit 1
