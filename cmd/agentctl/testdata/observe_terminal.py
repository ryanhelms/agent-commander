"""Run two isolated managed workers and observe their real tmux screens through agentctl."""

from contextlib import ExitStack
import fcntl
import hashlib
import json
import os
from pathlib import Path
import pty
import select
import shlex
import shutil
import struct
import subprocess
import sys
import tempfile
import termios
import time


def wait(check, label, timeout=10):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        if result := check():
            return result
        time.sleep(0.025)
    raise TimeoutError(label)


class Client:
    def __init__(self, args, env, rows, cols):
        self.fd, slave = pty.openpty()
        self.output = bytearray()
        try:
            self.resize(rows, cols)
            self.proc = subprocess.Popen(
                args, stdin=slave, stdout=slave, stderr=slave, env=env, start_new_session=True,
                preexec_fn=lambda: fcntl.ioctl(0, termios.TIOCSCTTY, 0))
        except BaseException:
            os.close(self.fd)
            raise
        finally:
            os.close(slave)

    def resize(self, rows, cols):
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))

    def expect(self, marker):
        def ready():
            if select.select([self.fd], [], [], 0.05)[0]:
                block = os.read(self.fd, 65536)
                if not block:
                    raise EOFError(f"terminal closed waiting for {marker!r}: {self.output[-500:]!r}")
                self.output.extend(block)
                # xterm primary device attributes reply. Do not inject replies
                # unsolicited: on a writable client those become pane input.
                if b"\x1b[c" in block:
                    os.write(self.fd, b"\x1b[?1;2c")
            return marker.encode() in self.output

        wait(ready, f"PTY did not render {marker!r}: {self.proc.args}")

    def close(self):
        os.close(self.fd)
        try:
            self.proc.wait(timeout=3)
        except subprocess.TimeoutExpired:
            stop_process(self.proc)
            raise AssertionError(f"closing the PTY left the observer process running: {self.proc.args}")


class InducedFailure(Exception):
    pass


def stop_process(proc):
    proc.terminate()
    try:
        proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait()
        raise


def model_pids(root):
    return sorted(int(path.stem.removeprefix("model-")) for path in root.glob("model-*.pid"))


def alive(pid):
    try:
        os.kill(pid, 0)
    except ProcessLookupError:
        return False
    return True


def wait_for_models_to_exit(root):
    wait(lambda: not any(alive(pid) for pid in model_pids(root)),
         f"fixture models still running (recorded PIDs: {model_pids(root)})")


