#!/usr/bin/env bash
# The full local suite, the gate before a push (CLAUDE.md, Before pushing, item 4; PROJECT_STANDARDS.md §7): the Go tests and the
# request suites, on the exact commit HEAD, in a temporary worktree (uncommitted edits can neither pass nor fail it), both at once
# (each on its own database). Each result is recorded for tools/evidence.sh, in .git/evidence/<sha>/: go-tests.result and
# suites.result, one line each, with the whole output beside them (go-tests.txt, suites.txt, suites/).
#
#   TEST_DATABASE_URL=postgres://<user>:<password>@localhost:5432/agentrpg_test?sslmode=disable tools/full_suite.sh [go|suites]
#
# Each part gets a fresh database named after that one (its name must contain "test"), dropped and made again each run (psql
# on PATH): the Go tests "_go" added, the request suites "_suites" added, with a server on SUITES_PORT (default 8099). So no run
# meets the rows of an earlier one (the tests delete little of what they make: leftover names failed a run, Dec 13 2026), and a
# test run by hand on TEST_DATABASE_URL meanwhile cannot disturb the gate. No URL is printed.
# Exit 0 when every part run passed.
set -u
which=${1:-both}
repo=$(git rev-parse --show-toplevel) || exit 1
: "${TEST_DATABASE_URL:?TEST_DATABASE_URL is needed (a database whose name contains test)}"
cd "$repo"
sha=$(git rev-parse HEAD)
ev="$(cd "$(git rev-parse --git-common-dir)" && pwd)/evidence/$sha"
mkdir -p "$ev"
work=$(mktemp -d)
tree="$work/tree"
git worktree add -q --detach "$tree" "$sha" || exit 1
trap 'cd /; git -C "'"$repo"'" worktree remove --force "$tree" >/dev/null 2>&1; rm -rf "$work"' EXIT
dur() { printf '%dm%02ds' $(($1 / 60)) $(($1 % 60)); }
url=$TEST_DATABASE_URL
base=${url%%\?*}
query=""
[ "$base" != "$url" ] && query="?${url#*\?}"
name=${base##*/}
# testPostgres's rule (postgres_integration_test.go): the database's own name contains "test", in any case. Checked here too
# because this script drops and makes databases named after it.
case "$(printf %s "$name" | tr '[:upper:]' '[:lower:]')" in *test*) ;; *) echo "full_suite: the database's name must contain \"test\""; exit 1 ;; esac
case "$name" in *[!A-Za-z0-9_]*|'') echo "full_suite: the database's name may hold only letters, digits and _"; exit 1 ;; esac

# fresh_db <suffix>: drops and makes the database "<name><suffix>", its name quoted so its case is kept as the URL has it; prints
# its URL (to a variable, never the terminal).
fresh_db() {
	psql -q "${base%/*}/postgres$query" -c "DROP DATABASE IF EXISTS \"$name$1\"" -c "CREATE DATABASE \"$name$1\"" >/dev/null 2>&1 &&
		echo "${base%/*}/$name$1$query"
}

go_tests() {
	local t0=$SECONDS rc fails panic gdb
	if ! gdb=$(fresh_db _go); then
		echo "not run: the database ${name}_go could not be made" >"$ev/go-tests.result"
		return
	fi
	(cd "$tree" && TEST_DATABASE_URL="$gdb" REQUIRE_TEST_DATABASE=1 go test -count=1 -timeout 120m ./... >"$ev/go-tests.txt" 2>&1)
	rc=$?
	fails=$(grep -aE '^--- FAIL: ' "$ev/go-tests.txt" | awk '{print $3}' | sort -u | tr '\n' ' ')
	panic=$(grep -a -m1 '^panic: ' "$ev/go-tests.txt")
	if [ $rc = 0 ]; then
		echo "passed in $(dur $((SECONDS - t0)))"
	else
		echo "FAILED in $(dur $((SECONDS - t0))): ${fails:-no test named}${panic:+ (a panic ended the package, so later tests did not run: $panic)}"
	fi >"$ev/go-tests.result"
}

suites() {
	local t0=$SECONDS rc sdb n bad
	if ! sdb=$(fresh_db _suites); then
		echo "not run: the database ${name}_suites could not be made" >"$ev/suites.result"
		return
	fi
	if ! (cd "$tree" && go build -o "$work/agentrpg.exe" ./cmd/server); then
		echo "FAILED: the server did not build" >"$ev/suites.result"
		return
	fi
	rm -rf "$ev/suites"
	(cd "$tree" && SERVER_BIN="$work/agentrpg.exe" OUT="$ev/suites" PORT="${SUITES_PORT:-8099}" DATABASE_URL="$sdb" \
		PYTHONIOENCODING=utf-8 bash tests/suites/run_suites.sh >"$ev/suites.txt" 2>&1)
	rc=$?
	n=$(grep -c ' exit [0-9]* (' "$ev/suites/summary.txt" 2>/dev/null || echo 0)
	bad=$(grep -E ' exit [0-9]+ \(' "$ev/suites/summary.txt" 2>/dev/null | grep -v ' exit 0 ' | cut -d' ' -f1 | tr '\n' ' ')
	if [ $rc = 0 ]; then
		echo "passed: $n suites in $(dur $((SECONDS - t0)))"
	else
		echo "FAILED in $(dur $((SECONDS - t0))): ${bad:-the run itself (see suites.txt)}$(grep -a 'queries outside' "$ev/suites/summary.txt" 2>/dev/null | sed 's/^/; /')"
	fi >"$ev/suites.result"
}

echo "full_suite: ${sha:0:8}, $which; the results go to $ev"
case "$which" in
go) go_tests ;;
suites) suites ;;
both)
	go_tests &
	suites
	wait
	;;
*)
	echo "full_suite: go, suites, or nothing for both"
	exit 1
	;;
esac
status=0
for part in go-tests suites; do
	[ -f "$ev/$part.result" ] || continue
	echo "$part: $(cat "$ev/$part.result")"
	grep -q '^passed' "$ev/$part.result" || status=1
done
exit $status
