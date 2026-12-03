#!/usr/bin/env python3
"""Build and manage one signed, isolated debug cockpit in this checkout."""

import fcntl
import hashlib
import json
import os
from pathlib import Path
import plistlib
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time


ROOT = Path(__file__).resolve().parent.parent
QA = ROOT / "dist" / "native-qa"
APP = QA / "Agent Commander QA.app"
APP_EXECUTABLE = APP / "Contents" / "MacOS" / "AgentCommander"
SERVICE = QA / "agentctl"
STATE = QA / "state"
SOCKET = QA / "api.sock"
BUNDLE_ID = "local.agentcommander.qa"
BUILD_SETTINGS = (
    "QA_CONFIG", "QA_SIGN_IDENTITY", "QA_NETWORK_SIGN_IDENTITY",
    "QA_NETWORK_SIGN_KEYCHAIN", "QA_SDK_RELEASE", "QA_PG_FORMULA",
)
# The companion programs are Go packages. Swift presentation, fixture tests and
# design files do not enter those binaries. Unknown input paths do.
SWIFT_ONLY_ROOTS = {"Sources", "Tests", "design"}


def require_safe_qa_start():
    # The existing QA service state and signer-derived helper key are under
    # the checkout. Do not create or reuse them until placement is verified.
    raise ValueError(
        "native QA build and launch are unavailable until a safe external "
        "state and signing-metadata location is implemented; status and stop remain available"
    )


def output(*args, cwd=ROOT):
    return subprocess.check_output(args, cwd=cwd).strip()


def digest_file(path):
    if not path.is_file():
        return ""
    digest = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def record_inputs(digest, directory, *, swift_workspace=False):
    indexed = subprocess.check_output(
        ["git", "ls-files", "-z", "--cached", "--others", "--exclude-standard", "."],
        cwd=directory,
    )
    for name in sorted(set(indexed.split(b"\0")) - {b""}):
        relative = Path(os.fsdecode(name))
        if swift_workspace and (
            relative.parts[0] in SWIFT_ONLY_ROOTS
            or (len(relative.parts) == 1 and relative.suffix == ".md")
        ):
            continue
        path = directory / relative
        if path.is_dir():
            raise ValueError(f"cannot fingerprint a nested helper input checkout: {path}")
        digest.update(name + b"\0" + digest_file(path).encode() + b"\0")


def helper_key():
    digest = hashlib.sha256(b"agent-commander-native-qa-v1\0")
    digest.update(output("go", "version"))
    digest.update(output("go", "env", "-json", "GOARCH", "GOOS", "GOFLAGS", "GOEXPERIMENT",
                         "GOAMD64", "GOARM64", "CGO_ENABLED", "CC", "CXX", "CGO_CFLAGS",
                         "CGO_CPPFLAGS", "CGO_CXXFLAGS", "CGO_LDFLAGS"))
    for setting in (*BUILD_SETTINGS, "DEVELOPER_DIR", "SDKROOT", "MACOSX_DEPLOYMENT_TARGET"):
        digest.update(os.environ.get(setting, "").encode() + b"\0")

    postgres = Path(os.fsdecode(output("brew", "--prefix", os.environ["QA_PG_FORMULA"]))).resolve()
    digest.update(os.fsencode(postgres) + digest_file(postgres / "bin" / "postgres").encode())
    record_inputs(digest, ROOT, swift_workspace=True)

    sdk = os.environ.get("QA_SDK_GOWORK")
    if not sdk:
        raise ValueError("the generated SDK Go workspace is missing")
    workspace_paths = {Path(sdk).resolve()}
    relay_workspace = output("go", "env", "GOWORK", cwd=ROOT / "multiplayer")
    if relay_workspace and relay_workspace != b"off":
        workspace_paths.add(Path(os.fsdecode(relay_workspace)).resolve())

    modules = set()
    for workspace in sorted(workspace_paths):
        digest.update(workspace.read_bytes())
        config = json.loads(output("go", "work", "edit", "-json", str(workspace)))
        disk_paths = [use["DiskPath"] for use in config.get("Use") or []]
        disk_paths += [item["New"]["Path"] for item in config.get("Replace") or []
                       if not item["New"].get("Version")]
        for disk in disk_paths:
            module = (workspace.parent / disk).resolve()
            if not module.is_relative_to(ROOT):
                modules.add(module)
    for module in sorted(modules):
        digest.update(os.fsencode(module) + b"\0")
        record_inputs(digest, module)
    return digest.hexdigest()