def start_fixture(binary, root, stack):
    service_socket = root / "api.sock"
    # The provider derives its tmux label from the absolute state directory.
    label = "ac-" + hashlib.sha256(os.fsencode(root)).hexdigest()[:12]
    socket = root / f"tmux-{os.getuid()}" / label
    tmux = shutil.which("tmux")
    if tmux is None:
        raise RuntimeError("tmux is required for the native terminal fixture")
    # Keep every provider invocation on the foreground server, even if it exits
    # during an asynchronous worker launch.
    tmux_client = root / "tmux-client"
    tmux_client.write_text(f'#!/bin/sh\nexec {shlex.quote(tmux)} -N "$@"\n')
    tmux_client.chmod(0o700)
    # A single process per model records its own PID and observes fixture shutdown.
    harness = root / "model"
    model = """
import json
import os
from pathlib import Path
import sys
import time

root = Path.cwd()
(root / f"model-{os.getpid()}.pid").touch()
task = sys.stdin.read().rstrip("\\n")
shutdown = root / "shutdown"
if shutdown.exists():
    sys.exit(0)
print(json.dumps({"type": "assistant", "message": {"content": [
    {"type": "text", "text": f"LIVE_{task}"}]}}), flush=True)
while root.is_dir() and not shutdown.exists():
    if (root / f"{task}.release").exists():
        print(json.dumps({"type": "result", "subtype": "success", "result": f"LATE_{task}"}))
        break
    time.sleep(0.05)
"""
    harness.write_text("#!/bin/sh\nexec " + shlex.join([sys.executable, "-c", model]) + "\n")
    harness.chmod(0o700)
    env = {k: v for k, v in os.environ.items()
           if not k.startswith("AGENT_COMMANDER_") and k not in ("TMUX", "TMUX_PANE")}
    env.update(AGENT_COMMANDER_HOME=str(root), AGENT_COMMANDER_SOCKET=str(service_socket),
               AGENT_COMMANDER_CLAUDE=str(harness), AGENT_COMMANDER_RUNTIME="legacy",
               AGENT_COMMANDER_TMUX=str(tmux_client), TMUX_TMPDIR=str(root), TERM="xterm-256color")

    def ready(proc, path):
        if proc.poll() is not None:
            raise RuntimeError(f"{proc.args} exited with status {proc.returncode} before binding {path}")
        return path.is_socket()

    tmux_server = subprocess.Popen([tmux, "-D", "-L", label, "-f", "/dev/null"], env=env)

    def stop_tmux():
        try:
            if tmux_server.poll() is None and socket.is_socket():
                subprocess.run([tmux, "-N", "-S", socket, "kill-server"], env=env, timeout=5, check=True)
                tmux_server.wait(timeout=5)
        finally:
            stop_process(tmux_server)
            socket.unlink(missing_ok=True)
        wait_for_models_to_exit(root)
        print(f"Fixture tmux PID {tmux_server.pid} and model PIDs {model_pids(root)} exited; socket absent: {socket}")

    stack.callback(stop_tmux)
    wait(lambda: ready(tmux_server, socket), "isolated tmux socket")

    def release_models():
        (root / "shutdown").touch()
        wait_for_models_to_exit(root)

    stack.callback(release_models)
    server = subprocess.Popen([binary, "serve"], env=env)

    def stop_service():
        stop_process(server)
        service_socket.unlink(missing_ok=True)
        print(f"Fixture service PID {server.pid} exited; socket absent: {service_socket}")

    stack.callback(stop_service)
    wait(lambda: ready(server, service_socket), "isolated service socket")
    return env, socket, tmux


