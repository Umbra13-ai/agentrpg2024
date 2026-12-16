#!/usr/bin/env bash
# The evidence part of a coder's report, written by the gates, not by the coder (plan "enforcing the standards", step 8; Lark):
# the commit and the standards' hashes at it, then each check by name as passed, FAILED or not run, read from what the gates
# recorded for that exact commit:
#   fast checks      tools/check_standards.sh, by the commit's tree (.git/evidence/tree-<tree>.txt, written at pre-commit)
#   Go tests,        tools/full_suite.sh (.git/evidence/<sha>/go-tests.result, suites.result)
#   request suites
#   GitHub CI        tools/ci_watch.py --report <sha>
#   standards review tools/review_change.sh (.git/reviews/<sha>.md), when that commit is the head of a reviewed batch
#   overrides        tools/review_overrides.md rows that name the commit
#
#   tools/evidence.sh [<commit>]       (default HEAD)
# Paste its output as it is; a check it says was not run was not run.
set -u
repo=$(git rev-parse --show-toplevel) || exit 1
cd "$repo"
sha=$(git rev-parse --verify "${1:-HEAD}^{commit}") || exit 1
short=${sha:0:8}
gd="$(cd "$(git rev-parse --git-common-dir)" && pwd)"
ev="$gd/evidence"
line() { printf -- '- %-17s %s\n' "$1:" "$2"; }

echo "Evidence for $short ($(git log -1 --format=%s "$sha" | cut -c1-90)), written by tools/evidence.sh"
printf 'Standards at %s:' "$short"
for f in ENGINEERING_STANDARDS.md PROJECT_STANDARDS.md CLAUDE.md; do
	h=$(git show "$sha:$f" 2>/dev/null | sha256sum | cut -c1-8)
	printf ' %s %s' "$f" "${h:-missing}"
done
echo

tree=$(git rev-parse "$sha^{tree}")
if [ -f "$ev/tree-$tree.txt" ]; then
	fast=$(sed -n 's/^result: //p' "$ev/tree-$tree.txt")
	failedlines=$(grep -a 'FAILED:' "$ev/tree-$tree.txt" | sed 's/  */ /g' | tr '\n' ';')
	line "Fast checks" "$fast (check_standards at commit, $(head -1 "$ev/tree-$tree.txt"))${failedlines:+: $failedlines}"
else
	line "Fast checks" "not run on this commit's content"
fi
for part in "Go tests:go-tests" "Request suites:suites"; do
	name=${part%%:*}
	file="$ev/$sha/${part#*:}.result"
	if [ -f "$file" ]; then line "$name" "$(cat "$file")"; else line "$name" "not run on this commit"; fi
done
line "GitHub CI" "$(python tools/ci_watch.py --report "$sha" 2>/dev/null || echo "unknown (the CI watcher could not run)")"
if [ -f "$gd/reviews/$short.md" ]; then
	v=$(grep -a -m1 -oE 'VERDICT: *[A-Z]+( \([0-9]+\))?' "$gd/reviews/$short.md" || echo "no verdict line")
	line "Standards review" "$v (.git/reviews/$short.md)"
else
	line "Standards review" "not run on a batch ending at this commit"
fi
ov=$(git show "$sha:tools/review_overrides.md" 2>/dev/null | grep -a "| *$short")
if [ -z "$ov" ]; then line "Overrides" "none"; else line "Overrides" "recorded in tools/review_overrides.md:"; echo "$ov" | sed 's/^/    /'; fi