def bundle_info(bundle):
    with (bundle / "Contents" / "Info.plist").open("rb") as stream:
        return plistlib.load(stream)


def signature_valid(bundle):
    return subprocess.run(["/usr/bin/codesign", "--verify", "--strict", "--deep", bundle],
                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0


def identity(pid):
    """Include process start time so stale PID files cannot target another process."""
    result = subprocess.run(["/bin/ps", "-ww", "-p", str(pid), "-o", "stat=,lstart=,comm="],
                            text=True, capture_output=True, env={**os.environ, "LC_ALL": "C"})
    parts = result.stdout.strip().split(None, 6)
    if result.returncode or len(parts) != 7 or parts[0].startswith("Z"):
        return None
    return {"pid": pid, "started": " ".join(parts[1:6]), "executable": parts[6]}


def process_record(name):
    return QA / f"{name}.pid.json"


def owned_process(name, executable):
    record = process_record(name)
    if not record.exists():
        return None
    saved = json.loads(record.read_text())
    current = identity(saved["pid"])
    if current != saved or saved["executable"] != str(executable):
        return None
    return current


def stop(name, executable):
    state = owned_process(name, executable)
    if state:
        try:
            os.kill(state["pid"], signal.SIGTERM)
        except ProcessLookupError:
            pass
        deadline = time.monotonic() + 8
        while owned_process(name, executable):
            if time.monotonic() >= deadline:
                raise ValueError(f"isolated QA {name} did not stop, PID {state['pid']}")
            time.sleep(0.1)
    process_record(name).unlink(missing_ok=True)


def socket_ready():
    if SOCKET.is_symlink():
        raise ValueError(f"refusing a linked QA socket: {SOCKET}")
    with socket.socket(socket.AF_UNIX) as client:
        client.settimeout(0.25)
        try:
            client.connect(str(SOCKET))
            return True
        except (FileNotFoundError, ConnectionRefusedError, TimeoutError):
            return False


def private_directory(path):
    if path.is_symlink():
        raise ValueError(f"refusing a linked isolated QA directory: {path}")
    path.mkdir(mode=0o700, exist_ok=True)
    info = path.stat()
    if info.st_uid != os.getuid() or info.st_mode & 0o077:
        raise ValueError(f"the isolated QA directory must be private to this user: {path}")


def child_environment():
    account = QA / "account"
    private_directory(account)
    private_directory(STATE)
    return {
        "PATH": "/usr/bin:/bin:/usr/sbin:/sbin",
        "HOME": str(account),
        "AGENT_COMMANDER_HOME": str(STATE),
        "AGENT_COMMANDER_SOCKET": str(SOCKET),
        "AGENT_COMMANDER_CODEX_PROFILE": str(account / "codex"),
        "COMMANDER_NETWORK_BIN": str(ROOT / "Tests" / "Fixtures" / "commander-network-fixture.py"),
        "COMMANDER_NETWORK_FIXTURE_STATE": str(STATE / "network.json"),
    }


def launch(name, executable, *args):
    with (QA / f"{name}.log").open("ab") as log:
        child = subprocess.Popen([executable, *args], cwd=QA, env=child_environment(),
                                 stdin=subprocess.DEVNULL, stdout=log, stderr=log,
                                 start_new_session=True)
    current = identity(child.pid)
    if not current or current["executable"] != str(executable):
        child.terminate()
        raise ValueError(f"could not verify ownership of the isolated QA {name}")
    process_record(name).write_text(json.dumps(current) + "\n")
    return child


def run():
    require_safe_qa_start()
    if not owned_process("service", SERVICE):
        if socket_ready():
            raise ValueError(f"an untracked process owns the isolated socket {SOCKET}")
        child = launch("service", SERVICE, "serve")
        deadline = time.monotonic() + 8
        while not socket_ready():
            if child.poll() is not None or time.monotonic() >= deadline:
                stop("service", SERVICE)
                raise ValueError(f"isolated service failed to start; see {QA / 'service.log'}")
            time.sleep(0.1)
    elif not socket_ready():
        raise ValueError(f"isolated service is not responding; see {QA / 'service.log'}")
    if not owned_process("app", APP_EXECUTABLE):
        launch("app", APP_EXECUTABLE)


def build():
    require_safe_qa_start()
    if os.environ.get("QA_CONFIG") != "debug":
        raise ValueError("native QA requires CONFIG=debug to enable its isolated network fixture")
    revision = output("git", "rev-parse", "HEAD").decode()
    key = helper_key()
    info = bundle_info(APP) if APP.exists() else {}
    reuse = (info.get("CFBundleIdentifier") == BUNDLE_ID
             and info.get("AgentCommanderQAHelperKey") == key and signature_valid(APP))
    helper_revision = info["AgentCommanderQAHelperRevision"] if reuse else revision
    with tempfile.TemporaryDirectory(prefix="build-", dir=QA) as directory:
        staging = Path(directory)
        candidate = staging / APP.name
        if reuse:
            print(f"Reusing signed QA helpers from {helper_revision[:7]}.", flush=True)
            subprocess.run(["/usr/bin/ditto", APP, candidate], check=True)
        else:
            print("Building the isolated QA helper inputs.", flush=True)
        subprocess.run([
            os.environ["QA_MAKE"], "qa-native-refresh" if reuse else "app",
            f"APP={candidate}", f"APP_INPUTS={(staging / 'inputs').relative_to(ROOT)}",
            f"APP_QA_ID={BUNDLE_ID}",
            f"APP_QA_HELPER_KEY={key}", f"APP_QA_HELPER_REVISION={helper_revision}",
        ], cwd=ROOT, check=True)
        if bundle_info(candidate).get("AgentCommanderGitRevision") != revision:
            raise ValueError("the checkout revision changed during the native QA build")
        if helper_key() != key:
            raise ValueError("the helper inputs changed during the native QA build")
        if not signature_valid(candidate):
            raise ValueError("the staged native QA signature did not verify")

        stop("app", APP_EXECUTABLE)
        candidate_service = candidate / "Contents" / "MacOS" / "agentctl"
        service_changes = digest_file(candidate_service) != digest_file(SERVICE)
        staged_service = staging / "agentctl"
        if service_changes:
            stop("service", SERVICE)
            if socket_ready():
                raise ValueError(f"an untracked process owns the isolated socket {SOCKET}")
            shutil.copy2(candidate_service, staged_service)

        previous = staging / "previous.app"
        if APP.exists():
            APP.rename(previous)
        try:
            candidate.rename(APP)
            if service_changes:
                staged_service.replace(SERVICE)
        except OSError:
            if APP.exists():
                APP.rename(candidate)
            if previous.exists():
                previous.rename(APP)
            raise


def status():
    try:
        info = bundle_info(APP)
    except FileNotFoundError:
        info = {}
    print(json.dumps({
        "app": str(APP), "bundle_id": info.get("CFBundleIdentifier", BUNDLE_ID), "socket": str(SOCKET),
        "state": str(STATE), "revision": info.get("AgentCommanderGitRevision"),
        "tree": info.get("AgentCommanderGitTree"),
        "helper_revision": info.get("AgentCommanderQAHelperRevision"),
        "app_pid": pid_for("app", APP_EXECUTABLE), "service_pid": pid_for("service", SERVICE),
    }, indent=2))


def pid_for(name, executable):
    process = owned_process(name, executable)
    return process["pid"] if process else None


def main():
    actions = {"qa-native", "qa-native-build", "qa-native-status", "qa-native-stop"}
    if len(sys.argv) != 2 or sys.argv[1] not in actions:
        choices = ", ".join(sorted(actions))
        raise ValueError(f"expected one of: {choices}")
    action = sys.argv[1]
    if action in {"qa-native", "qa-native-build"}:
        require_safe_qa_start()
    if len(os.fsencode(SOCKET)) > 103:
        raise ValueError(f"worktree path is too long for the native QA Unix socket: {SOCKET}")
    os.umask(0o077)
    if QA.parent.is_symlink():
        raise ValueError(f"refusing a linked build directory: {QA.parent}")
    QA.parent.mkdir(exist_ok=True)
    private_directory(QA)
    if action == "qa-native-status":
        status()
        return
    with (QA / "lock").open("a") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        if action in {"qa-native", "qa-native-build"}:
            build()
        if action == "qa-native":
            run()
        if action == "qa-native-stop":
            stop("app", APP_EXECUTABLE)
            stop("service", SERVICE)
        status()


if __name__ == "__main__":
    try:
        main()
    except (OSError, ValueError, subprocess.CalledProcessError) as error:
        sys.exit(f"Native QA: {error}")
