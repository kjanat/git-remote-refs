"""Run from the root with mise run bench."""

import json
import os
import random
import subprocess as sp
import sys
import tempfile

from build import BROWSERS, HERE, OUT, build, revision, run, tools
from http_fixture import serve
from measure import timed, trial
from report import summarize

SMOKE = os.getenv("BENCH_SMOKE") == "1"
KINDS = ("legacy", "refs", "trees")
REVS = ("base", "head")


def order(i):
    return REVS if i % 2 == 0 else REVS[::-1]


def matrix(url, port, record):
    for target in (
        "rust",
        "go",
        "component",
        "node-file",
        "node",
        "bun",
        "deno",
        "worker",
        "cli",
        *BROWSERS,
        "go-alloc",
        "component-repeat",
    ):
        print(target, flush=True)
        kinds = KINDS
        if target == "go-alloc":
            kinds = KINDS[1:]
        if target == "component-repeat":
            kinds = ("trees",)
        count = 12 if target == "component-repeat" else 6
        for i in range(1 if SMOKE else count):
            for kind in kinds:
                for rev in order(i):
                    metrics = trial(
                        target.removesuffix("-repeat"), rev, kind, url, port
                    )
                    record(target, kind, i, rev, **metrics)
    for i in range(1 if SMOKE else 3):
        for mode in ("buffer", "stream"):
            out, _, rss = timed(["node", "head/memory.mjs", mode])
            record("wasm-input", "refs", i, mode, linear=float(out.split()[1]), rss=rss)


def browsers(url, record):
    # Disable RSS polling for latency comparisons. Rotate workload and revision order.
    for name in BROWSERS:
        print("Paired", name, flush=True)

        def batch(mode, jobs, name=name):
            out = sp.check_output(
                ["node", "browser.mjs", name, url, mode, json.dumps(jobs)], text=True
            )
            rows = [json.loads(line) for line in out.splitlines()]
            if len(rows) != len(jobs):
                raise ValueError("incomplete browser results")
            for row in rows:
                for index, value in enumerate(row["values"]):
                    record(
                        name + "-" + ("repeat" if index else mode),
                        row["kind"],
                        row["i"],
                        row["rev"],
                        ms=value,
                        version=row["version"],
                    )

        for i in range(1 if SMOKE else 16):
            for rev in order(i):
                batch("cold", [(i, "legacy" if name == "chromium" else "refs", rev)])
        jobs = [
            (i, KINDS[(i + j) % 3], rev)
            for i in range(1 if SMOKE else 24)
            for j in range(3)
            for rev in order(i + j)
        ]
        batch("context", jobs)
        batch("navigation", jobs)
        if name == "chromium":
            flips = random.Random(133).sample([0, 1] * 16, 32)
            batch(
                "isolated",
                [
                    (i, "trees", rev)
                    for i, flip in enumerate(flips[:1] if SMOKE else flips)
                    for rev in order(flip)
                ],
            )


def main():
    if sys.platform != "linux" or os.uname().machine != "x86_64":
        sys.exit(
            "This harness needs Linux x86-64 for /proc, CPU affinity and the pinned runtimes."
        )
    shas = {
        "base": revision(
            os.getenv("BENCH_BASE", "947e379d142785741a8b4d28281b4275f4ad936b")
        ),
        "head": revision(os.getenv("BENCH_HEAD", "HEAD")),
    }
    out = OUT / "smoke" if SMOKE else OUT
    out.mkdir(parents=True, exist_ok=True)
    cpus = sorted(os.sched_getaffinity(0))
    with tempfile.TemporaryDirectory(dir=OUT) as tmp:
        os.chdir(tmp)
        os.environ.pop("CARGO_TARGET_DIR", None)
        tools()
        for rev, sha in shas.items():
            build(rev, sha)
        run(sys.executable, HERE / "fixtures.py")
        server, port = serve()
        try:
            os.sched_setaffinity(0, [cpus[-1]])
            url = f"http://127.0.0.1:{server.server_port}"
            with (out / "samples.jsonl").open("w") as log:

                def record(target, kind, i, rev, **metrics):
                    print(
                        json.dumps(
                            dict(
                                **shas,
                                target=target,
                                kind=kind,
                                i=i,
                                rev=rev,
                                **metrics,
                            )
                        ),
                        file=log,
                        flush=True,
                    )

                matrix(url, port, record)
                browsers(url, record)
        finally:
            server.shutdown()
            server.server_close()
            os.chdir(OUT)
    summarize(out)


if __name__ == "__main__":
    main()
