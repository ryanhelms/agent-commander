"""Build an inactive broker diagnostic without invoking codesign or installation."""

import argparse
import base64
import hashlib
import io
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import uuid
import zipfile

ROOT = Path(__file__).resolve().parents[1]
SOURCES = tuple(ROOT / "cmd" / "commander-broker" / name for name in (
    "Identity.swift", "Completion.swift", "Protocol.swift", "BrokerMain.swift"))
ARCHES = ("arm64", "x86_64")

# This development build invokes no codesign, publication, installation,
# security-state or cleanup operation. A linker may still add an ad-hoc
# signature. The caller trusts the selected tools, source and same-user stage;
# a file proxy prevents Go dependency downloads, not all process network.
OFFLINE_SOURCES = SOURCES + tuple(ROOT / "cmd" / "commander-broker" / name for name in (
    "BrokerAnchorOwner.swift", "BrokerAnchorNative.swift"))
ANCHOR_HEADER = ROOT / "cmd" / "commander-broker" / "anchorbridge" / "anchor.h"
OFFLINE_TARGET = "26.0"
OFFLINE_LIMIT = 128 << 20
# Match the staged artifact guard's strict pre-sign input size bound.
OFFLINE_ROLE_INPUT_SIZE_LIMIT = 64 << 20
PAIR_NAMES = ("commander-broker", "commander-broker-client")


def offline_pins(raw):
    pins = {}
    for line in raw.splitlines():
        parts = line.split()
        if len(parts) != 3:
            raise ValueError("invalid module checksum line")
        module, version, digest = parts
        is_mod = version.endswith("/go.mod")
        if is_mod:
            version = version[:-7]
        # The development builder intentionally does not support Go's escaped
        # uppercase module paths. Never interpret checksum text as a path until
        # every component has been validated.
        if (not re.fullmatch(r"[a-z0-9._~/-]+", module) or
                any(part in ("", ".", "..") or part.startswith(".") for part in module.split("/")) or
                not re.fullmatch(r"v[0-9][A-Za-z0-9.+-]*", version) or ".." in version or
                not re.fullmatch(r"h1:[A-Za-z0-9+/]{43}=", digest)):
            raise ValueError("unsupported module checksum")
        key = (module, version, "mod" if is_mod else "zip")
        if key in pins and pins[key] != digest:
            raise ValueError("conflicting module checksums")
        pins[key] = digest
    return pins


def offline_h1(files):
    outer = hashlib.sha256()
    names = set()
    for name, content in sorted(files, key=lambda item: item[0]):
        if name in names or "\n" in name:
            raise ValueError("ambiguous module archive")
        names.add(name)
        outer.update(hashlib.sha256(content).hexdigest().encode("ascii") + b"  " + name.encode("utf-8") + b"\n")
    return "h1:" + base64.b64encode(outer.digest()).decode("ascii")


def offline_zip_h1(raw, module, version):
    with zipfile.ZipFile(io.BytesIO(raw)) as archive:
        entries = archive.infolist()
        if len(entries) > 100000 or sum(entry.file_size for entry in entries) > OFFLINE_LIMIT:
            raise ValueError("module archive exceeds limit")
        prefix = module + "@" + version + "/"
        if any(not entry.filename.startswith(prefix) or entry.is_dir() or
               any(part in ("", ".", "..") for part in entry.filename[len(prefix):].split("/"))
               for entry in entries):
            raise ValueError("invalid module archive paths")
        return offline_h1([(entry.filename, archive.read(entry)) for entry in entries])


def offline_commands(arch, stage, tools):
    goarch = {"arm64": "arm64", "x86_64": "amd64"}.get(arch)
    if not goarch or not all(tools.get(name) and os.path.isabs(tools[name]) for name in ("go", "clang", "swiftc", "sdk")):
        raise ValueError("explicit toolchain, SDK and architecture required")
    archive = stage / ("anchor-" + arch + ".a")
    output = stage / ("broker-" + arch)
    go = [tools["go"], "build", "-mod=readonly", "-modfile=" + str(stage / "release.mod"),
          "-buildmode=c-archive", "-trimpath", "-buildvcs=false", "-o", str(archive),
          "./cmd/commander-broker/anchorbridge"]
    swift = [tools["swiftc"], "-target", arch + "-apple-macosx" + OFFLINE_TARGET,
             "-sdk", tools["sdk"], "-import-objc-header", str(ANCHOR_HEADER),
             *(str(source) for source in OFFLINE_SOURCES), str(archive), "-framework", "Security", "-o", str(output)]
    return goarch, go, swift


