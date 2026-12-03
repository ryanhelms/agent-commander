"""In-memory test bodies; use python3 -B or PYTHONDONTWRITEBYTECODE=1 to avoid import bytecode artifacts."""

import contextlib
import io
import os
from pathlib import Path
import stat
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import zipfile

import broker_offline


class MemoryPairOps:
    """Synthetic open descriptors; no filesystem calls or cleanup."""

    def __init__(self, data=b"anchor-linked input"):
        self.files = {"/synthetic/source": bytearray(data)}
        self.inodes = {"/synthetic/source": 10}
        self.handles = {}
        self.next_fd = 20
        self.fail_open = None
        self.fail_write = False
        self.fail_sync = False
        self.fail_close = False
        self.alias = False
        self.replaced_path = False
        self.open_calls = []
        self.closed = []

    def open(self, path, flags, mode=0o777, *, dir_fd=None):
        self.open_calls.append((path, flags, mode, dir_fd))
        if path == self.fail_open:
            raise OSError("synthetic open failure")
        if dir_fd is not None:
            if not flags & os.O_CREAT or not flags & os.O_EXCL or not flags & os.O_NOFOLLOW:
                raise AssertionError("output must be exclusive and no-follow")
            if path in self.files:
                raise FileExistsError(path)
            self.files[path] = bytearray()
            self.inodes[path] = 11 if self.alias else len(self.inodes) + 10
        elif path not in ("/synthetic/stage", "/synthetic/source"):
            raise AssertionError("unexpected path")
        fd = self.next_fd
        self.next_fd += 1
        self.handles[fd] = [path, 0]
        return fd

    def fstat(self, fd):
        name = self.handles[fd][0]
        if name == "/synthetic/stage":
            return SimpleNamespace(st_dev=1, st_ino=1, st_mode=stat.S_IFDIR | 0o700,
                                   st_uid=501, st_nlink=1, st_size=0, st_mtime_ns=1, st_ctime_ns=1)
        return SimpleNamespace(st_dev=1, st_ino=self.inodes[name], st_mode=stat.S_IFREG | 0o700,
                               st_nlink=1, st_size=len(self.files[name]), st_mtime_ns=1, st_ctime_ns=1)

    def geteuid(self):
        return 501

    def stat(self, name, *, dir_fd, follow_symlinks):
        if follow_symlinks or self.handles[dir_fd][0] != "/synthetic/stage":
            raise AssertionError("unexpected path lookup")
        fd = next(fd for fd, (path, _) in self.handles.items() if path == name)
        info = self.fstat(fd)
        if self.replaced_path:
            info.st_ino += 100
        return info

    def fchmod(self, fd, mode):
        if mode != 0o700:
            raise AssertionError("unexpected mode")

    def read(self, fd, size):
        handle = self.handles[fd]
        data = self.files[handle[0]]
        result = bytes(data[handle[1]:handle[1] + size])
        handle[1] += len(result)
        return result

    def write(self, fd, data):
        if self.fail_write:
            return 0
        # Exercise correct handling of partial writes.
        count = min(3, len(data))
        handle = self.handles[fd]
        target = self.files[handle[0]]
        target.extend(data[:count])
        handle[1] += count
        return count

    def lseek(self, fd, position, whence):
        if position != 0 or whence != os.SEEK_SET:
            raise AssertionError("unexpected seek")
        self.handles[fd][1] = 0
        return 0

    def fsync(self, fd):
        if self.fail_sync:
            raise OSError("synthetic sync failure")

    def close(self, fd):
        self.closed.append(fd)
        if self.fail_close:
            raise OSError("synthetic close failure")


