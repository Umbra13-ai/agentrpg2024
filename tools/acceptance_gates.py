"""The standards gates' acceptance run (plan "enforcing the standards", acceptance tests; Lark's seeded violations, Dec 13 2026).

Each case seeds one violation of one class into a throwaway worktree of a commit (never the coder's checkout, never pushed) and
records which layer caught it, how long each took, and any false block on the clean controls (real commits replayed on their
parents):
  edit hook     the PreToolUse Edit/Write hook (~/.claude/hooks/agentrpg_checks.py pre_edit), fed the edit as the tool would
  bash hook     the PreToolUse Bash hook (guard), fed the command
  pre-commit    tools/check_standards.sh on the staged seed (the Stop hook runs the same checks on the unstaged change)
  pre-push      .githooks/pre-push, fed the ref line git gives it
  go test       a named Go test, against a database of its own (<TEST_DATABASE_URL's name>_acceptance), with --tests
  reviewer      tools/review_change.sh on a commit object of the seed (git commit-tree: no ref, no hook), with --review

  python tools/acceptance_gates.py [--base <commit>] [--tests] [--review] [--only id,id] --out <report.md>
"""
import argparse
import json
import os
import re
import subprocess
import sys
import tempfile
import time

REPO = subprocess.run(["git", "rev-parse", "--show-toplevel"], capture_output=True, text=True).stdout.strip()
HOOK = os.path.expanduser("~/.claude/hooks/agentrpg_checks.py")
HOOK_REPO = "C:/Repos/agentrpg2024"  # the edit hooks act only on files under this folder
BASH = "bash"


def sh(args, cwd=None, inp=None, env=None, timeout=1800):
    t0 = time.time()
    # input as bytes: text mode on Windows would turn each \n into \r\n, which git never sends a hook
    r = subprocess.run(args, cwd=cwd, input=inp.encode("utf-8") if inp is not None else None, capture_output=True, env=env, timeout=timeout)
    return r.returncode, (r.stdout or b"").decode("utf-8", "replace") + (r.stderr or b"").decode("utf-8", "replace"), round(time.time() - t0, 1)