def offline_validate_modfile(metadata):
    if metadata.get("Module", {}).get("Path") != "agentcommander":
        raise ValueError("unexpected release module")
    replacements = metadata.get("Replace") or []
    if len(replacements) != 1:
        raise ValueError("unsupported release replacements")
    old, new = replacements[0].get("Old", {}), replacements[0].get("New", {})
    if (old.get("Path") != "agentcommander.network/hostkit" or old.get("Version") or
            new.get("Path") != "./multiplayer/hostkit" or new.get("Version")):
        raise ValueError("unsupported hostkit replacement")


def offline_validate_archs(raw, requested):
    actual = raw.decode("ascii", "strict").split()
    if (not requested or len(set(requested)) != len(requested) or
            any(arch not in ARCHES for arch in requested) or not actual or
            len(set(actual)) != len(actual) or set(actual) != set(requested)):
        raise ValueError("offline diagnostic architectures do not match")


def offline_env(stage, tools, goarch):
    # Do not copy ambient environment or set HOME. Go's caches and temporary
    # locations are explicit and retained under this stage.
    return {"PATH": "/usr/bin:/bin:/usr/sbin:/sbin", "TMPDIR": str(stage / "tmp"),
            "GOTMPDIR": str(stage / "tmp"), "GOCACHE": str(stage / "gocache"),
            "GOMODCACHE": str(stage / "modules"), "CLANG_MODULE_CACHE_PATH": str(stage / "clang-cache"),
            "SDKROOT": tools["sdk"], "MACOSX_DEPLOYMENT_TARGET": OFFLINE_TARGET,
            "GOOS": "darwin", "GOARCH": goarch, "CGO_ENABLED": "1", "CC": tools["clang"],
            "GOWORK": "off", "GOENV": "off", "GOFLAGS": "", "GOTOOLCHAIN": "local",
            "GOPROXY": (stage / "proxy").as_uri(), "GOSUMDB": "off", "GONOPROXY": "none"}


def offline_read_proxy(root, parts):
    """Read one bounded regular file through no-follow directory descriptors."""
    if not os.path.isabs(root):
        raise ValueError("proxy root must be absolute")
    flags = os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC
    fd = os.open("/", flags)
    try:
        for part in (*Path(root).parts[1:], *parts[:-1]):
            if part in ("", ".", ".."):
                raise ValueError("invalid proxy path")
            next_fd = os.open(part, flags, dir_fd=fd)
            os.close(fd)
            fd = next_fd
        file_fd = os.open(parts[-1], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC, dir_fd=fd)
        try:
            info = os.fstat(file_fd)
            if not stat.S_ISREG(info.st_mode) or info.st_size > OFFLINE_LIMIT:
                raise ValueError("unsupported proxy file")
            chunks, size = [], 0
            while True:
                chunk = os.read(file_fd, min(1 << 20, OFFLINE_LIMIT + 1 - size))
                if not chunk:
                    return b"".join(chunks)
                size += len(chunk)
                if size > OFFLINE_LIMIT:
                    raise ValueError("proxy file exceeds limit")
                chunks.append(chunk)
        finally:
            os.close(file_fd)
    finally:
        os.close(fd)


def offline_seed_proxy(stage, pins, roots, reader=offline_read_proxy):
    proxy = stage / "proxy"
    total = 0
    for module, version in sorted({(m, v) for m, v, _ in pins}):
        parts = (*module.split("/"), "@v")
        destination = proxy.joinpath(*parts)
        for suffix in ("mod", "zip", "info"):
            if suffix != "info" and (module, version, suffix) not in pins:
                continue
            data = None
            for root in roots:
                try:
                    data = reader(root, (*parts, version + "." + suffix))
                    break
                except FileNotFoundError:
                    continue
            if data is None:
                continue  # Go fails offline if its actual graph needs this file.
            total += len(data)
            if total > 512 << 20 or (suffix == "info" and len(data) > 65536):
                raise ValueError("local proxy exceeds limit")
            if suffix == "info":
                info = json.loads(data)
                if not isinstance(info, dict) or info.get("Version") != version:
                    raise ValueError("invalid module version info")
            destination.mkdir(parents=True, exist_ok=True)
            target = destination / (version + "." + suffix)
            with target.open("xb") as output:
                output.write(data)
            copied = target.read_bytes()
            if suffix == "mod":
                digest = offline_h1([("go.mod", copied)])
            elif suffix == "zip":
                digest = offline_zip_h1(copied, module, version)
            else:
                if copied != data:
                    raise ValueError("module info copy changed")
                continue
            if digest != pins[(module, version, suffix)]:
                raise ValueError("module checksum mismatch")


