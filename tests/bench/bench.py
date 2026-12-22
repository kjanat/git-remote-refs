"""Run from the root with mise run bench."""

import json
import os
import random
import subprocess as sp
import sys
import tempfile
from pathlib import Path

from build import BROWSERS, HERE, OUT, build, revisions, run, tools
from http_fixture import serve
from measure import timed, trial
from report import summarize

SMOKE = os.getenv("BENCH_SMOKE") == "1"
KINDS = ("legacy", "refs", "trees")
REVS = ("base", "head")


def order(i):
    return REVS if i % 2 == 0 else REVS[::-1]


def cases():
    for target in (
        "rust",
        "go",
        "component",
        "node",
        "bun",
        "deno",
        "worker",
        "cli",
        *BROWSERS,
        "go-alloc",
        "component-repeat",
    ):
        kinds = KINDS
        if target == "go-alloc":
            kinds = KINDS[1:]
        if target == "component-repeat":
            kinds = ("trees",)
        count = 12 if target == "component-repeat" else 6
        for kind in kinds:
            yield (target, kind), 1 if SMOKE else count


def expected():
    counts = dict(cases())
    counts["wasm-input", "refs"] = 1 if SMOKE else 3
    for name in BROWSERS:
        counts[name + "-cold", "legacy" if name == "chromium" else "refs"] = (
            1 if SMOKE else 16
        )
        for mode in ("context", "navigation", "repeat"):
            for kind in KINDS:
                counts[name + "-" + mode, kind] = 1 if SMOKE else 24
    counts["chromium-isolated", "trees"] = 1 if SMOKE else 32
    return counts


def matrix(url, port, record):
    for (target, kind), count in cases():
        print(target, kind, flush=True)
        for i in range(count):
            for rev in order(i):
                metrics = trial(target.removesuffix("-repeat"), rev, kind, url, port)
                record(target, kind, i, rev, **metrics)
    for i in range(1 if SMOKE else 3):
        for mode in ("buffer", "stream"):
            out, _, rss = timed(["node", "head/memory.mjs", mode, url + "/refs"])
            record("wasm-input", "refs", i, mode, linear=float(out), rss=rss)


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
            "This harness needs Linux x86-64 for /proc, CPU affinity and the workerd binary."
        )
    shas = revisions()
    out = OUT / "smoke" if SMOKE else OUT
    out.mkdir(parents=True, exist_ok=True)
    out = Path(tempfile.mkdtemp(prefix="run-", dir=out))
    print(out, flush=True)
    cpus = sorted(os.sched_getaffinity(0))
    with tempfile.TemporaryDirectory(dir=OUT) as tmp:
        os.chdir(tmp)
        os.environ.pop("CARGO_TARGET_DIR", None)
        versions = tools()
        (out / "versions.json").write_text(json.dumps(versions, indent=2) + "\n")
        for rev, sha in shas.items():
            build(rev, sha)
        run(sys.executable, HERE / "fixtures.py")
        with serve(versions["workerd"].split()[-1]) as (url, port):
            os.sched_setaffinity(0, [cpus[-1]])
            with (
                (out / "samples.jsonl").open("w") as log,
                open("requests.log") as requests,
            ):

                def record(target, kind, i, rev, **metrics):
                    sequence = (
                        ["legacy GET /info/refs"]
                        if kind == "legacy"
                        else [
                            f"{kind} GET /info/refs version=2",
                            f"{kind} POST /git-upload-pack version=2",
                        ]
                    )
                    if target == "go-alloc":
                        sequence *= 10
                    actual = [requests.readline().strip() for _ in sequence]
                    if actual != sequence:
                        raise ValueError(
                            f"{target} {kind} {rev}: unexpected Git requests {actual}"
                        )
                    print(
                        json.dumps(
                            dict(
                                **shas,
                                requests=actual,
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
                if requests.readline():
                    raise ValueError("unexpected extra Git traffic")
        os.chdir(OUT)
    summarize(out, expected(), shas)


if __name__ == "__main__":
    main()