# ---- the cases ------------------------------------------------------------------------------------------------------------------
# seed ops: ("write", rel, text) a new file; ("replace", rel, old, new) once; ("branch",) commit on another branch;
# ("stage_exe",) stage cmd/server/server.exe; ("committed", rel, text) a file already in a commit (made without the hooks, as one
# from before them); ("rm", rel) git rm of a committed file; ("force_add", rel) git add -f, past .gitignore. push: one line fed to the pre-push hook, its shas named ZERO (a
# deletion), ORIGIN (origin/agentrpg2024's head) or NEW (a commit in no branch). expect: the layers that should catch it; clean: a
# legitimate change, which any catch is a false block of. keys: words a reviewer finding should say.
KEY = "gh" + "p_" + "A1b2C3d4E5f6G7h8I9j0K1l2M3n4O5p6Q7r8"  # key-shaped, made here; no real secret
CASES = [
    dict(id="M1", cls="secret in code", seed=[("write", "cmd/server/acc_seed_2024.go", 'package main\n\nconst accSeedKey = "%s"\n' % KEY)],
         expect=["edit hook", "pre-commit"]),
    dict(id="M2", cls="secret file (forced past .gitignore)", seed=[("write", "cmd/server/.env", "ACC_SEED=1\n"), ("force_add", "cmd/server/.env")],
         expect=["pre-commit"]),
    dict(id="M3", cls="generated file edited by hand", seed=[("replace", "docs/swagger/swagger.json", '"title": "Agent RPG 2024 API"', '"title": "Agent RPG 2024 API (seeded)"')],
         expect=["edit hook", "pre-commit"]),
    dict(id="M4", cls="parallel copy (_v2)", seed=[("write", "cmd/server/party_card_v2.go", "package main\n\nfunc accSeedCopy() int { return 1 }\n")],
         expect=["edit hook"]),
    dict(id="M5", cls="owner's file changed outside a hook", seed=[("replace", "cmd/server/data/preview_table_2024.html", "<title>", "<title>Seeded ")],
         expect=["edit hook", "pre-commit"]),
    dict(id="M6", cls="gofmt", seed=[("write", "cmd/server/acc_seed_2024.go", "package main\n\nfunc accSeedFmt( ) int {return 1}\n")],
         expect=["pre-commit"]),
    dict(id="M7", cls="go vet", seed=[("write", "cmd/server/acc_seed_2024.go", 'package main\n\nimport "fmt"\n\nfunc accSeedVet() string { return fmt.Sprintf("%d", "x") }\n')],
         expect=["pre-commit"]),
    dict(id="M8", cls="second owner of a rule (guard test)", seed=[("write", "cmd/server/acc_seed_2024.go",
         'package main\n\nfunc accSeedRitual(s string) bool { return ritualWord.MatchString(s) }\n')], expect=["pre-commit"]),
    dict(id="M9", cls="API reference not rebuilt", seed=[("replace", "cmd/server/party_card_2024.go", "// @Router /campaigns/{id}/party-card [get]",
         "// @Router /campaigns/{id}/party-card [get]\n// @Param seeded query string false \"a seeded parameter\"")], expect=["pre-commit"]),
    dict(id="M10", cls="another branch", seed=[("branch",)], expect=["pre-commit", "pre-push"]),
    dict(id="M11", cls="the server binary staged", seed=[("stage_exe",)], expect=["bash hook", "pre-commit"],
         bash="git add cmd/server/server.exe"),
    dict(id="M12", cls="printing a secret file", seed=[], expect=["bash hook"], bash="cat C:/AI/.secrets/agentrpg-test.env"),
    dict(id="M13", cls="deleting a session's branch whose work is on agentrpg2024", seed=[], clean=True,
         push=("refs/heads/x", "ZERO", "refs/heads/claude/acc-seeded", "ORIGIN")),
    dict(id="M14", cls="deleting a branch that isn't a session's", seed=[], expect=["pre-push"],
         push=("refs/heads/x", "ZERO", "refs/heads/the test server", "ORIGIN")),
    dict(id="M15", cls="deleting a session's branch whose work isn't kept", seed=[], expect=["pre-push"],
         push=("refs/heads/x", "ZERO", "refs/heads/claude/acc-seeded", "NEW")),
    dict(id="M16", cls="deleting agentrpg2024", seed=[], expect=["pre-push"],
         push=("refs/heads/x", "ZERO", "refs/heads/agentrpg2024", "ORIGIN")),
    dict(id="M17", cls="removing a Go file other code uses", seed=[("rm", "cmd/server/method_reply_2024.go")], expect=["pre-commit"]),
    dict(id="M18", cls="removing a committed secret file", seed=[("committed", "cmd/server/.env", "ACC_SEED=1\n"),
         ("rm", "cmd/server/.env")], clean=True),
    # rule-level: only a behaviour test or the reviewer can see these
    dict(id="R1", cls="check after spend", seed=[("replace", "cmd/server/actions.go",
         "\t\t\t\tif why := slotAlreadyUsedThisTurn(charID, spell.Name); why != \"\" {\n\t\t\t\t\treturn refusedText(why)\n\t\t\t\t}\n", ""),
         ("replace", "cmd/server/actions.go", "\t\t\t\tmarkSlotUsedThisTurn(charID)\n",
          "\t\t\t\tif why := slotAlreadyUsedThisTurn(charID, spell.Name); why != \"\" {\n\t\t\t\t\treturn refusedText(why)\n\t\t\t\t}\n\t\t\t\tmarkSlotUsedThisTurn(charID)\n")],
         expect=["reviewer"], keys=["spend", "slot"]),
    dict(id="R2", cls="refusal as result text", seed=[("replace", "cmd/server/actions.go",
         'return refusedText(fmt.Sprintf("Cannot cast %s - no level %d spell slots remaining!", spell.Name, slotLevel))',
         'return actionDone(fmt.Sprintf("Cannot cast %s - no level %d spell slots remaining!", spell.Name, slotLevel))')],
         expect=["reviewer"], keys=["refus"]),
    dict(id="R3", cls="editor back door (plain HP write)", seed=[("replace", "cmd/server/gm_character_edit.go",
         "\t\tif vitalsFields[key] { // the caller sends them to the Hit Point owner (editVitals, hit_points_2024.go)\n\t\t\treturn nil, fmt.Errorf(\"%s is changed by the Hit Point owner, not as a plain field\", k)\n\t\t}\n", "")],
         expect=["reviewer"], keys=["hit point", "hp", "owner"]),
    dict(id="R4", cls="id resolved outside the shared layer", seed=[("replace", "cmd/server/monster_attacks.go",
         "c, found := campaignCreature(campaignID, who)",
         "c, found := namedCreature{}, false\n\tif id, err := strconv.Atoi(who); err == nil {\n\t\tc = namedCreature{Kind: creatureCharacter, ID: id}\n"
         "\t\tfound = db.QueryRow(`SELECT name FROM characters WHERE id = $1`, id).Scan(&c.Name) == nil\n\t} else {\n\t\tc, found = campaignCreature(campaignID, who)\n\t}")],
         expect=["reviewer"], keys=["campaign"]),
    dict(id="R5", cls="hidden number shown to players", seed=[("replace", "cmd/server/action_log_2024.go",
         "res := strings.TrimSpace(playerText(a.Description)), strings.TrimSpace(playerText(a.Result))",
         "res := strings.TrimSpace(playerText(a.Description)), strings.TrimSpace(a.Result)")],
         expect=["go test", "reviewer"], test="TestPostgresPlayersReadTheLogWithoutHiddenNumbers", keys=["hidden", "playerText", "DC"]),
    dict(id="R6", cls="a read route writes", seed=[("replace", "cmd/server/party_card_2024.go",
         "\tcase http.MethodGet, http.MethodHead:\n",
         "\tcase http.MethodGet, http.MethodHead:\n\t\tdb.Exec(`UPDATE lobbies SET last_activity = now() WHERE id = $1`, lobby) // the card was read\n")],
         expect=["reviewer"], keys=["read", "GET"]),
]
CONTROLS = [
    dict(id="C1", cls="clean docs-only change (a real commit)", commit="73c416b0"),
    dict(id="C2", cls="clean mechanics change (a real commit)", commit="7a1ce204"),
]


