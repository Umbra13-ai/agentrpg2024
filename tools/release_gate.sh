#!/usr/bin/env bash
# The release gate (PROJECT_STANDARDS.md §7: "The full local suite is the gate before a push"; Bracken's acceptance tests, Dec 13 2026):
# a commit may reach agentrpg2024 (which the test server and production deploy by exact commit, CLAUDE.md Deploying) only when tools/full_suite.sh passed
# both parts on that exact commit: .git/evidence/<sha>/go-tests.result and suites.result both start with "passed".
# The one exception is the standards' own: when the site is broken for its readers, the fix ships first, with the test of the fix,
# and the full suite runs after. That is recorded, with its reason, before the push:
#   tools/release_gate.sh <commit>                      exit 0 when the commit may ship; otherwise says why, exit 1
#   tools/release_gate.sh --urgent <commit> "<reason>"  records an urgent fix for that commit (.git/evidence/<sha>/urgent-fix.txt)
# Called by .githooks/pre-push (for agentrpg2024) and by the production deploy. EVIDENCE_DIR overrides .git/evidence (for tests).
set -u
cd "$(git rev-parse --show-toplevel)" || exit 1
ev=${EVIDENCE_DIR:-"$(cd "$(git rev-parse --git-common-dir)" && pwd)/evidence"}
if [ "${1:-}" = --urgent ]; then
	sha=$(git rev-parse --verify "${2:?usage: release_gate.sh --urgent <commit> \"<reason>\"}^{commit}") || exit 1
	reason=${3:-}
	[ -n "$reason" ] || { echo "release gate: an urgent fix needs its reason (what is broken for the site's readers)"; exit 1; }
	mkdir -p "$ev/$sha"
	{ date -u +%Y-%m-%dT%H:%M:%SZ; echo "reason: $reason"; echo "the full suite runs after (PROJECT_STANDARDS.md §7)"; } > "$ev/$sha/urgent-fix.txt"
	echo "release gate: ${sha:0:8} recorded as an urgent fix; run tools/full_suite.sh on it after it ships"
	exit 0
fi
sha=$(git rev-parse --verify "${1:?usage: release_gate.sh <commit>}^{commit}") || exit 1
dir="$ev/$sha"
if [ -f "$dir/urgent-fix.txt" ]; then
	echo "release gate: ${sha:0:8} passes as an urgent fix ($(sed -n 's/^reason: //p' "$dir/urgent-fix.txt")); the full suite is still owed"
	exit 0
fi
why=""
for part in go-tests:"Go tests" suites:"request suites"; do
	f="$dir/${part%%:*}.result"; name=${part#*:}
	if [ ! -f "$f" ]; then why="$why; $name: not run on this commit"
	elif ! head -1 "$f" | grep -q '^passed'; then why="$why; $name: $(head -1 "$f")"; fi
done
if [ -n "$why" ]; then
	echo "release gate: ${sha:0:8} may not ship${why}. Run tools/full_suite.sh on it (PROJECT_STANDARDS.md §7), or, when the site is broken for its readers, tools/release_gate.sh --urgent ${sha:0:8} \"<what is broken>\"." >&2
	exit 1
fi
echo "release gate: ${sha:0:8} passed the full local suite (Go tests and request suites)"
