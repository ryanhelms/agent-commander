#!/usr/bin/env python3
"""Build and exercise the plugin platform with an isolated local service."""

import argparse
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import shlex
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import time

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
FIXTURES = HERE / "fixtures"
TEMP = Path("/private/tmp")
MARKER = ".agent-commander-plugin-demo"
PROFILE = "plugin-demo"
PLUGINS = ("panel", "guard", "surfaces")
RESULTS = {
    "search": "issues", "links": "links", "facts": "status", "revision": "new",
    "components": "components", "badge": "png",
}
TASKS = {
    "render": "Show the six Pretty result shapes.",
    "write": "Write a note after approval.",
    "block-tool": "Try a note the veto hook refuses.",
    "block-run": "Try a run the veto hook refuses.",
    "slow-run": "Try a run whose veto hook times out.",
}


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def wait_for(description, probe, timeout=30):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = probe()
        if value:
            return value
        time.sleep(0.25)
    raise RuntimeError(f"Timed out waiting for {description}")


def process_info(pid):
    result = subprocess.run(
        ["/bin/ps", "-ww", "-p", str(pid), "-o", "lstart=", "-o", "command="],
        text=True, stdout=subprocess.PIPE, check=False,
    )
    return result.stdout.strip()


class Demo:
    def __init__(self, home, create=False):
        self.home = home
        require(home.parent == TEMP and re.fullmatch(r"ac-plugin-[a-z0-9_]{8}", home.name)
                and len(os.fsencode(home / "t")) <= 40,
                "Use the demo home printed by start")
        info = home.lstat()
        require(stat.S_ISDIR(info.st_mode) and info.st_uid == os.getuid()
                and stat.S_IMODE(info.st_mode) == 0o700, "Demo home must be a private directory")
        marker = home / MARKER
        identity = [info.st_dev, info.st_ino, str(ROOT)]
        if create:
            with marker.open("x") as file:
                json.dump(identity, file)
        require(marker.is_file() and not marker.is_symlink(),
                "Refusing a home that this checkout's demo did not create")
        self.marker = os.fdopen(os.open(marker, os.O_RDONLY | os.O_NOFOLLOW))
        try:
            fcntl.flock(self.marker, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise RuntimeError("Another demo command is using this home") from None
        require(json.load(self.marker) == identity,
                "Refusing a home that this checkout's demo did not create")
        self.app = home / "Plugin Demo.app"
        self.executable = self.app / "Contents/MacOS/AgentCommander"
        self.ctl = self.app / "Contents/MacOS/agentctl"
        self.project = home / "sample"
        self.pidfile = home / "service-process.json"
        self.socket = home / "service.sock"
        self.tmux = home / "t"
        self.env = {
            "HOME": str(home),
            "PATH": os.defpath,
            "TMPDIR": str(home / "tmp"),
            "AGENT_COMMANDER_HOME": str(home),
            "AGENT_COMMANDER_SOCKET": str(self.socket),
            "AGENT_COMMANDER_CLI": str(self.ctl),
            "TMUX_TMPDIR": str(self.tmux),
        }

    def api(self, method, route, body=None):
        return json.loads(self.command("api", method, route, body=body))

    def command(self, *args, body=None):
        require(self.ctl.is_file(), "The demo bundle is missing. Complete start first")
        result = subprocess.run(
            [self.ctl, *args], env=self.env, text=True,
            input="" if body is None else json.dumps(body),
            stdout=subprocess.PIPE, check=True,
        )
        return result.stdout

    def start(self):
        node = subprocess.check_output(["node", "-p", "process.execPath"], text=True).strip()
        tmux = shutil.which("tmux")
        require(tmux, "Install tmux before starting the demo")
        for directory in (self.project, self.tmux, self.home / "tmp", self.home / "bin"):
            directory.mkdir(mode=0o700)
        for name, target in (("node", node), ("tmux", tmux)):
            (self.home / "bin" / name).symlink_to(target)
        self.env["PATH"] = f"{self.home / 'bin'}:{os.defpath}"
        for name in ("fake-acp-agent.mjs", "scenarios.json"):
            shutil.copyfile(FIXTURES / name, self.home / name)
        profiles = {PROFILE: {"command": node, "args": [
            str(self.home / "fake-acp-agent.mjs"), str(self.home / "scenarios.json"),
        ]}}
        (self.home / "acp-profiles.json").write_text(json.dumps(profiles))
        (self.home / "acp-profiles.json").chmod(0o600)
        (self.project / "README.md").write_text("# Plugin demo project\n")

        build_env = os.environ.copy()
        build_env["GOCACHE"] = str(ROOT / ".build/demo-go-cache")
        build_env["CLANG_MODULE_CACHE_PATH"] = str(ROOT / ".build/demo-module-cache")
        subprocess.run(
            ["make", "app", f"APP={self.app}", "CONFIG=debug", "CODE_SIGN_IDENTITY=-",
             "NETWORK_CODE_SIGN_IDENTITY=-", "NETWORK_CODE_SIGN_KEYCHAIN="],
            cwd=ROOT, env=build_env, check=True,
        )
        plist = self.app / "Contents/Info.plist"
        bundle_id = "local.agentcommander.plugin-demo." + self.home.name.encode().hex()
        plistbuddy = "/usr/libexec/PlistBuddy"
        for key, value in (("CFBundleIdentifier", bundle_id), ("CFBundleName", "Plugin Demo"),
                           ("CFBundleDisplayName", "Plugin Demo")):
            subprocess.run([plistbuddy, "-c", f"Set :{key} {value}", plist], check=True)
        # The demo should not register the installed app's join URL scheme.
        subprocess.run([plistbuddy, "-c", "Delete :CFBundleURLTypes", plist], check=True)
        subprocess.run(["codesign", "--force", "--sign", "-", self.app], check=True)
        subprocess.run(["codesign", "--verify", self.app], check=True)

        log = self.home / "service.log"
        with log.open("w") as output:
            child = subprocess.Popen([self.ctl, "serve"], env=self.env, cwd=self.project,
                                     stdin=subprocess.DEVNULL, stdout=output, stderr=output,
                                     start_new_session=True)
        try:
            def healthy():
                if child.poll() is not None:
                    raise RuntimeError(f"Service exited {child.returncode}: {log.read_text().strip()}")
                if not self.socket.is_socket():
                    return False
                result = subprocess.run([self.ctl, "api", "GET", "/v1/health"], env=self.env,
                                        stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                return result.returncode == 0

            wait_for(f"the service socket (see {log})", healthy, timeout=15)
            signature = process_info(child.pid)
            require(signature.endswith(f" {self.ctl} serve"), "Could not identify the demo service process")
            self.pidfile.write_text(json.dumps([child.pid, signature]))
            self.api("POST", "/v1/projects", {"path": str(self.project)})
        except BaseException:
            if child.poll() is None:
                child.terminate()
                child.wait(timeout=10)
            raise
        print("Started the bundled service.")
        self.show_open()

    def show_open(self):
        print("Open the demo app with:")
        settings = [f"{key}={value}" for key, value in self.env.items()]
        print(shlex.join(["/usr/bin/env", "-i", *settings, str(self.executable)]))

    def install(self):
        self.api("GET", "/v1/health")
        for plugin in PLUGINS:
            self.command("plugin", "conformance", "--press", str(FIXTURES / plugin))
            self.command("plugin", "install", str(FIXTURES / plugin))
        for tool in ["qa.guard.note_write", *(f"qa.surfaces.{name}" for name in RESULTS)]:
            self.command("plugin", "grant", f"{tool}@1", "--project", str(self.project))
        self.contributions()
        print("Installed and granted the local demo plugins.")

    def contributions(self):
        expected = {
            ("qa.panel", "pages"): 1,
            ("qa.guard", "hooks.operations"): 3,
            ("qa.guard", "tools"): 1,
            ("qa.surfaces", "pages"): 2,
            ("qa.surfaces", "transcript.result_renderers"): 6,
            ("qa.surfaces", "toolbar.readouts"): 2,
        }

        def published():
            rows = self.api("GET", "/v1/plugins/contributions")["contributions"]
            return all(sum((r["owner"], r["point"]) == key for r in rows) == count
                       for key, count in expected.items())

        wait_for("demo contributions", published)

    def scenario(self, name):
        task = f"{TASKS[name]} [qa:{name}]"
        old_blocks = {entry["id"] for entry in self.blocks()} if name in ("block-run", "slow-run") else set()
        try:
            run = self.api("POST", "/v1/runs", {
                "path": str(self.project), "client": PROFILE, "task": task,
            })
        except subprocess.CalledProcessError:
            if name not in ("block-run", "slow-run"):
                raise
            block = self.find_block(lambda entry: entry["id"] not in old_blocks
                                    and entry["hook"] == "qa.guard.block_runs"
                                    and bool(entry.get("failure")) == (name == "slow-run"))
            print(f"Blocked by {block['hook']} ({block['id']}).")
            return None
        print(f"Started {run['id']} for {name}.")
        return run["id"]

    def blocks(self):
        return self.api("GET", "/v1/hooks/blocks")["blocks"] or []

    def find_block(self, matches):
        block = next((entry for entry in self.blocks() if matches(entry)), None)
        require(block, "No matching veto block recorded")
        return block

    def run(self, run_id):
        return self.api("GET", f"/v1/runs/{run_id}")

    def approval(self, run_id):
        requests = self.run(run_id)["requests"] or []
        return next((r for r in requests if r["status"] == "pending"
                     and r.get("kind") == "tool_approval"), None)

    def results(self, run_id, expected):
        def available():
            worker = self.run(run_id)["workers"][0]
            require(worker["state"] not in ("failed", "stopped"),
                    f"{run_id} failed: {worker.get('error', worker['state'])}")
            texts = [entry["text"] for entry in worker.get("console", [])
                     if entry["kind"] == "tool_result" and entry.get("text")]
            return texts if len(texts) >= expected else None

        return wait_for(f"{expected} tool results in {run_id}", available)

    def verify(self):
        self.api("GET", "/v1/health")
        self.contributions()
        rows = self.api("GET", "/v1/plugins")["plugins"]
        require({row["id"] for row in rows if row["loaded"] and not row.get("problem")}
                == {f"qa.{name}" for name in PLUGINS}, "Expected three loaded demo plugins")
        granted = {tool["id"] for row in rows for tool in row["tools"] or []
                   if any(grant["active"] and grant["project"] == str(self.project)
                          for grant in tool["grants"] or [])}
        require(granted == {"qa.guard.note_write", *(f"qa.surfaces.{name}" for name in RESULTS)},
                "Expected the seven active project grants")
        print("PASS service health and contributions")

        page = "/v1/plugins/qa.panel/pages/qa.panel.page"
        html = subprocess.check_output(
            ["/usr/bin/curl", "--fail", "--silent", "--show-error", "--max-time", "5",
             "--unix-socket", self.socket, f"http://localhost{page}/files/web/index.html"],
            env=self.env, text=True,
        )
        require("QA web panel" in html, "Panel file was not served")
        answer = self.api("POST", page + "/commands", {"command": "qa.panel.ping", "args": {"note": "verify"}})
        require(answer["result"]["pong"], "Panel ping did not return pong")
        print("PASS panel file and bridge command route")

        path = "/v1/plugins/qa.surfaces/pages/qa.surfaces."
        require(self.api("GET", path + "shared")["tree"]["title"] == "QA shared notes",
                "Declarative page did not load")
        require(self.api("GET", path + "board")["tree"]["nodes"], "Readout source page did not load")
        sharing = "/v1/plugins/qa.surfaces/sharing"

        def shares_pages():
            rows = self.api("GET", "/v1/plugins")["plugins"]
            return next(row for row in rows if row["id"] == "qa.surfaces").get("share_pages", False)

        require(not shares_pages(), "Expected sharing off at the start of verify")
        try:
            self.api("POST", sharing, {"share_pages": True})
            require(shares_pages(), "Sharing did not turn on")
        finally:
            self.api("POST", sharing, {"share_pages": False})
        require(not shares_pages(), "Sharing did not turn off")
        print("PASS declarative page and local sharing switch")

        run_id = self.scenario("render")
        texts = self.results(run_id, len(RESULTS))
        require(all(any(f'"{key}"' in text for text in texts) for key in RESULTS.values()),
                "The fake agent did not receive all six result shapes")
        print("PASS six tool results in the fake agent's transcript")

        notes = self.home / "plugins/qa.guard/data/notes"
        before = set(notes.glob("note-*.md"))
        run_id = self.scenario("write")
        approval = wait_for("write approval", lambda: self.approval(run_id))
        require("qa.guard.note_write" in json.dumps(approval["tool_call"]), "Wrong write approval")
        require(set(notes.glob("note-*.md")) == before, "A note appeared before approval")
        self.command("reply", approval["id"], "allow")
        self.results(run_id, 1)
        require(len(set(notes.glob("note-*.md")) - before) == 1, "Expected one approved note")
        print("PASS write held for approval and executed once")

        run_id = self.scenario("block-tool")
        require(any('"refused"' in text for text in self.results(run_id, 1)), "Tool veto did not refuse")
        self.find_block(lambda entry: entry.get("run_id") == run_id
                        and entry.get("tool") == "qa.guard.note_write")
        require(self.scenario("block-run") is None, "Run veto did not refuse")
        page = "/v1/plugins/qa.guard/pages/qa.guard.log_page"
        wait_for("observe hook log", lambda: "Observed run.start" in json.dumps(self.api("GET", page)))
        print("PASS run and tool vetoes and run observer")

    def stop(self):
        if self.executable.is_file():
            running = subprocess.check_output(["/bin/ps", "-axww", "-o", "command="], text=True)
            require(not any(line.strip() == str(self.executable)
                            or line.strip().startswith(str(self.executable) + " ")
                            for line in running.splitlines()), "Quit the demo window before stopping")
        if self.pidfile.is_file():
            pid, recorded = json.loads(self.pidfile.read_text())
            signature = process_info(pid)
            if signature and signature == recorded:
                require(signature.endswith(f" {self.ctl} serve"), "Refusing to stop an unrelated process")
                os.kill(pid, signal.SIGTERM)
                wait_for("service exit", lambda: process_info(pid) != recorded, timeout=10)
            self.pidfile.unlink()
        require(not self.socket.exists(), "Demo socket still exists. Inspect the service log before purging")
        label = "ac-" + hashlib.sha256(os.fsencode(self.home)).hexdigest()[:12]
        socket = self.tmux / f"tmux-{os.getuid()}" / label
        if socket.is_socket():
            result = subprocess.run([self.home / "bin/tmux", "-S", socket, "kill-server"],
                                    env=self.env, text=True, stderr=subprocess.PIPE)
            if not (result.returncode == 1 and result.stderr.strip() in (
                f"no server running on {socket}",
                f"error connecting to {socket} (No such file or directory)",
            )):
                sys.stderr.write(result.stderr)
                result.check_returncode()
        print("Stopped the demo service and its tmux server.")


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    actions = parser.add_subparsers(dest="action", required=True)
    actions.add_parser("start", help="build the demo bundle and start a fresh isolated service")
    for action in ("install", "verify", "scenario", "stop", "purge"):
        sub = actions.add_parser(action)
        sub.add_argument("home", type=Path)
        if action == "scenario":
            sub.add_argument("name", choices=TASKS)
    args = parser.parse_args()
    if args.action == "start":
        home = Path(tempfile.mkdtemp(prefix="ac-plugin-", dir=TEMP))
        print(f"Demo home {home}", flush=True)
        demo = Demo(home, create=True)
        try:
            demo.start()
        finally:
            print("Clean up with " + shlex.join([str(HERE / "demo.py"), "purge", str(home)]))
        return

    demo = Demo(args.home)
    demo.env["PATH"] = f"{demo.home / 'bin'}:{os.defpath}"
    if args.action == "purge":
        demo.stop()
        shutil.rmtree(demo.home)
        print(f"Purged {demo.home}")
    elif args.action == "scenario":
        demo.scenario(args.name)
    else:
        getattr(demo, args.action)()


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, subprocess.CalledProcessError, ValueError) as error:
        sys.exit(f"Demo: {error}")