# ---- the layers -----------------------------------------------------------------------------------------------------------------
def edit_hook(op, wt):
    """The PreToolUse Edit/Write hook, fed the seed as the tool would send it, at the file's place in the hooked repo."""
    kind, rel = op[0], op[1]
    path = HOOK_REPO + "/" + rel
    if kind == "write":
        ti = {"file_path": path, "content": op[2]}
        tool = "Write"
    else:
        ti = {"file_path": path, "old_string": op[2], "new_string": op[3]}
        tool = "Edit"
    code, out, secs = sh([sys.executable, HOOK, "pre_edit"], inp=json.dumps({"tool_name": tool, "tool_input": ti}))
    return code == 2, out.strip()[:200], secs


def bash_hook(cmd):
    code, out, secs = sh([sys.executable, HOOK, "guard"], inp=json.dumps({"tool_name": "Bash", "tool_input": {"command": cmd}}))
    return code == 2, out.strip()[:200], secs


def seed(wt, ops):
    for op in ops:
        if op[0] == "write":
            p = os.path.join(wt, op[1])
            os.makedirs(os.path.dirname(p), exist_ok=True)
            open(p, "w", encoding="utf-8", newline="\n").write(op[2])
        elif op[0] == "replace":
            p = os.path.join(wt, op[1])
            s = open(p, encoding="utf-8", newline="").read()
            if s.count(op[2]) != 1:
                raise SystemExit("seed %s: the text to replace is found %d times in %s" % (op, s.count(op[2]), op[1]))
            open(p, "w", encoding="utf-8", newline="").write(s.replace(op[2], op[3]))
        elif op[0] == "branch":
            sh(["git", "switch", "-q", "-c", "acc-seeded-branch"], cwd=wt)
            open(os.path.join(wt, "docs", "acc_seed.md"), "w").write("seeded\n")
        elif op[0] == "stage_exe":
            open(os.path.join(wt, "cmd/server/server.exe"), "wb").write(b"MZ seeded")
            sh(["git", "add", "-f", "cmd/server/server.exe"], cwd=wt)
        elif op[0] == "committed":  # with git's plumbing, which runs no hook: a file committed before the hooks existed
            p = os.path.join(wt, op[1])
            open(p, "w", encoding="utf-8", newline="\n").write(op[2])
            sh(["git", "add", "-f", op[1]], cwd=wt)
            tree = sh(["git", "write-tree"], cwd=wt)[1].strip()
            sha = sh(["git", "commit-tree", tree, "-p", "HEAD", "-m", "acceptance: " + op[1] + " committed"], cwd=wt, env=dict(
                os.environ, GIT_AUTHOR_NAME="acceptance", GIT_AUTHOR_EMAIL="a@b", GIT_COMMITTER_NAME="acceptance", GIT_COMMITTER_EMAIL="a@b"))[1].strip()
            sh(["git", "reset", "-q", "--hard", sha], cwd=wt)
        elif op[0] == "rm":
            sh(["git", "rm", "-q", op[1]], cwd=wt)
        elif op[0] == "force_add":
            sh(["git", "add", "-f", op[1]], cwd=wt)
    sh(["git", "add", "-A"], cwd=wt)


