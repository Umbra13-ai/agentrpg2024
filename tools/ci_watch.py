"""The CI watcher (plan "enforcing the standards", step 7; owner, Dec 13 2026).

GitHub CI runs after a deploy and never holds one. This script, run every few minutes, turns its result into one incident:
  - a red run on the branch's newest commit opens one alert in the coder's Asterism inbox (the jobs and steps that failed, the
    commit, the run link);
  - while it stays red, a new alert is written only when the failure materially changes (another set of failed jobs or steps);
  - after a day of continuous red it escalates once, to the escalation inbox, for the owner;
  - a green run on the newest commit closes the incident with a recovery note.
Only the run of the branch's newest commit counts: a pending or missing run changes nothing, and a late result for an older commit
can neither clear the incident nor open one.

  python tools/ci_watch.py --state <file> --inbox <folder> --escalate <folder> [--token-file <json>] [--repo owner/name]
                           [--branch agentrpg2024] [--now <ISO time, for tests>] [--runs-json <file, for tests>]
  python tools/ci_watch.py --report <sha>    one line, the CI result of that commit, and nothing else (tools/evidence.sh)
The token file is read, never printed. Exit 0 always, unless the arguments are wrong.
"""
import argparse
import datetime as dt
import json
import os
import sys
import urllib.error
import urllib.request

API = "https://api.github.com"


def token(path):
    t = json.load(open(path, encoding="utf-8"))
    return t.get("token") or t.get("key") or next(v for v in t.values() if isinstance(v, str) and len(v) > 30)


def get(url, tok):
    req = urllib.request.Request(url, headers={"Authorization": "Bearer " + tok, "Accept": "application/vnd.github+json"})
    return json.load(urllib.request.urlopen(req, timeout=60))


def observe(args):
    """The newest commit of the branch and its run, with the failed jobs and steps: {sha, run: None | {...}}."""
    if args.runs_json:  # for tests: {"sha", "run"} as seen, or {"head": sha, "runs": {sha: run}}, chosen as the live look chooses
        canned = json.load(open(args.runs_json, encoding="utf-8"))
        if "head" in canned:
            return {"sha": canned["head"], "run": canned.get("runs", {}).get(canned["head"])}
        return canned
    tok = token(args.token_file)
    head = get("%s/repos/%s/commits/%s" % (API, args.repo, args.branch), tok)["sha"]
    return {"sha": head, "run": run_of(args, tok, head)}


def run_of(args, tok, sha):
    """The CI run of one commit on the branch, with its failed jobs and steps; None when it has no run."""
    runs = get("%s/repos/%s/actions/runs?branch=%s&head_sha=%s&per_page=5" % (API, args.repo, args.branch, sha), tok)["workflow_runs"]
    if not runs:
        return None
    r = runs[0]
    failed = []
    if r.get("conclusion") == "failure":
        for j in get(r["jobs_url"], tok)["jobs"]:
            if j.get("conclusion") == "failure":
                steps = [s["name"] for s in j.get("steps", []) if s.get("conclusion") == "failure"]
                failed.append("%s: %s" % (j["name"], ", ".join(steps) or "failed"))
    return {"id": r["id"], "url": r["html_url"], "status": r["status"], "conclusion": r.get("conclusion"), "failed": sorted(failed)}


def write(folder, now, slug, text):
    name = "from-ci-watch_%s_%s.md" % (now.astimezone().strftime("%Y-%m-%d_%H%M"), slug)  # local time, like the other notes
    with open(os.path.join(folder, name), "w", encoding="utf-8", newline="\n") as f:
        f.write(text)
    return name