def verify(binary, root, env, socket, tmux_bin, induce_failure):
    def api(method, path, body=None):
        response = subprocess.check_output(
            [binary, "api", method, path], input=json.dumps(body) if body is not None else "",
            text=True, env=env, timeout=8)
        return json.loads(response)

    run = api("POST", "/v1/runs", {"task": "COORD", "path": str(root), "client": "claude"})
    workers = [api("POST", f"/v1/runs/{run['id']}/workers", {"name": m, "task": m})
               for m in ("ALPHA", "BRAVO")]
    # Worker creation schedules the tmux launch asynchronously.
    def descriptor(worker):
        cmd = [binary, "api", "GET", f"/v1/workers/{worker['id']}/terminal"]
        result = subprocess.run(cmd, text=True, capture_output=True, env=env, timeout=8)
        if result.returncode == 0:
            return json.loads(result.stdout)
        if "(409)" not in result.stderr:
            raise RuntimeError(result.stderr)

    descriptors = [wait(lambda: descriptor(w), f"live tmux target for {w['name']}") for w in workers]
    a, b = descriptors
    assert a["session_id"] != b["session_id"]
    assert [d["worker_id"] for d in descriptors] == [w["id"] for w in workers]
    assert all(Path(d["socket_path"]).resolve() == socket.resolve() for d in descriptors), descriptors

    def tmux(*args):
        return subprocess.check_output([tmux_bin, "-N", "-S", socket, *args],
                                       text=True, env=env, timeout=8).strip()

    def pane(target, format_string):
        return tmux("display-message", "-p", "-t", target, format_string)

    def text(target):
        return tmux("capture-pane", "-pt", target)

    target, neighbor = a["session_id"], b["session_id"]
    wait(lambda: "LIVE_ALPHA" in text(target) and "LIVE_BRAVO" in text(neighbor), "workers ready")
    wait(lambda: len(model_pids(root)) == 3, "fixture coordinator and worker model PIDs")
    size = "#{pane_width}x#{pane_height}"
    original_size = pane(target, size)
    pids = [pane(t, "#{pane_pid}") for t in (target, neighbor)]
    observe = [binary, "terminal", "observe", workers[0]["id"]]

    def clients():
        return tmux("list-clients", "-F", "#{session_id} #{client_flags} #{client_width}").splitlines()

    first = Client(observe, env, 23, 87)
    try:
        first.expect("LIVE_ALPHA")
        if induce_failure:
            assert all(alive(pid) for pid in model_pids(root))
            raise InducedFailure("induced failure with observer attached and all three models running")
        assert pane(target, size) == original_size, "first observer resized a detached worker"
        first.resize(31, 101)
        wait(lambda: any("read-only" in v and v.endswith(" 101") for v in clients()), "PTY resize")
        assert pane(target, size) == original_size
        os.write(first.fd, b"NO_VIEWER_INPUT\r\x03")
    finally:
        first.close()
    wait(lambda: tmux("list-clients", "-F", "#{client_name}") == "", "first observer teardown")
    assert "NO_VIEWER_INPUT" not in text(target)

    # A writable external terminal stays attached when the viewer is reopened.
    with ExitStack() as attached:
        writer = Client([tmux_bin, "-N", "-S", socket, "attach", "-t", target], env, 36, 108)
        attached.callback(writer.close)
        writer.expect("LIVE_ALPHA")
        writer_size = pane(target, size)
        second = Client(observe, env, 20, 72)
        attached.callback(second.close)
        second.expect("LIVE_ALPHA")
        assert b"LIVE_BRAVO" not in second.output
        assert len(clients()) == 3, clients()
        assert all(v.startswith(target + " ") for v in clients()), clients()
        assert pane(target, size) == writer_size
        writer.resize(40, 112)
        wait(lambda: pane(target, size) == "112x39", "external writer still sizes the pane")
        # Exercise the same pane in another viewport and a sibling on the wall at once.
        with ExitStack() as extra:
            mirrored = Client(observe, env, 18, 73)
            extra.callback(mirrored.close)
            other = Client([binary, "terminal", "observe", workers[1]["id"]], env, 16, 71)
            extra.callback(other.close)
            mirrored.expect("LIVE_ALPHA")
            other.expect("LIVE_BRAVO")
            os.write(second.fd, b"NO_SECOND_INPUT\r")
            (root / "ALPHA.release").touch()
            second.expect("LATE_ALPHA")
            mirrored.expect("LATE_ALPHA")
            writer.expect("LATE_ALPHA")
            assert b"NO_SECOND_INPUT" not in writer.output
            assert b"LIVE_BRAVO" not in mirrored.output
            assert b"ALPHA" not in other.output
        wait(lambda: len(clients()) == 3, "closing extra viewports leaves other clients attached")
        assert pane(target, size) == "112x39"
        assert "LATE_BRAVO" not in text(neighbor) and "NO_SECOND_INPUT" not in text(neighbor)

    wait(lambda: tmux("list-clients", "-F", "#{client_name}") == "", "all observer teardown")
    third = Client(observe, env, 27, 94)
    try:
        third.expect("LATE_ALPHA")
        assert b"LIVE_BRAVO" not in third.output
    finally:
        third.close()
    assert pids == [pane(t, "#{pane_pid}") for t in (target, neighbor)]


if __name__ == "__main__":
    induce_failure = sys.argv[2:] == ["--induce-failure"]
    try:
        with tempfile.TemporaryDirectory(prefix="ac-pty-", dir="/tmp") as temp, ExitStack() as cleanup:
            root = Path(temp)
            env, socket, tmux = start_fixture(sys.argv[1], root, cleanup)
            verify(sys.argv[1], root, env, socket, tmux, induce_failure)
    except InducedFailure as exc:
        print(f"Cleanup verified after {exc}")
    else:
        assert not induce_failure, "fixture did not induce the expected failure"