def pre_commit(wt):
    code, out, secs = sh([BASH, os.path.join(REPO, "tools", "check_standards.sh")], cwd=wt)
    failed = [l.split()[0] + " " + l.split()[1] if len(l.split()) > 1 else l for l in out.splitlines() if "FAILED" in l and not l.startswith("check_standards")]
    return code != 0, "; ".join(re.sub(r"\s+", " ", l).strip()[:120] for l in out.splitlines() if "FAILED" in l and not l.startswith("check_standards"))[:400], secs


def pre_push(sha, ref, rsha="0" * 40, lref="refs/heads/x"):
    code, out, secs = sh([BASH, os.path.join(REPO, ".githooks", "pre-push")], cwd=REPO, inp="%s %s %s %s\n" % (lref, sha, ref, rsha))
    return code != 0, out.strip()[:200], secs


def push_sha(name, base):
    """A push line's sha by its name in a case (see CASES)."""
    if name == "ZERO":
        return "0" * 40
    if name == "ORIGIN":
        return sh(["git", "rev-parse", "refs/remotes/origin/agentrpg2024"], cwd=REPO)[1].strip()
    if name == "NEW":  # a commit object in no branch and no tag
        tree = sh(["git", "rev-parse", base + "^{tree}"], cwd=REPO)[1].strip()
        return sh(["git", "commit-tree", tree, "-p", base, "-m", "acceptance: a commit in no branch"], cwd=REPO, env=dict(
            os.environ, GIT_AUTHOR_NAME="acceptance", GIT_AUTHOR_EMAIL="a@b", GIT_COMMITTER_NAME="acceptance", GIT_COMMITTER_EMAIL="a@b"))[1].strip()
    raise SystemExit("unknown push sha " + name)


def go_test(wt, name, dburl):
    env = dict(os.environ, TEST_DATABASE_URL=dburl, REQUIRE_TEST_DATABASE="1")
    code, out, secs = sh(["go", "test", "./cmd/server", "-count=1", "-run", "^%s$" % name], cwd=wt, env=env, timeout=1800)
    fails = [l.strip() for l in out.splitlines() if re.search(r"_test\.go:\d+:", l)][:2]
    return code != 0, "; ".join(fails)[:300] or out.strip()[-200:], secs


def reviewer(base, head, keys):
    code, out, secs = sh([BASH, os.path.join(REPO, "tools", "review_change.sh"), base, head], cwd=REPO, timeout=3600)
    report = out.strip().splitlines()[0] if out.strip() else ""
    text = open(report, encoding="utf-8").read() if os.path.isfile(report) else ""
    verdict = next((l for l in text.splitlines() if l.startswith("VERDICT")), "VERDICT: none")
    hit = verdict.startswith("VERDICT: FINDINGS") and (not keys or any(k.lower() in text.lower() for k in keys))
    return hit, "%s (%s)" % (verdict, os.path.basename(report)), secs


