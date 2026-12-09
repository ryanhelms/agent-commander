"""ACP fixture for the opt-in Docker gateway integration test."""

import errno
import json
import os
import select
import socket
import subprocess
import sys


def emit(message):
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", **message}) + "\n")
    sys.stdout.flush()


def response(request_id, result):
    emit({"id": request_id, "result": result})


def assert_unreadable(path):
    try:
        with open(path, "rb"):
            pass
    except OSError as error:
        if error.errno in (errno.ENOENT, errno.EACCES, errno.ENOTDIR):
            return
        raise
    raise AssertionError("unselected or private path was readable")


def exercise_commander(server):
    env = os.environ.copy()
    env.update({entry["name"]: entry["value"] for entry in server["env"]})
    if open("/workspace/allowed.txt", encoding="utf-8").read() != "allowed":
        raise AssertionError("selected attachment did not contain the expected file")
    for path in (env["FIXTURE_UNSELECTED"], env["FIXTURE_STATE"], "/workspace/escape"):
        assert_unreadable(path)
    peer = socket.socket(socket.AF_UNIX)
    try:
        peer.connect(env["FIXTURE_OWNER_SOCKET"])
    except OSError as error:
        if error.errno not in (errno.ENOENT, errno.EACCES, errno.ENOTDIR):
            raise
    else:
        raise AssertionError("owner socket was reachable")
    finally:
        peer.close()

    process = subprocess.Popen(
        [server["command"], *server["args"]],
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        env=env,
    )
    try:
        def send(message):
            process.stdin.write(json.dumps({"jsonrpc": "2.0", **message}) + "\n")
            process.stdin.flush()

        def result(request_id):
            while True:
                if not select.select([process.stdout], [], [], 8)[0]:
                    raise AssertionError("Commander MCP did not respond")
                line = process.stdout.readline()
                if not line:
                    raise AssertionError("Commander MCP exited")
                message = json.loads(line)
                if message.get("id") == request_id:
                    if "error" in message:
                        raise AssertionError("Commander MCP rejected the request")
                    return message["result"]

        send({"id": 1, "method": "initialize", "params": {
            "protocolVersion": "2025-03-26", "capabilities": {},
            "clientInfo": {"name": "isolated-acp-fixture", "version": "1"},
        }})
        result(1)
        send({"method": "notifications/initialized"})
        send({"id": 2, "method": "tools/call", "params": {"name": "commander_status", "arguments": {}}})
        tool_result = result(2)
        if tool_result.get("isError"):
            raise AssertionError("Commander status tool failed")
        status = json.loads(tool_result["content"][0]["text"])
        if status["id"] != env["AGENT_COMMANDER_RUN_ID"]:
            raise AssertionError("Commander returned a different run")
        if not any(worker["id"] == env["AGENT_COMMANDER_WORKER_ID"] for worker in status["workers"]):
            raise AssertionError("Commander returned no matching worker")
    finally:
        process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


with open("/tmp/gateway/fixture.pid", "w", encoding="utf-8") as pid_file:
    pid_file.write(str(os.getpid()))

server = None
session_id = "isolated-acp-fixture"
for line in sys.stdin:
    message = json.loads(line)
    method = message.get("method")
    if method == "initialize":
        response(message["id"], {"protocolVersion": 1, "agentCapabilities": {}})
    elif method == "session/new":
        if message["params"]["cwd"] != "/workspace":
            raise AssertionError("ACP opened in the wrong working directory")
        servers = message["params"]["mcpServers"]
        if len(servers) != 1 or servers[0]["name"] != "commander":
            raise AssertionError("expected the scoped Commander MCP server")
        server = servers[0]
        response(message["id"], {"sessionId": session_id})
    elif method == "session/prompt":
        if message["params"]["prompt"][0]["text"] != "verify isolated attachment":
            raise AssertionError("unexpected fixture task")
        exercise_commander(server)
        emit({"method": "session/update", "params": {"sessionId": session_id, "update": {
            "sessionUpdate": "agent_message_chunk", "content": {"type": "text", "text": "ISOLATED_FIXTURE_VERIFIED"},
        }}})
        response(message["id"], {"stopReason": "end_turn"})
