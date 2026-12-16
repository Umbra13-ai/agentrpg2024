#!/usr/bin/env bash
# The fast standards checks (PROJECT_STANDARDS.md; plan "enforcing the standards", step 3): seconds to a few minutes, no model.
# Run by .githooks/pre-commit (every agent and harness that commits here) and by the coder's Claude Stop hook.
#   tools/check_standards.sh            the staged change (pre-commit), checked in a temporary worktree holding exactly
#                                       HEAD plus the staged change, so unstaged edits can't pass or fail it
#   tools/check_standards.sh --worktree the uncommitted change, staged or not, and new files (the Stop hook)
# Each check prints one line: passed, FAILED (with why) or not run (with why). Exit 1 when any check failed.
set -u
cd "$(git rev-parse --show-toplevel)" || exit 1
mode=${1:---staged}
failed=0
rec=$(mktemp); trap 'rm -f "$rec"' EXIT
line() { printf '%-26s %s\n' "$1" "$2" | tee -a "$rec"; }
bad() { line "$1" "FAILED: $2"; failed=1; }

if [ "$mode" = --worktree ]; then
	files=$({ git diff --name-only --diff-filter=ACMRD HEAD; git ls-files --others --exclude-standard; } | grep -v '^cmd/server/server\.exe$' | sort -u)
	kept=$({ git diff --name-only --diff-filter=ACMR HEAD; git ls-files --others --exclude-standard; } | grep -v '^cmd/server/server\.exe$' | sort -u)
	added=$({ git diff -U0 HEAD; git ls-files --others --exclude-standard -z | grep -zv '^cmd/server/server\.exe$' | xargs -0 -r cat 2>/dev/null; } | grep -a '^[^-]' || true)
else
	files=$(git diff --cached --name-only --diff-filter=ACMRD)  # a deleted file too: the build and the guards must still hold
	kept=$(git diff --cached --name-only --diff-filter=ACMR)    # what the commit holds afterwards: removing a secret file is allowed
	added=$(git diff --cached -U0 | grep -a '^+' || true)
fi
# Private words (owner, Dec 15 2026): words that must never be added to the repository. The list is kept outside the repository,
# in .git/private-words (one extended regex per line, matched case-insensitively as whole words; "exempt: <pathspec>" lines name the
# files that must quote them, such as the published-name blocklists), because the list itself is private. Read here, before a
# staged check moves to its own worktree. Never printed: only how many added lines match.
pw="$(git rev-parse --git-common-dir)/private-words"
privhits=-1
if [ -f "$pw" ]; then
	words=$(grep -v -e '^#' -e '^exempt:' "$pw" | grep . | paste -sd'|' -)
	mapfile -t exempt < <(grep '^exempt:' "$pw" | sed -e 's/^exempt: *//' -e 's/^/:!/')
	if [ "$mode" = --worktree ]; then
		pdiff=$({ git diff -U0 HEAD -- . "${exempt[@]}"; git ls-files --others --exclude-standard -z -- . "${exempt[@]}" | grep -zv '^cmd/server/server\.exe$' | xargs -0 -r cat 2>/dev/null | sed 's/^/+/'; })
	else
		pdiff=$(git diff --cached -U0 -- . "${exempt[@]}")
	fi
	privhits=0
	[ -n "$words" ] && privhits=$(printf '%s\n' "$pdiff" | grep -a '^+' | grep -av '^+++ ' | grep -aciwE -- "($words)" || true)
fi
gofiles=$(printf '%s\n' "$files" | grep '\.go$' || true)
# the branch is read here, before a staged check moves to its own worktree
b=$(git symbolic-ref --short -q HEAD || echo "")
if [ "$mode" != --worktree ]; then
	# A hook runs with GIT_INDEX_FILE (and maybe GIT_DIR) set for this repo; the temporary worktree must not inherit them.
	evdir="$(cd "$(git rev-parse --git-common-dir)" && pwd)/evidence"
	patch=$(mktemp); git diff --cached --binary > "$patch"
	tmp=$(mktemp -d)/check
	unset GIT_INDEX_FILE GIT_DIR GIT_WORK_TREE
	git worktree add -q --detach "$tmp" HEAD || { echo "check_standards: could not make a temporary worktree"; exit 1; }
	trap 'cd /; git -C "'"$PWD"'" worktree remove --force "$tmp" >/dev/null 2>&1; rm -f "$patch" "$rec"' EXIT
	if [ -s "$patch" ] && ! git -C "$tmp" apply --index "$patch"; then echo "check_standards: the staged change does not apply to HEAD"; exit 1; fi
	cd "$tmp" || exit 1
fi
codefiles=$(printf '%s\n' "$files" | grep -E '^(cmd|game|docs|tools)/' || true)

# 1. Branch rule (PROJECT_STANDARDS.md §7): one branch. A detached HEAD can only reach GitHub through a branch, which pre-push checks.
if [ -z "$b" ]; then line "branch rule" "passed (detached HEAD; .githooks/pre-push refuses any branch but agentrpg2024)"
elif [ "$b" = agentrpg2024 ]; then line "branch rule" passed
else bad "branch rule" "on branch $b; commit on agentrpg2024 (PROJECT_STANDARDS.md §7)"; fi

