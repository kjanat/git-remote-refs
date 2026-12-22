"""Loopback smart HTTP responses and the built browser modules."""

import json
import socket
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from threading import Thread
from urllib.parse import urlsplit

from build import HERE


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, body, mime):
        self.send_response(200)
        self.send_header("Content-Type", mime)
        self.send_header("Content-Length", str(len(body)))
        self.send_header("Cache-Control", "no-store")
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        path = urlsplit(self.path).path
        if path == "/":
            self.send(b"<!DOCTYPE html>", "text/html")
        elif path.endswith("/info/refs"):
            self.send(
                self.server.data["refs" if path.startswith("/legacy/") else "v2"],
                "application/x-git-upload-pack-advertisement",
            )
        elif path in self.server.modules:
            self.send(
                self.server.modules[path],
                "application/wasm" if path.endswith(".wasm") else "text/javascript",
            )
        else:
            self.send_error(404)

    def do_POST(self):
        self.rfile.read(int(self.headers["Content-Length"]))
        kind = self.path.split("/")[1]
        if kind not in ("refs", "trees"):
            self.send_error(404)
            return
        self.send(self.server.data[kind], "application/x-git-upload-pack-result")


def serve(compatibility_date):
    server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        port = sock.getsockname()[1]
    server.data = {name: Path(name).read_bytes() for name in ("refs", "v2", "trees")}
    server.modules = {}
    for rev in ("base", "head"):
        for filename in ("worker.capnp", "run.mjs"):
            text = (
                (HERE / filename)
                .read_text()
                .replace("COMPATIBILITY_DATE", compatibility_date)
                .replace("HTTP_PORT", str(server.server_port))
                .replace("WORKER_PORT", str(port))
                .replace("TREE_IDS", json.dumps(Path("ids").read_text().split()))
            )
            (Path(rev) / filename).write_text(text)
        for file in [Path(rev) / "run.mjs", *(Path(rev) / "dist").rglob("*")]:
            if file.suffix in (".mjs", ".js", ".wasm"):
                server.modules["/" + str(file)] = file.read_bytes()
    Thread(target=server.serve_forever, daemon=True).start()
    return server, port