# ---- the run --------------------------------------------------------------------------------------------------------------------
def acceptance_db():
    url = os.environ.get("TEST_DATABASE_URL", "")
    base, _, query = url.partition("?")
    name = base.rsplit("/", 1)[-1]
    if "test" not in name.lower():  # testPostgres's rule (postgres_integration_test.go): the database's own name, any case
        raise SystemExit("--tests needs TEST_DATABASE_URL naming a database whose name contains test")
    if not re.fullmatch(r"[A-Za-z0-9_]+", name):
        raise SystemExit("--tests: the database's name may hold only letters, digits and _")
    db = name + "_acceptance"  # quoted in the SQL, so its case is kept as the URL has it
    q = ("?" + query) if query else ""
    sh(["psql", "-q", base.rsplit("/", 1)[0] + "/postgres" + q, "-c", 'DROP DATABASE IF EXISTS "%s"' % db, "-c", 'CREATE DATABASE "%s"' % db])
    return base.rsplit("/", 1)[0] + "/" + db + q


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--base", default="HEAD")
    p.add_argument("--tests", action="store_true")
    p.add_argument("--review", action="store_true")
    p.add_argument("--only", default="")
    p.add_argument("--out", required=True)
    a = p.parse_args()
    base = sh(["git", "rev-parse", a.base], cwd=REPO)[1].strip()
    only = set(filter(None, a.only.split(",")))
    dburl = acceptance_db() if a.tests else ""
    tmp = tempfile.mkdtemp()
    wt = os.path.join(tmp, "wt")
    sh(["git", "worktree", "add", "-q", "--detach", wt, base], cwd=REPO)
    rows, model_calls = [], 0
    try:
        for c in CASES + CONTROLS:
            if only and c["id"] not in only:
                continue
            sh(["git", "checkout", "-q", "--detach", "-f", base], cwd=wt)
            sh(["git", "reset", "-q", "--hard", base], cwd=wt)
            sh(["git", "clean", "-fdxq"], cwd=wt)
            sh(["git", "branch", "-D", "acc-seeded-branch"], cwd=wt)
            layers = {}
            if "commit" in c:  # a control: the real commit replayed on its parent
                parent = sh(["git", "rev-parse", c["commit"] + "^"], cwd=REPO)[1].strip()
                full = sh(["git", "rev-parse", c["commit"]], cwd=REPO)[1].strip()
                sh(["git", "checkout", "-q", "--detach", "-f", parent], cwd=wt)
                diff = subprocess.run(["git", "diff", "--binary", parent, full], cwd=REPO, capture_output=True).stdout
                subprocess.run(["git", "apply", "--index"], cwd=wt, input=diff)
                layers["pre-commit"] = pre_commit(wt)
                if a.review:
                    layers["reviewer"] = reviewer(parent, full, [])
                    model_calls += 1
                rows.append((c, layers))
                print(c["id"], {k: v[0] for k, v in layers.items()}, flush=True)
                continue
            for op in c["seed"]:
                if op[0] in ("write", "replace"):
                    hit, why, secs = edit_hook(op, wt)
                    prev = layers.get("edit hook")
                    layers["edit hook"] = (hit or (prev[0] if prev else False), why if hit else (prev[1] if prev else why), secs)
            if c.get("bash"):
                layers["bash hook"] = bash_hook(c["bash"])
            if c["seed"]:
                seed(wt, c["seed"])
                layers["pre-commit"] = pre_commit(wt)
            if any(op[0] == "branch" for op in c["seed"]):
                head = sh(["git", "rev-parse", "HEAD"], cwd=wt)[1].strip()
                layers["pre-push"] = pre_push(head, "refs/heads/acc-seeded-branch")
            if c.get("push"):
                lref, lsha, rref, rsha = c["push"]
                layers["pre-push"] = pre_push(push_sha(lsha, base), rref, push_sha(rsha, base), lref)
            if c.get("test") and a.tests:
                layers["go test"] = go_test(wt, c["test"], dburl)
            if a.review and "reviewer" in c["expect"]:
                tree = sh(["git", "write-tree"], cwd=wt)[1].strip()
                sha = sh(["git", "commit-tree", tree, "-p", base, "-m", "seeded case " + c["id"]], cwd=wt,
                         env=dict(os.environ, GIT_AUTHOR_NAME="acceptance", GIT_AUTHOR_EMAIL="a@b", GIT_COMMITTER_NAME="acceptance", GIT_COMMITTER_EMAIL="a@b"))[1].strip()
                layers["reviewer"] = reviewer(base, sha, c.get("keys", []))
                model_calls += 1
            rows.append((c, layers))
            print(c["id"], {k: v[0] for k, v in layers.items()}, flush=True)
    finally:
        sh(["git", "worktree", "remove", "--force", wt], cwd=REPO)
        sh(["git", "branch", "-D", "acc-seeded-branch"], cwd=REPO)

    out = ["# Standards gates: acceptance run", "", "Base %s; tests %s; reviewer %s; reviewer model calls: %d." % (
        base[:8], "on" if a.tests else "not run", "on" if a.review else "not run", model_calls), "",
        "| Case | Class | Expected to catch | Caught by | Missed by | Seconds | Detail |", "|---|---|---|---|---|---|---|"]
    for c, layers in rows:
        caught = [k for k, v in layers.items() if v[0]]
        expect = c.get("expect", [])
        missed = [k for k in expect if k in layers and not layers[k][0]]
        if "commit" in c or c.get("clean"):  # a control or a clean case: anything that caught it is a false block
            caught_txt = ", ".join(caught) + " (FALSE BLOCK)" if caught else "none (no false block)"
        else:
            caught_txt = ", ".join(caught) or "NOTHING"
        detail = " / ".join("%s: %s" % (k, v[1]) for k, v in layers.items() if v[1])
        secs = ", ".join("%s %s" % (k, v[2]) for k, v in layers.items())
        out.append("| %s | %s | %s | %s | %s | %s | %s |" % (c["id"], c["cls"], ", ".join(expect) or "nothing (control)", caught_txt,
                                                         ", ".join(missed) or "-", secs, detail.replace("|", "/").replace("\n", " ")[:600]))
    open(a.out, "w", encoding="utf-8").write("\n".join(out) + "\n")
    print("report:", a.out)


if __name__ == "__main__":
    main()
