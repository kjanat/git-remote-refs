import json
import os
import subprocess as sp
import time
from pathlib import Path
from urllib.request import ProxyHandler, build_opener

from build import BROWSERS

http = build_opener(ProxyHandler({}))


def worker(rev, kind, port):
    def request(path):
        with http.open(f"http://127.0.0.1:{port}/{path}", timeout=30) as reply:
            if reply.read() != b"ok":
                raise ValueError("unexpected workerd response")

    with sp.Popen(["workerd", "serve", rev + "/worker.capnp"]) as proc:
        try:
            for _ in range(250):
                try:
                    request("init")
                    break
                except OSError:
                    if proc.poll() is not None:
                        raise
                    time.sleep(0.02)
            else:
                raise TimeoutError("workerd startup")
            start = time.perf_counter()
            request(kind)
            ms = 1000 * (time.perf_counter() - start)
        finally:
            proc.terminate()
            _, status, usage = os.wait4(proc.pid, 0)
            proc.returncode = os.waitstatus_to_exitcode(status)
    return {"ms": ms, "rss": usage.ru_maxrss / 1024}


def browser_rss(driver, existing):
    # Playwright launches multiple processes. Include descendants but omit the driver.
    children = {}
    for process in set(os.listdir("/proc")) - existing:
        if not process.isdecimal():
            continue
        stat = Path("/proc", process, "stat")
        try:
            # The parenthesized process name can itself contain spaces and parentheses.
            fields = stat.read_bytes().rsplit(b") ", 1)[1].split()
        except (FileNotFoundError, ProcessLookupError, PermissionError):
            continue
        parent, pages = int(fields[1]), int(fields[21])
        children.setdefault(parent, []).append((int(stat.parent.name), pages))
    pending = [driver]
    total = 0
    while pending:
        for pid, pages in children.get(pending.pop(), []):
            pending.append(pid)
            total += pages
    return total


def timed(cmd, browser=False):
    # Ignore processes already alive before the driver started. Scanning every
    # stat file can take longer than a browser run on a busy machine.
    if browser:
        existing = set(os.listdir("/proc"))
    start = time.perf_counter()
    with sp.Popen(cmd, stdout=sp.PIPE) as proc:
        if browser:
            peak = 0
            while proc.poll() is None:
                peak = max(peak, browser_rss(proc.pid, existing))
                time.sleep(0.02)
            if not peak and not proc.returncode:
                raise RuntimeError("Could not sample browser memory via /proc")
            rss = peak * os.sysconf("SC_PAGE_SIZE") / 2**20
        out = proc.stdout.read().decode().strip()
        if not browser:
            _, status, usage = os.wait4(proc.pid, 0)
            proc.returncode = os.waitstatus_to_exitcode(status)
            rss = usage.ru_maxrss / 1024
        if proc.returncode:
            raise sp.CalledProcessError(proc.returncode, cmd, out)
        return out, 1000 * (time.perf_counter() - start), rss


def trial(target, rev, kind, url, port):
    if target == "worker":
        return worker(rev, kind, port)
    if target == "cli":
        oid = Path("ids").read_text().split()[0]
        repo = url + "/" + kind
        args = (
            ["peel", repo, oid]
            if kind == "trees"
            else ["list", repo, "v1", "--tags", "--names"]
        )
        out, ms, rss = timed([rev + "/dist/cli.js", *args])
        if kind == "trees":
            if out != oid:
                raise ValueError("unexpected peel target")
        elif (
            set(out.splitlines())
            != {f"v{i}" for i in range(50000) if str(i).startswith("1")}
            or len(out.splitlines()) != 11111
        ):
            raise ValueError("unexpected CLI output")
        return {"ms": ms, "rss": rss}
    if target in BROWSERS:
        out, _, rss = timed(
            [
                "node",
                "browser.mjs",
                target,
                url,
                "single",
                json.dumps([[0, kind, rev]]),
            ],
            True,
        )
        row = json.loads(out)
        return {"ms": row["values"][0], "rss": rss, "version": row["version"]}
    if target == "go-alloc":
        name = "ListManyRefs" if kind == "refs" else "GetLargeTrees"
        out, _, rss = timed(
            [
                rev + "/alloc.test",
                "-repo=" + url + "/" + kind,
                "-test.run=^$",
                "-test.bench=^Benchmark" + name + "$",
                "-test.benchtime=10x",
                "-test.benchmem",
            ],
        )
        parts = next(
            x for x in out.splitlines() if x.startswith("Benchmark" + name)
        ).split()
        return {
            "ms": float(parts[parts.index("ns/op") - 1]) / 1e6,
            "rss": rss,
            "bytes": int(parts[parts.index("B/op") - 1]),
            "allocs": int(parts[parts.index("allocs/op") - 1]),
        }
    commands = {
        "rust": [rev + "/target/release/examples/perf", kind, url + "/" + kind],
        "go": [rev + "/native", kind, url + "/" + kind],
        "component": [rev + "/component", kind, url + "/" + kind],
        "node": ["node", rev + "/runtime.mjs", kind],
        "bun": ["bun", rev + "/runtime.mjs", kind],
        "deno": [
            "deno",
            "run",
            "--allow-read",
            "--allow-net=127.0.0.1",
            rev + "/runtime.mjs",
            kind,
        ],
    }
    out, _, rss = timed(commands[target])
    return {"ms": float(out), "rss": rss}