# 2. Secrets: file names that hold secrets (added, changed or renamed; never a removal), and key-shaped text in the added lines.
names=$(printf '%s\n' "$kept" | grep -iE '(^|/)(\.env(\..*)?|.*\.pem|.*\.key|.*api-key.*|.*token.*\.json|.*\.secrets/.*)$|^cmd/server/server\.exe$' || true)
keys=$(printf '%s\n' "$added" | grep -anE -- '-----BEGIN [A-Z ]*PRIVATE KEY-----|rnd_[A-Za-z0-9]{20,}|gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,}|sk-ant-[A-Za-z0-9_-]{20,}|AKIA[0-9A-Z]{16}|postgres(ql)?://[^:/@ ]+:[^@ ]+@' \
	| grep -avE 'postgres(ql)?://[^:/@ ]+:[^@ ]+@(localhost|127\.0\.0\.1|\[::1\])|postgres(ql)?://[^@ ]*\.\.\.' || true)
if [ -n "$names" ]; then bad "secret scan" "a secret or binary file is in the change: $(echo $names)"
elif [ -n "$keys" ]; then
	# never print what was found: only its first 6 characters (git diff shows where it is)
	shown=$(printf '%s\n' "$keys" | grep -aoE -- '-----BEGIN|rnd_|gh[pousr]_|github_pat_|sk-ant-|AKIA|postgres(ql)?://' | sort -u | tr '\n' ' ')
	bad "secret scan" "$(printf '%s\n' "$keys" | wc -l | tr -d ' ') added line(s) hold key-shaped text (kinds: ${shown}); find them with git diff and remove them"
else line "secret scan" passed; fi
if [ "$privhits" -lt 0 ]; then line "private words" "not run (no .git/private-words list on this computer)"
elif [ "$privhits" -gt 0 ]; then bad "private words" "$privhits added line(s) hold a word on the list in .git/private-words; find them with git diff and reword them"
else line "private words" passed; fi

# 3. gofmt on the changed Go files, and go vet.
if [ -z "$gofiles" ]; then line "gofmt" "not run (no Go file changed)"; line "go vet" "not run (no Go file changed)"
else
	existing=$(for f in $gofiles; do [ -f "$f" ] && echo "$f"; done)
	unformatted=$( [ -n "$existing" ] && gofmt -l $existing )
	if [ -n "$unformatted" ]; then bad "gofmt" "not formatted: $(echo $unformatted) (run gofmt -w)"; else line "gofmt" passed; fi
	if out=$(go vet ./cmd/server ./game 2>&1); then line "go vet" passed; else bad "go vet" "$(echo "$out" | head -5 | tr '\n' ' ')"; fi
fi

# 4. Generated files: the API reference is rebuilt from the code and must not change.
if [ -z "$codefiles" ]; then line "generated files" "not run (no code, docs or tools file changed)"
else
	gen="cmd/server/docs/swagger/swagger.json docs/swagger/swagger.json"
	before=$(git diff --stat -- $gen | tail -1)
	if ! out=$(python tools/build_swagger.py 2>&1); then bad "generated files" "tools/build_swagger.py failed: $(echo "$out" | tail -2 | tr '\n' ' ')"
	elif [ "$mode" = --worktree ]; then
		after=$(git diff --stat -- $gen | tail -1)
		if [ "$before" != "$after" ]; then bad "generated files" "the API reference was out of date; it is rebuilt now: review and commit it"; else line "generated files" passed; fi
	elif ! git diff --quiet -- $gen; then bad "generated files" "the API reference doesn't match the code: run python tools/build_swagger.py, then git add $gen"
	else line "generated files" passed; fi
fi

# 5. Guard tests (seconds once built): one owner per rule, the API shapes, the owner's file hooks, the schema steps, the generated indexes.
if [ -z "$codefiles" ]; then line "guard tests" "not run (no code, docs or tools file changed)"
else
	pat='^(TestNo|TestEvery|TestAPIShapes|TestAPIReference|TestOwnerFileChangesAreHooks|TestSchemaSteps|TestCommandIndex|TestActions|TestStart|TestActionFormNamesAnActionType|TestRequestBody)'
	if out=$(go test ./cmd/server -count=1 -run "$pat" 2>&1); then line "guard tests" passed
	else bad "guard tests" "$(echo "$out" | grep -aE -- '--- FAIL|_test.go:[0-9]+:' | head -6 | tr '\n' ' ')"; fi
fi

[ $failed = 0 ] && echo "check_standards: all run checks passed" || echo "check_standards: FAILED (see above)"
# The staged check's result, by the tree it checked (the commit's tree, once committed), for tools/evidence.sh.
if [ "$mode" != --worktree ] && tree=$(git write-tree 2>/dev/null); then
	mkdir -p "$evdir" && { date -u +%Y-%m-%dT%H:%M:%SZ; cat "$rec"; [ $failed = 0 ] && echo "result: passed" || echo "result: FAILED"; } > "$evdir/tree-$tree.txt"
fi
exit $failed
