#!/usr/bin/env python3
"""Event-stream fixture for the app's stream client tests (ServiceEventStreamTests.swift).

Answers HTTP requests on a unix socket or a loopback port one connection at a time, and
records what happened so a test can read it back.

  --socket PATH     listen on a unix socket
  --port-file PATH  listen on 127.0.0.1 at a free port, and write the port to PATH
  --status CODE     the HTTP status (default 200)
  --body FILE       the bytes sent after the headers
  --second-body FILE  close after the first body, then serve FILE on each later connection
  --hold            keep the final response open with a heartbeat comment every 0.1 s
                    until the client leaves (every connection when using a single body)
  --log FILE        one line per event: "open <request target>", then "closed" when the client
                    left a held connection

Reaches no network: it only listens.
"""
import argparse
import os
from pathlib import Path
import socket
import time

parser = argparse.ArgumentParser()
parser.add_argument("--socket")
parser.add_argument("--port-file")
parser.add_argument("--status", type=int, default=200)
parser.add_argument("--body")
parser.add_argument("--second-body")
parser.add_argument("--hold", action="store_true")
parser.add_argument("--log", required=True)
args = parser.parse_args()


def note(line):
    with open(args.log, "a") as log:
        log.write(line + "\n")


body = Path(args.body).read_bytes() if args.body else b""
next_body = Path(args.second_body).read_bytes() if args.second_body else None

if args.socket:
    listener = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    listener.bind(args.socket + ".starting")
    listener.listen(8)
    # The test waits for this name, so it never connects before the listener is ready.
    os.rename(args.socket + ".starting", args.socket)
else:
    listener = socket.socket(socket.AF_INET, socket.SOCK_STREAM)
    listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
    listener.bind(("127.0.0.1", 0))
    listener.listen(8)
    with open(args.port_file + ".starting", "w") as out:
        out.write(str(listener.getsockname()[1]))
    os.rename(args.port_file + ".starting", args.port_file)

while True:
    connection, _ = listener.accept()
    try:
        request = b""
        while b"\r\n\r\n" not in request:
            chunk = connection.recv(4096)
            if not chunk:
                break
            request += chunk
        target = request.split(b"\r\n", 1)[0].decode("latin-1").split(" ")
        note("open " + (target[1] if len(target) > 1 else ""))
        reason = {200: "OK", 404: "Not Found"}.get(args.status, "Status")
        head = "HTTP/1.1 %d %s\r\nConnection: close\r\n" % (args.status, reason)
        if args.status == 200:
            head += "Content-Type: text/event-stream\r\n\r\n"
        else:
            head += "Content-Length: 0\r\n\r\n"
        connection.sendall(head.encode() + (body if args.status == 200 else b""))
        if args.hold and next_body is None:
            try:
                while True:
                    time.sleep(0.1)
                    connection.sendall(b": heartbeat\n\n")
            except OSError:
                note("closed")
    except OSError:
        pass
    finally:
        connection.close()
    if next_body is not None:
        body = next_body
        next_body = None
