import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


SCRIPT = Path(__file__).with_name("verify-merge-candidate.py")


class MergeCandidateTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="merge-candidate-")
        self.addCleanup(self.temp.cleanup)
        self.repo = Path(self.temp.name)
        self.env = {k: v for k, v in os.environ.items() if not k.startswith("GIT_")}
        self.env.update({"GIT_CONFIG_NOSYSTEM": "1", "GIT_CONFIG_GLOBAL": os.devnull})
        self.git("init", "-q")
        self.git("config", "user.name", "Commander Test")
        self.git("config", "user.email", "test@example.test")
        self.git("config", "commit.gpgsign", "false")
        self.git("config", "core.hooksPath", os.devnull)
        self.git("commit", "--allow-empty", "--no-gpg-sign", "-m", "base")
        self.base = self.git("rev-parse", "HEAD")
        self.tree = self.git("rev-parse", "HEAD^{tree}")
        self.head = self.commit("head", self.base)
        self.other = self.commit("other", self.base)
        self.merge = self.commit("merge", self.base, self.head)

    def git(self, *args):
        return subprocess.run(["git", "-C", str(self.repo), *args], check=True,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                              stdin=subprocess.DEVNULL, env=self.env, text=True).stdout.strip()

    def commit(self, message, *parents):
        args = ["commit-tree", self.tree, "-m", message]
        for parent in parents:
            args.extend(["-p", parent])
        return self.git(*args)

    def check(self, candidate=None, base=None, head=None, env=None):
        args = [sys.executable, str(SCRIPT), "--repo", str(self.repo),
                "--candidate", self.merge if candidate is None else candidate,
                "--base", self.base if base is None else base,
                "--head", self.head if head is None else head]
        return subprocess.run(args, env=env or self.env, capture_output=True, text=True)

    def test_accepts_only_the_expected_ordered_merge(self):
        result = self.check()
        self.assertEqual(result.returncode, 0, result.stderr)
        for case in (
            {"base": self.head, "head": self.base},
            {"base": self.other},
            {"head": self.other},
            {"candidate": self.head},
            {"candidate": self.commit("octopus", self.base, self.head, self.other)},
            {"candidate": self.commit("root")},
        ):
            with self.subTest(case=case):
                self.assertNotEqual(self.check(**case).returncode, 0)

    def test_rejects_invalid_missing_and_non_commit_ids(self):
        blob = self.git("hash-object", "-w", "--stdin")
        # hash-object --stdin receives an empty input on this subprocess.
        missing = "f" * len(self.base)
        for value in ("", "HEAD", self.base[:12], self.base.upper(), "-" + self.base,
                      self.base + "0", missing, blob):
            for field in ("candidate", "base", "head"):
                with self.subTest(field=field, value=value):
                    self.assertNotEqual(self.check(**{field: value}).returncode, 0)
        self.assertNotEqual(self.check(head=self.base).returncode, 0)

    def test_requires_arguments_and_a_repository(self):
        result = subprocess.run([sys.executable, str(SCRIPT)], capture_output=True, text=True)
        self.assertNotEqual(result.returncode, 0)
        args = [sys.executable, str(SCRIPT), "--repo", str(self.repo / "missing"),
                "--candidate", self.merge, "--base", self.base, "--head", self.head]
        self.assertNotEqual(subprocess.run(args, capture_output=True, text=True).returncode, 0)

    def test_ignores_git_replacements_and_inherited_git_directory(self):
        wrong = self.commit("wrong", self.base, self.other)
        self.git("replace", self.merge, wrong)
        env = dict(self.env, GIT_DIR=str(self.repo / "missing"), GIT_REPLACE_REF_BASE="refs/replace/")
        result = self.check(env=env)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertNotEqual(self.check(head=self.other, env=env).returncode, 0)

    def test_missing_promisor_object_does_not_trigger_lazy_fetch(self):
        marker = self.repo / "ssh-attempted"
        fake_ssh = self.repo / "fake-ssh"
        fake_ssh.write_text('#!/bin/sh\nprintf attempted >> "$AC_FAKE_SSH_MARKER"\nexit 1\n')
        fake_ssh.chmod(0o755)
        self.git("config", "extensions.partialClone", "origin")
        self.git("config", "remote.origin.promisor", "true")
        self.git("config", "remote.origin.partialclonefilter", "blob:none")
        self.git("config", "remote.origin.url", "ssh://fixture.invalid/repo")
        self.git("config", "core.sshCommand", str(fake_ssh))
        env = dict(self.env, AC_FAKE_SSH_MARKER=str(marker))
        missing = "f" * len(self.base)

        # Establish that this repository would try the local fake transport
        # on a missing object; it never reaches a real network endpoint.
        control = subprocess.run(["git", "-C", str(self.repo), "cat-file", "-t", missing],
                                 env=env, capture_output=True, text=True, timeout=10)
        self.assertNotEqual(control.returncode, 0)
        self.assertTrue(marker.exists(), "fixture did not attempt lazy fetching")
        marker.unlink()

        # Even an inherited value requesting lazy fetching cannot override
        # the verifier's fail-closed Git subprocess environment.
        result = self.check(candidate=missing, env=dict(env, GIT_NO_LAZY_FETCH="0"))
        self.assertNotEqual(result.returncode, 0)
        self.assertFalse(marker.exists(), "verifier attempted a lazy fetch")

    def test_unsupported_no_lazy_fetch_option_fails_closed(self):
        fake_dir = self.repo / "fake-bin"
        fake_dir.mkdir()
        arguments = self.repo / "fake-git-arguments"
        fetch_setting = self.repo / "fake-git-setting"
        fake_git = fake_dir / "git"
        fake_git.write_text(
            '#!/bin/sh\nprintf "%s\\n" "$@" > "$AC_FAKE_GIT_ARGS"\n'
            'printf "%s\\n" "$GIT_NO_LAZY_FETCH" > "$AC_FAKE_GIT_SETTING"\nexit 129\n'
        )
        fake_git.chmod(0o755)
        env = dict(self.env, PATH=str(fake_dir) + os.pathsep + self.env.get("PATH", ""),
                   AC_FAKE_GIT_ARGS=str(arguments), AC_FAKE_GIT_SETTING=str(fetch_setting),
                   GIT_NO_LAZY_FETCH="0")
        result = self.check(env=env)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("Git could not read", result.stderr)
        self.assertEqual(arguments.read_text().splitlines()[0], "--no-lazy-fetch")
        self.assertEqual(fetch_setting.read_text().strip(), "1")

    def test_rejects_malformed_parent_header_and_oversized_commit(self):
        for raw in (
            f"tree {self.tree}\nparent {self.base}\nparent {self.head}\nparent\n\nmessage\n",
            f"parent {self.base}\nparent {self.head}\n\nmissing tree\n",
            f"tree {self.tree}\nauthor X <x@x> 0 +0000\nparent {self.base}\nparent {self.head}\n"
            "committer X <x@x> 0 +0000\n\nnon-parent header position\n",
        ):
            malformed = subprocess.run(
                ["git", "-C", str(self.repo), "hash-object", "--literally", "-t", "commit", "-w", "--stdin"],
                input=raw, env=self.env, capture_output=True, text=True, check=True,
            ).stdout.strip()
            self.assertNotEqual(self.check(candidate=malformed).returncode, 0)
        oversized = subprocess.run(
            ["git", "-C", str(self.repo), "commit-tree", self.tree, "-p", self.base, "-p", self.head],
            input="x" * (1 << 20), env=self.env, capture_output=True, text=True, check=True,
        ).stdout.strip()
        result = self.check(candidate=oversized)
        self.assertNotEqual(result.returncode, 0)
        self.assertIn("too large", result.stderr)

    def test_sha256_repository_when_supported(self):
        with tempfile.TemporaryDirectory(prefix="merge-candidate-sha256-") as path:
            def git(*args):
                return subprocess.run(["git", "-C", path, *args], check=True,
                                      stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                                      stderr=subprocess.PIPE, env=self.env, text=True).stdout.strip()
            try:
                git("init", "-q", "--object-format=sha256")
            except subprocess.CalledProcessError:
                self.skipTest("installed Git does not support SHA-256 repositories")
            git("config", "user.name", "Commander Test")
            git("config", "user.email", "test@example.test")
            git("config", "commit.gpgsign", "false")
            git("config", "core.hooksPath", os.devnull)
            git("commit", "--allow-empty", "--no-gpg-sign", "-m", "base")
            base = git("rev-parse", "HEAD")
            tree = git("rev-parse", "HEAD^{tree}")
            head = git("commit-tree", tree, "-p", base, "-m", "head")
            candidate = git("commit-tree", tree, "-p", base, "-p", head, "-m", "merge")
            result = subprocess.run([sys.executable, str(SCRIPT), "--repo", path, "--candidate", candidate,
                                     "--base", base, "--head", head], capture_output=True, text=True, env=self.env)
            self.assertEqual(len(candidate), 64)
            self.assertEqual(result.returncode, 0, result.stderr)


if __name__ == "__main__":
    unittest.main()