def step(state, seen, now, args):
    """One look: returns the new state and the alerts written (for tests)."""
    run, sha = seen.get("run"), seen["sha"]
    sent = []
    if not run or run["status"] != "completed":
        return state, sent  # pending or missing: nothing changes
    inc = state.get("incident")
    if run["conclusion"] == "success":
        if inc:
            sent.append(write(args.inbox, now, "ci-green", "From: CI watcher\nTo: the coder\nNeeds reply: no\nSubject: CI is green again on %s\n\n"
                              "The run of %s passed: %s\nThe incident opened %s is closed.\n" % (args.branch, sha[:8], run["url"], inc["opened"])))
        return {"incident": None, "last_sha": sha}, sent
    if run["conclusion"] not in ("failure", "timed_out"):
        return state, sent  # cancelled, skipped: not a result
    failed = run["failed"] or ["the run (%s)" % run["conclusion"]]
    body = "Commit: %s\nRun: %s\nFailed:\n%s\n" % (sha[:8], run["url"], "\n".join("- " + f for f in failed))
    if not inc:
        sent.append(write(args.inbox, now, "ci-red", "From: CI watcher\nTo: the coder\nNeeds reply: no (fix it)\nSubject: CI is red on %s\n\n"
                          "GitHub CI failed on the newest commit. It never holds a deploy (owner, Dec 13): fix it now.\n\n%s" % (args.branch, body)))
        return {"incident": {"opened": now.isoformat(), "failed": failed, "sha": sha, "escalated": False}, "last_sha": sha}, sent
    if failed != inc["failed"]:
        sent.append(write(args.inbox, now, "ci-red-changed", "From: CI watcher\nTo: the coder\nNeeds reply: no (fix it)\nSubject: CI is still red on %s; "
                          "the failure changed\n\nRed since %s.\n\n%s" % (args.branch, inc["opened"], body)))
        inc = dict(inc, failed=failed)
    inc = dict(inc, sha=sha)
    if not inc["escalated"] and now - dt.datetime.fromisoformat(inc["opened"]) >= dt.timedelta(days=1):
        sent.append(write(args.escalate, now, "ci-red-a-day", "From: CI watcher\nTo: the owner (through the coordinator)\nNeeds reply: yes\nSubject: Agent RPG CI "
                          "has been red for a day\n\nGitHub CI on %s has been red since %s; the coder was told at once. Owner's rule (Dec 13): a "
                          "red run still red after a day goes to you.\n\n%s" % (args.branch, inc["opened"], body)))
        inc = dict(inc, escalated=True)
    return {"incident": inc, "last_sha": sha}, sent


def main():
    p = argparse.ArgumentParser()
    p.add_argument("--state")
    p.add_argument("--inbox")
    p.add_argument("--escalate")
    p.add_argument("--report", metavar="SHA")
    p.add_argument("--token-file", default=r"C:\AI\.secrets\agentrpg-github-token.json")
    p.add_argument("--repo", default="Umbra13-ai/agentrpg2024")
    p.add_argument("--branch", default="agentrpg2024")
    p.add_argument("--now")
    p.add_argument("--runs-json")
    args = p.parse_args()
    if args.report:
        try:
            sha = args.report
            if len(sha) < 40:
                sha = get("%s/repos/%s/commits/%s" % (API, args.repo, sha), token(args.token_file))["sha"]
            r = run_of(args, token(args.token_file), sha)
        except (urllib.error.URLError, OSError, KeyError, ValueError, StopIteration) as e:
            print("unknown (GitHub could not be read: %s)" % type(e).__name__)
            return
        if r is None:
            print("no run yet")
        elif r["status"] != "completed":
            print("%s (%s)" % (r["status"].replace("_", " "), r["url"]))
        elif r["conclusion"] == "success":
            print("passed (%s)" % r["url"])
        else:
            print("%s: %s (%s)" % (r["conclusion"], "; ".join(r["failed"]) or "no job named", r["url"]))
        return
    if not (args.state and args.inbox and args.escalate):
        p.error("--state, --inbox and --escalate are needed (or --report <sha>)")
    now = dt.datetime.fromisoformat(args.now) if args.now else dt.datetime.now(dt.timezone.utc)
    state = json.load(open(args.state, encoding="utf-8")) if os.path.isfile(args.state) else {"incident": None}
    try:
        seen = observe(args)
    except (urllib.error.URLError, OSError, KeyError, ValueError) as e:
        print("ci_watch: could not read GitHub (%s); nothing changed" % type(e).__name__)
        return
    state, sent = step(state, seen, now, args)
    with open(args.state, "w", encoding="utf-8") as f:
        json.dump(state, f, indent=1)
    print("ci_watch: %s %s; wrote %s" % (seen["sha"][:8], (seen.get("run") or {}).get("conclusion") or (seen.get("run") or {}).get("status") or "no run",
                                         ", ".join(sent) or "nothing"))


if __name__ == "__main__":
    sys.exit(main())
