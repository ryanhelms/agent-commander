#!/usr/bin/env python3
"""Check that a Git commit has exactly the expected ordered merge parents.

All three inputs must be full object IDs in the repository's object format.
All three commits must be available, and Git's parsed parent list must agree
with the stored header. The candidate commit object may be at most 1 MiB.
Object reads require a Git version that supports --no-lazy-fetch.
This check does not establish that the supplied base is current, that any CI
ran on the candidate, or that branch protection prevents a later change.
"""

import argparse
import os
import re
import subprocess
import sys


class VerificationError(Exception):
    """A supplied identity or its Git object cannot be verified."""


def verify(repo, candidate, base, head):
    if not os.fspath(repo):
        raise VerificationError("repository path is required")
    # Do not let inherited Git variables redirect object lookup or enable
    # replacement objects. Missing promisor objects must not trigger a fetch.
    # Repository configuration is still Git's own.
    env = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
    env["GIT_CONFIG_NOSYSTEM"] = "1"
    env["GIT_CONFIG_GLOBAL"] = os.devnull
    env["GIT_NO_LAZY_FETCH"] = "1"

    def git(*args):
        try:
            result = subprocess.run(
                ["git", "--no-lazy-fetch", "--no-replace-objects", "-C", os.fspath(repo), *args],
                env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                check=True, timeout=10,
            )
        except (OSError, subprocess.SubprocessError) as error:
            raise VerificationError("Git could not read the requested objects") from error
        return result.stdout

    object_format = git("rev-parse", "--show-object-format").strip()
    length = {b"sha1": 40, b"sha256": 64}.get(object_format)
    if length is None:
        raise VerificationError("unsupported Git object format")
    pattern = re.compile(r"[0-9a-f]{%d}\Z" % length)
    for name, value in (("candidate", candidate), ("base", base), ("head", head)):
        if not isinstance(value, str) or not pattern.fullmatch(value):
            raise VerificationError(f"{name} must be a full lowercase {object_format.decode()} object ID")
    if len({candidate, base, head}) != 3:
        raise VerificationError("candidate, base, and head must be distinct")
    for name, value in (("candidate", candidate), ("base", base), ("head", head)):
        if git("cat-file", "-t", value).strip() != b"commit":
            raise VerificationError(f"{name} must identify a commit")

    # Bound raw output before reading the commit. Read its stored header, not
    # a revision walk, so shallow history or grafts cannot hide parent lines.
    size_raw = git("cat-file", "-s", candidate).strip()
    if not size_raw.isdigit() or int(size_raw) > 1 << 20:
        raise VerificationError("candidate commit is too large or invalid")
    data = git("cat-file", "commit", candidate)
    header, separator, _ = data.partition(b"\n\n")
    if not separator:
        raise VerificationError("candidate commit header is invalid")
    parents = []
    for line in header.split(b"\n"):
        if line == b"parent" or (line.startswith(b"parent") and line[6:7] in (b"\t", b"\r", b"\v", b"\f")):
            raise VerificationError("candidate commit has an invalid parent header")
        if line.startswith(b"parent "):
            parents.append(line[7:])
    if parents != [base.encode("ascii"), head.encode("ascii")]:
        raise VerificationError("candidate does not have the expected ordered base and head parents")
    # A malformed commit can contain parent-looking lines that Git does not
    # parse as parents. Require Git's own view to agree with the stored header.
    parsed = git("show", "--no-show-signature", "--no-notes", "-s", "--format=%P", candidate).strip()
    if parsed != f"{base} {head}".encode("ascii"):
        raise VerificationError("Git does not recognize the expected merge parents")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo", required=True, help="repository containing all three commit objects")
    parser.add_argument("--candidate", required=True, help="full object ID of the merge candidate")
    parser.add_argument("--base", required=True, help="full expected first-parent object ID")
    parser.add_argument("--head", required=True, help="full expected second-parent object ID")
    args = parser.parse_args(argv)
    try:
        verify(args.repo, args.candidate, args.base, args.head)
    except VerificationError as error:
        print(f"merge candidate rejected: {error}", file=sys.stderr)
        return 1
    print("merge candidate parents match")
    return 0


if __name__ == "__main__":
    sys.exit(main())