class OfflineBrokerMemoryTests(unittest.TestCase):
    def test_plan_architecture_and_environment(self):
        tools = {name: "/synthetic/" + name for name in ("go", "clang", "swiftc", "sdk")}
        stage = Path("/synthetic/stage")
        for arch, expected in (("arm64", "arm64"), ("x86_64", "amd64")):
            goarch, go, swift = broker_offline.offline_commands(arch, stage, tools)
            env = broker_offline.offline_env(stage, tools, goarch)
            self.assertEqual(goarch, expected)
            self.assertIn("-buildmode=c-archive", go)
            self.assertIn("-modfile=/synthetic/stage/release.mod", go)
            self.assertIn(arch + "-apple-macosx26.0", swift)
            self.assertIn("/synthetic/sdk", swift)
            self.assertIn(str(broker_offline.ANCHOR_HEADER), swift)
            self.assertIn(str(stage / ("anchor-" + arch + ".a")), swift)
            self.assertTrue(any(path.endswith("BrokerAnchorOwner.swift") for path in swift))
            self.assertTrue(any(path.endswith("BrokerAnchorNative.swift") for path in swift))
            self.assertEqual(env["GOARCH"], expected)
            self.assertEqual(env["GOPROXY"], "file:///synthetic/stage/proxy")
            self.assertEqual(env["GOWORK"], "off")
            self.assertNotIn("HOME", env)
        with self.assertRaises(ValueError):
            broker_offline.offline_commands("other", stage, tools)
        with self.assertRaises(ValueError):
            broker_offline.offline_commands("arm64", stage, {**tools, "sdk": ""})

    def test_pin_validation_rejects_traversal_and_conflicts(self):
        digest = "h1:" + "A" * 43 + "="
        pins = broker_offline.offline_pins("example.org/module v1.0.0 " + digest)
        self.assertEqual(pins[("example.org/module", "v1.0.0", "zip")], digest)
        for line in ("../module v1.0.0 ", "example.org/../module v1.0.0 ",
                     "example.org/module v1.0.0/../../x ", "Example.org/module v1.0.0 "):
            with self.assertRaises(ValueError):
                broker_offline.offline_pins(line + digest)
        with self.assertRaises(ValueError):
            broker_offline.offline_pins("example.org/module v1.0.0 " + digest + "\n" +
                                     "example.org/module v1.0.0 h1:" + "B" * 43 + "=")

    def test_exact_architectures(self):
        broker_offline.offline_validate_archs(b"x86_64 arm64\n", ["arm64", "x86_64"])
        broker_offline.offline_validate_archs(b"arm64\n", ["arm64"])
        for raw, requested in (
            (b"", ["arm64"]),
            (b"arm64", ["arm64", "x86_64"]),
            (b"arm64 x86_64", ["arm64"]),
            (b"arm64 arm64", ["arm64"]),
            (b"arm64 powerpc", ["arm64", "x86_64"]),
            (b"arm64", ["arm64", "arm64"]),
            (b"arm64", []),
            (b"\xff", ["arm64"]),
        ):
            with self.assertRaises(ValueError):
                broker_offline.offline_validate_archs(raw, requested)

    def test_release_modfile_forbids_extra_replacements(self):
        replacement = {"Old": {"Path": "agentcommander.network/hostkit"},
                       "New": {"Path": "./multiplayer/hostkit"}}
        valid = {"Module": {"Path": "agentcommander"}, "Replace": [replacement]}
        broker_offline.offline_validate_modfile(valid)
        for invalid in ({"Module": {"Path": "other"}, "Replace": [replacement]},
                        {"Module": {"Path": "agentcommander"}, "Replace": []},
                        {"Module": {"Path": "agentcommander"}, "Replace": [replacement, replacement]},
                        {"Module": {"Path": "agentcommander"}, "Replace": [
                            {"Old": replacement["Old"], "New": {"Path": "../hostkit"}}]}):
            with self.assertRaises(ValueError):
                broker_offline.offline_validate_modfile(invalid)

    def test_archive_hash_and_invalid_paths(self):
        def zipped(name):
            buf = io.BytesIO()
            with zipfile.ZipFile(buf, "w") as archive:
                archive.writestr(name, b"content")
            return buf.getvalue()
        expected = broker_offline.offline_h1([("example.org/m@v1.0.0/file", b"content")])
        self.assertEqual(broker_offline.offline_zip_h1(zipped("example.org/m@v1.0.0/file"),
                                                     "example.org/m", "v1.0.0"), expected)
        with self.assertRaises(ValueError):
            broker_offline.offline_zip_h1(zipped("example.org/m@v1.0.0/../file"), "example.org/m", "v1.0.0")
        with self.assertRaises(ValueError):
            broker_offline.offline_h1([("same", b"a"), ("same", b"b")])

    def test_go_module_checksum_vectors(self):
        # Generated independently by Go 1.27.3 `go mod download -json` from
        # a synthetic local file proxy, with GOSUMDB=off and no network proxy.
        module = "example.org/m"
        version = "v1.0.0"
        mod = b"module example.org/m\n\ngo 1.23\n"
        zip_sum = "h1:oVcMNP3f+5ScDHYLKXWPsSFMTDvURtNoHQ+l0QfKH7k="
        mod_sum = "h1:xeXu4hy4sINfmyvHJU0uCKJdiAmUv6CVQrya8VOW4Iw="

        def archive(message):
            buf = io.BytesIO()
            with zipfile.ZipFile(buf, "w", compression=zipfile.ZIP_STORED) as output:
                output.writestr(module + "@" + version + "/go.mod", mod)
                output.writestr(module + "@" + version + "/src/message.txt", message)
            return buf.getvalue()

        self.assertEqual(broker_offline.offline_zip_h1(archive(b"hello from fixture\n"), module, version), zip_sum)
        self.assertEqual(broker_offline.offline_h1([("go.mod", mod)]), mod_sum)
        self.assertNotEqual(broker_offline.offline_zip_h1(archive(b"hello from fixturE\n"), module, version), zip_sum)
        self.assertNotEqual(broker_offline.offline_h1([("go.mod", mod + b"\n")]), mod_sum)

    def test_cli_is_offline_only(self):
        args = ["--arch", "arm64", "--offline-go", "/go", "--offline-clang", "/clang",
                "--offline-swiftc", "/swiftc", "--offline-lipo", "/lipo",
                "--offline-sdk", "/sdk", "--offline-proxy", "/proxy"]
        with patch.object(broker_offline, "offline_unsigned") as offline, \
                patch.object(broker_offline.subprocess, "run", side_effect=AssertionError("subprocess")):
            broker_offline.main(args)
            offline.assert_called_once()
            with contextlib.redirect_stderr(io.StringIO()), self.assertRaises(SystemExit):
                broker_offline.main(args + ["--install", "/app"])
            self.assertEqual(offline.call_count, 1)
        self.assertFalse(hasattr(broker_offline, "install_pair"))
        self.assertFalse(hasattr(broker_offline, "publish_pointer"))

    def test_missing_inputs_fail_before_stage_creation(self):
        args = SimpleNamespace(arch=["arm64"], offline_go=None, offline_clang=None,
                               offline_swiftc=None, offline_lipo=None, offline_sdk=None,
                               offline_proxy=[])
        with patch.object(broker_offline.os, "open", side_effect=AssertionError("stage touched")), \
                patch.object(broker_offline, "run", side_effect=AssertionError("subprocess")):
            with self.assertRaises(ValueError):
                broker_offline.offline_unsigned(args)

    def test_proxy_checks_copied_bytes(self):
        content = b"module example.org/m\n"
        pins = {("example.org/m", "v1.0.0", "mod"): broker_offline.offline_h1([("go.mod", content)])}

        class FakePath:
            def __truediv__(self, other): return self
            def joinpath(self, *parts): return self
            def mkdir(self, **kwargs): pass
            def open(self, mode):
                class Writer:
                    def __enter__(self): return self
                    def __exit__(self, *args): pass
                    def write(self, data): pass
                return Writer()
            def read_bytes(self): return b"changed after copy"

        def reader(root, parts):
            if parts[-1].endswith(".mod"):
                return content
            raise FileNotFoundError()

        with self.assertRaisesRegex(ValueError, "checksum mismatch"):
            broker_offline.offline_seed_proxy(FakePath(), pins, ["/synthetic/proxy"], reader)

    def test_role_pair_is_independent_and_checked(self):
        ops = MemoryPairOps()
        calls = []

        def execute(*args, **kwargs):
            calls.append((args, kwargs))
            return SimpleNamespace(stdout=b"x86_64 arm64\n")

        paths = broker_offline.offline_pair(Path("/synthetic/source"), Path("/synthetic/stage"),
                                           ["arm64", "x86_64"], {"lipo": "/synthetic/lipo"}, {},
                                           ops=ops, execute=execute)
        self.assertEqual(tuple(path.name for path in paths), broker_offline.PAIR_NAMES)
        self.assertEqual(ops.files[broker_offline.PAIR_NAMES[0]], ops.files["/synthetic/source"])
        self.assertEqual(ops.files[broker_offline.PAIR_NAMES[1]], ops.files["/synthetic/source"])
        self.assertNotEqual(ops.inodes[broker_offline.PAIR_NAMES[0]], ops.inodes[broker_offline.PAIR_NAMES[1]])
        self.assertEqual([call[0][-1] for call in calls], [str(path) for path in paths])
        self.assertTrue(all(call[1] & os.O_NOFOLLOW and call[1] & os.O_CLOEXEC for call in ops.open_calls))
        self.assertEqual(len(ops.closed), 4)

    def test_role_pair_size_boundaries_before_output_creation(self):
        class AcceptedSizeReachedOutput(Exception):
            pass

        class SizedOps(MemoryPairOps):
            def __init__(self, size):
                super().__init__(data=b"x")
                self.size = size

            def fstat(self, fd):
                info = super().fstat(fd)
                if self.handles[fd][0] == "/synthetic/source":
                    info.st_size = self.size
                return info

            def open(self, path, flags, mode=0o777, *, dir_fd=None):
                if dir_fd is not None:
                    raise AcceptedSizeReachedOutput()
                return super().open(path, flags, mode, dir_fd=dir_fd)

        limit = 64 * 1024 * 1024
        for size, accepted in ((0, False), (1, True), (limit - 1, True),
                               (limit, False), (limit + 1, False)):
            with self.subTest(size=size):
                ops = SizedOps(size)
                with self.assertRaises(AcceptedSizeReachedOutput if accepted else ValueError):
                    broker_offline.offline_pair(Path("/synthetic/source"), Path("/synthetic/stage"),
                                               ["arm64"], {"lipo": "/synthetic/lipo"}, {},
                                               ops=ops, execute=lambda *a, **kw: self.fail("unexpected verifier"))
                self.assertEqual(len(ops.closed), len(ops.handles))
                self.assertEqual(set(ops.files), {"/synthetic/source"})

        # The smallest valid input also completes copying and verification.
        ops = MemoryPairOps(data=b"x")
        result = broker_offline.offline_pair(
            Path("/synthetic/source"), Path("/synthetic/stage"), ["arm64"],
            {"lipo": "/synthetic/lipo"}, {}, ops=ops,
            execute=lambda *a, **kw: SimpleNamespace(stdout=b"arm64\n"))
        self.assertEqual(tuple(path.name for path in result), broker_offline.PAIR_NAMES)
        self.assertEqual([bytes(ops.files[name]) for name in broker_offline.PAIR_NAMES], [b"x", b"x"])
        self.assertEqual(len(ops.closed), len(ops.handles))

    def test_role_pair_failures_retain_and_refuse(self):
        for failure in ("source-empty", "second-open", "write", "sync", "architecture", "verify-exec",
                        "alias", "changed-copy", "replaced-path", "close"):
            with self.subTest(failure=failure):
                ops = MemoryPairOps(data=b"" if failure == "source-empty" else b"anchor-linked input")
                ops.fail_open = broker_offline.PAIR_NAMES[1] if failure == "second-open" else None
                ops.fail_write = failure == "write"
                ops.fail_sync = failure == "sync"
                ops.fail_close = failure == "close"
                ops.alias = failure == "alias"

                def execute(*args, **kwargs):
                    if failure == "verify-exec":
                        raise OSError("synthetic verifier failure")
                    if failure == "changed-copy" and args[-1].endswith(broker_offline.PAIR_NAMES[0]):
                        ops.files[broker_offline.PAIR_NAMES[0]][0] ^= 1
                    if failure == "replaced-path":
                        ops.replaced_path = True
                    return SimpleNamespace(stdout=b"arm64\n" if failure == "architecture" else b"arm64 x86_64\n")

                with self.assertRaises((OSError, ValueError)):
                    broker_offline.offline_pair(Path("/synthetic/source"), Path("/synthetic/stage"),
                                               ["arm64", "x86_64"], {"lipo": "/synthetic/lipo"}, {},
                                               ops=ops, execute=execute)
                self.assertEqual(len(ops.closed), len(ops.handles))
                if failure == "second-open":
                    self.assertIn(broker_offline.PAIR_NAMES[0], ops.files)


if __name__ == "__main__":
    unittest.main()