def offline_pair(source, stage, requested, tools, env, *, ops=os, execute=None):
    """Make independent retained inputs; no signing, publication or cleanup.

    The source, stage and subprocesses are trusted against same-user mutation.
    A failure can leave either or both exclusive output files in the stage.
    """
    if execute is None:
        execute = run
    source, stage = Path(source), Path(stage)
    paths = tuple(stage / name for name in PAIR_NAMES)
    opened = []
    fds = []

    def identity(info):
        return (info.st_dev, info.st_ino)

    def metadata(info):
        return (info.st_dev, info.st_ino, info.st_mode, info.st_nlink,
                info.st_size, info.st_mtime_ns, info.st_ctime_ns)

    def read_exact(fd, size):
        chunks = []
        while size:
            chunk = ops.read(fd, size)
            if not chunk:
                break
            if len(chunk) > size:
                raise ValueError("invalid broker read")
            chunks.append(chunk)
            size -= len(chunk)
        return b"".join(chunks)

    def write_all(fd, data):
        offset = 0
        while offset < len(data):
            written = ops.write(fd, data[offset:])
            if written <= 0 or written > len(data) - offset:
                raise ValueError("incomplete broker copy")
            offset += written

    try:
        stage_fd = ops.open(str(stage), os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
        opened.append(stage_fd)
        stage_info = ops.fstat(stage_fd)
        if (not stat.S_ISDIR(stage_info.st_mode) or stage_info.st_uid != ops.geteuid() or
                stat.S_IMODE(stage_info.st_mode) != 0o700):
            raise ValueError("offline stage is not owner-private")
        source_fd = ops.open(str(source), os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC)
        opened.append(source_fd)
        fds.append(source_fd)
        source_before = ops.fstat(source_fd)
        if not stat.S_ISREG(source_before.st_mode) or not 0 < source_before.st_size < OFFLINE_ROLE_INPUT_SIZE_LIMIT:
            raise ValueError("invalid combined broker binary")
        for name in PAIR_NAMES:
            fd = ops.open(name, os.O_RDWR | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW | os.O_CLOEXEC, 0o700, dir_fd=stage_fd)
            opened.append(fd)
            fds.append(fd)
            ops.fchmod(fd, 0o700)
        initial = [ops.fstat(fd) for fd in fds]
        if (metadata(initial[0]) != metadata(source_before) or
                len({identity(info) for info in initial}) != len(initial) or
                any(not stat.S_ISREG(info.st_mode) or info.st_nlink != 1 or
                    stat.S_IMODE(info.st_mode) != 0o700 for info in initial[1:])):
            raise ValueError("broker inputs are not independent private files")
        remaining = source_before.st_size
        while remaining:
            chunk = read_exact(source_fd, min(65536, remaining))
            if not chunk:
                raise ValueError("combined broker binary was truncated")
            for fd in fds[1:]:
                write_all(fd, chunk)
            remaining -= len(chunk)
        if ops.read(source_fd, 1):
            raise ValueError("combined broker binary grew")
        for fd in fds[1:]:
            ops.fsync(fd)
        ops.fsync(stage_fd)
        for path in paths:
            result = execute(tools["lipo"], "-archs", str(path), cwd=ROOT, env=env)
            offline_validate_archs(result.stdout, requested)
        before_compare = [ops.fstat(fd) for fd in fds]
        if (metadata(before_compare[0]) != metadata(source_before) or
                any(identity(info) != identity(initial[i]) or not stat.S_ISREG(info.st_mode) or
                    info.st_nlink != 1 or stat.S_IMODE(info.st_mode) != 0o700 or
                    info.st_size != source_before.st_size for i, info in enumerate(before_compare[1:], 1))):
            raise ValueError("broker inputs changed during copy")
        for name, held in zip(PAIR_NAMES, before_compare[1:]):
            named = ops.stat(name, dir_fd=stage_fd, follow_symlinks=False)
            if not stat.S_ISREG(named.st_mode) or metadata(named) != metadata(held):
                raise ValueError("broker input path changed")
        for fd in fds:
            ops.lseek(fd, 0, os.SEEK_SET)
        remaining = source_before.st_size
        while remaining:
            size = min(65536, remaining)
            chunks = [read_exact(fd, size) for fd in fds]
            if any(len(chunk) != size for chunk in chunks) or chunks[0] != chunks[1] or chunks[0] != chunks[2]:
                raise ValueError("broker input copy differs")
            remaining -= size
        if any(ops.read(fd, 1) for fd in fds):
            raise ValueError("broker input has trailing bytes")
        if any(metadata(ops.fstat(fd)) != metadata(before) for fd, before in zip(fds, before_compare)):
            raise ValueError("broker input changed during verification")
        for name, held in zip(PAIR_NAMES, before_compare[1:]):
            if metadata(ops.stat(name, dir_fd=stage_fd, follow_symlinks=False)) != metadata(held):
                raise ValueError("broker input path changed during verification")
        return paths
    finally:
        close_failed = False
        for fd in reversed(opened):
            try:
                ops.close(fd)
            except OSError:
                close_failed = True
        if close_failed:
            raise OSError("broker input close failed")


def offline_unsigned(args):
    tools = {name: getattr(args, "offline_" + name) for name in ("go", "clang", "swiftc", "lipo", "sdk")}
    if (not args.arch or len(set(args.arch)) != len(args.arch) or
            any(not value or not os.path.isabs(value) for value in tools.values()) or
            not args.offline_proxy or any(not os.path.isabs(root) for root in args.offline_proxy)):
        raise ValueError("explicit architectures, toolchain, SDK and local proxy roots required")
    if any(not os.path.isfile(tools[name]) or not os.access(tools[name], os.X_OK)
           for name in ("go", "clang", "swiftc", "lipo")) or not os.path.isdir(tools["sdk"]):
        raise ValueError("offline toolchain or SDK unavailable")
    pins = offline_pins((ROOT / "go.sum").read_text())
    # This is a retained, non-secret developer build stage, not a private
    # security-state directory and not evidence of checkout exclusion.
    parent = os.open("/private/tmp", os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW | os.O_CLOEXEC)
    try:
        name = "commander-broker-offline-" + uuid.uuid4().hex
        os.mkdir(name, 0o700, dir_fd=parent)
    finally:
        os.close(parent)
    stage = Path("/private/tmp") / name
    print("retained build stage without explicit signing: " + str(stage), flush=True)
    for name in ("tmp", "gocache", "modules", "clang-cache", "proxy"):
        (stage / name).mkdir(mode=0o700)
    (stage / "release.mod").write_bytes((ROOT / "go.mod").read_bytes())
    (stage / "release.sum").write_bytes((ROOT / "go.sum").read_bytes())
    offline_seed_proxy(stage, pins, args.offline_proxy)
    env = offline_env(stage, tools, {"arm64": "arm64", "x86_64": "amd64"}[args.arch[0]])
    run(tools["go"], "mod", "edit", "-dropreplace=agent-acp.local/sdks/go",
        "-dropreplace=agent-acp.local/transport", str(stage / "release.mod"), cwd=ROOT, env=env)
    metadata = run(tools["go"], "mod", "edit", "-json", str(stage / "release.mod"), cwd=ROOT, env=env)
    offline_validate_modfile(json.loads(metadata.stdout))
    slices = []
    for arch in args.arch:
        goarch, go, swift = offline_commands(arch, stage, tools)
        env = offline_env(stage, tools, goarch)
        run(*go, cwd=ROOT, env=env)
        run(*swift, cwd=ROOT, env=env)
        slices.append(stage / ("broker-" + arch))
    if len(slices) > 1:
        output = stage / "broker-unsigned"
        run(tools["lipo"], "-create", *(str(path) for path in slices), "-output", str(output), cwd=ROOT, env=env)
    else:
        output = slices[0]
    result = run(tools["lipo"], "-archs", str(output), cwd=ROOT, env=env)
    offline_validate_archs(result.stdout, args.arch)
    pair = offline_pair(output, stage, args.arch, tools, env)
    print("diagnostic without explicit codesign: " + str(output), flush=True)
    for path in pair:
        print("role input without explicit codesign: " + str(path), flush=True)



def run(*args, **kwargs):
    try:
        return subprocess.run(args, check=True, stdout=subprocess.PIPE,
                              stderr=subprocess.PIPE, **kwargs)
    except (OSError, subprocess.CalledProcessError):
        raise RuntimeError("offline broker diagnostic build failed") from None


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--arch", choices=ARCHES, action="append", required=True)
    for name in ("go", "clang", "swiftc", "lipo", "sdk"):
        parser.add_argument("--offline-" + name, required=True)
    parser.add_argument("--offline-proxy", action="append", required=True)
    args = parser.parse_args(argv)
    try:
        offline_unsigned(args)
    except (OSError, UnicodeError, RuntimeError, ValueError, zipfile.BadZipFile) as exc:
        parser.exit(1, f"offline broker diagnostic unavailable: {exc}\n")


if __name__ == "__main__":
    main()
