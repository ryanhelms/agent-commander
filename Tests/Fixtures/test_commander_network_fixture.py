"""Cross-process regression tests for the network review fixture's scratch state."""

import contextlib
import fcntl
import io
import json
import multiprocessing
from pathlib import Path
import runpy
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch


FIXTURE = Path(__file__).with_name("commander-network-fixture.py").resolve()
WAIT_SECONDS = 10


def receive(connection):
    if not connection.poll(WAIT_SECONDS):
        raise TimeoutError("Timed out waiting for the fixture process")
    return connection.recv()


def run_command(connection, state, server, changes, mode):
    dump = json.dump
    flock = fcntl.flock

    def intercept_dump(data, handle):
        if mode == "fail":
            handle.write('{"servers":')
            raise OSError("injected save failure")
        dump(data, handle)
        if mode == "pause":
            connection.send("saving")
            receive(connection)

    def observe_lock(handle, operation):
        if mode == "contend" and operation == fcntl.LOCK_EX:
            try:
                flock(handle, operation | fcntl.LOCK_NB)
            except BlockingIOError:
                connection.send("waiting")
            else:
                raise AssertionError("The saving process did not hold the state lock")
        flock(handle, operation)

    stdout = io.StringIO()
    request = io.StringIO(json.dumps({"server": server, **changes}))
    with connection, contextlib.redirect_stdout(stdout), patch.object(sys, "stdin", request), \
            patch.object(sys, "argv", [str(FIXTURE), "tray", "server-update"]), \
            patch.dict("os.environ", {"COMMANDER_NETWORK_FIXTURE_STATE": str(state)}), \
            patch.object(json, "dump", intercept_dump), patch.object(fcntl, "flock", observe_lock):
        try:
            runpy.run_path(str(FIXTURE), run_name="__main__")
        except SystemExit as result:
            connection.send((result.code, json.loads(stdout.getvalue())))
        except OSError as failure:
            connection.send(str(failure))


class NetworkFixtureStateTests(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(dir=FIXTURE.parent)
        self.addCleanup(directory.cleanup)
        self.state = Path(directory.name) / "state.json"
        self.environment = {"COMMANDER_NETWORK_FIXTURE_STATE": str(self.state)}
        self.server = self.command("server-add", {"url": "temporary.example"})["id"]

    def command(self, verb, request):
        result = subprocess.run(
            [sys.executable, str(FIXTURE), "tray", verb], input=json.dumps(request),
            capture_output=True, text=True, env=self.environment, check=True, timeout=WAIT_SECONDS,
        )
        reply = json.loads(result.stdout)
        self.assertTrue(reply["ok"], reply)
        return reply["data"]

    def start_update(self, changes, mode):
        context = multiprocessing.get_context("spawn")
        parent, child = context.Pipe()
        self.addCleanup(parent.close)
        process = context.Process(target=run_command, args=(child, self.state, self.server, changes, mode))
        process.start()
        child.close()

        def clean_up():
            if process.is_alive():
                process.terminate()
            process.join(WAIT_SECONDS)
            process.close()

        self.addCleanup(clean_up)
        return parent

    def test_overlapping_updates_keep_the_relay_and_both_changes(self):
        original = self.state.read_bytes()
        first = self.start_update({"name": "Renamed relay"}, "pause")
        self.assertEqual(receive(first), "saving")
        second = self.start_update({"favorite": True}, "contend")
        self.assertEqual(receive(second), "waiting")
        self.assertEqual(self.state.read_bytes(), original)
        first.send("finish saving")
        for connection in (first, second):
            code, reply = receive(connection)
            self.assertEqual(code, 0)
            self.assertTrue(reply["ok"], reply)

        servers = self.command("servers", {})["servers"]
        relay = next(server for server in servers if server["id"] == self.server)
        self.assertEqual(relay["name"], "Renamed relay")
        self.assertTrue(relay["favorite"])

    def test_partial_serialization_preserves_the_original_state(self):
        original = self.state.read_bytes()
        entries = set(self.state.parent.iterdir())
        failed = self.start_update({"name": "Unsaved relay"}, "fail")
        self.assertEqual(receive(failed), "injected save failure")
        self.assertEqual(self.state.read_bytes(), original)
        self.assertEqual(set(self.state.parent.iterdir()), entries)
