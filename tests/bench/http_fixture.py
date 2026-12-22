"""Start the loopback Git CGI server and connect the Workers service binding."""

import json
import socket
import subprocess as sp
from contextlib import contextmanager
from pathlib import Path

from build import HERE, run


@contextmanager
def serve(compatibility_date):
    run("go", "build", "-o", "server", HERE / "testdata/server.go")
    with sp.Popen(["./server"], stdout=sp.PIPE, text=True) as server:
        try:
            address = server.stdout.readline().strip()
            if not address:
                raise RuntimeError("Git server did not start")
            with socket.socket() as sock:
                sock.bind(("127.0.0.1", 0))
                port = sock.getsockname()[1]
            for rev in ("base", "head"):
                for filename in ("worker.capnp", "run.mjs"):
                    text = (
                        (HERE / filename)
                        .read_text()
                        .replace("COMPATIBILITY_DATE", compatibility_date)
                        .replace("127.0.0.1:HTTP_PORT", address)
                        .replace("WORKER_PORT", str(port))
                        .replace(
                            "TREE_IDS", json.dumps(Path("ids").read_text().split())
                        )
                    )
                    (Path(rev) / filename).write_text(text)
            yield "http://" + address, port
        finally:
            server.terminate()
