#!/usr/bin/env python3
"""Check whether the current develop branch can take another fast-path merge."""

import json
import subprocess
import sys


INTEGRATION_REF = "refs/heads/develop"
LOCAL_INTEGRATION_REF = "refs/remotes/origin/develop"
MAX_UNVERIFIED_MERGES = 4
COALESCED = "cancelled"
REQUIRED_JOBS = {
    "Test Go and build Linux downloads",
    "Test Swift and build the universal Mac app",
}


def output(*args):
    return subprocess.check_output(args, text=True).strip()


def is_ancestor(candidate, base):
    result = subprocess.run(["git", "merge-base", "--is-ancestor", candidate, base], check=False)
    if result.returncode > 1:
        raise subprocess.CalledProcessError(result.returncode, result.args)
    return result.returncode == 0


def latest_verified_run(runs, belongs_to_base):
    for run in sorted(runs, key=lambda run: run["createdAt"], reverse=True):
        if run["status"] != "completed" or run["conclusion"] == COALESCED:
            continue
        if not belongs_to_base(run["headSha"]):
            continue
        if run["conclusion"] != "success":
            raise ValueError(f'Develop CI {run["conclusion"]}: {run["url"]}')
        return run
    raise ValueError("No completed successful develop CI baseline was found.")


def verify_full_suites(jobs):
    passed = {job["name"] for job in jobs if job["conclusion"] == "success"}
    missing = REQUIRED_JOBS - passed
    if missing:
        raise ValueError(f"Develop baseline lacks passing required jobs: {', '.join(sorted(missing))}.")


def verify_queue_depth(count):
    if count >= MAX_UNVERIFIED_MERGES:
        raise ValueError(
            f"Develop has {count} merges awaiting full CI. "
            f"Wait for a green run before adding another (limit {MAX_UNVERIFIED_MERGES})."
        )


def main():
    try:
        remote = output("git", "ls-remote", "--exit-code", "origin", INTEGRATION_REF).split()
        base = output("git", "rev-parse", LOCAL_INTEGRATION_REF)
        if remote != [base, INTEGRATION_REF]:
            raise ValueError("Fetch current origin/develop before checking the merge gate.")
        runs = json.loads(output(
            "gh", "run", "list", "--workflow", "build.yml", "--branch", "develop",
            "--event", "push", "--limit", "30", "--json", "databaseId,headSha,status,conclusion,url,createdAt",
        ))
        baseline = latest_verified_run(runs, lambda revision: is_ancestor(revision, base))
        run = json.loads(output("gh", "run", "view", str(baseline["databaseId"]), "--json", "jobs"))
        verify_full_suites(run["jobs"])
        count = int(output("git", "rev-list", "--first-parent", "--count", f'{baseline["headSha"]}..{base}'))
        verify_queue_depth(count)
    except (OSError, ValueError, KeyError, subprocess.CalledProcessError) as error:
        print(f"Fast develop merge is unavailable. {error}", file=sys.stderr)
        return 1
    print(f'Develop {base} is eligible: {count} merges after green run {baseline["url"]}')
    return 0


if __name__ == "__main__":
    sys.exit(main())
