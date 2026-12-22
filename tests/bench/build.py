"""Build both revisions without changing the checkout or including uncommitted edits."""

import os
import shutil
import subprocess as sp
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[1]
OUT = ROOT / "target/bench"
BROWSERS = ("chromium", "firefox", "webkit")


def run(*args, cwd=None, **kw):
    sp.run(args, cwd=cwd, check=True, **kw)


def revision(ref):
    return sp.check_output(
        ["git", "rev-parse", "--verify", "--end-of-options", ref + "^{commit}"],
        cwd=ROOT,
        text=True,
    ).strip()


def tools():
    packages = [
        "node-linux-x64@26.15.1",
        "@oven/bun-linux-x64@1.5.0",
        "@deno/linux-x64-glibc@2.9.9",
        "@cloudflare/workerd-linux-64@1.20261217.1",
        "playwright-core@" + os.getenv("BENCH_PLAYWRIGHT", "1.66.1"),
    ]
    run(
        "npm",
        "install",
        "--no-audit",
        "--no-fund",
        "--ignore-scripts",
        "--prefix",
        ".",
        *packages,
    )
    modules = Path("node_modules").resolve()
    bins = [
        "node-linux-x64/bin",
        "@oven/bun-linux-x64/bin",
        "@deno/linux-x64-glibc",
        "@cloudflare/workerd-linux-64/bin",
    ]
    os.environ["PATH"] = os.pathsep.join(
        [str(modules / d) for d in bins] + [os.environ["PATH"]]
    )
    for name in (
        "node",
        "bun",
        "deno",
        "workerd",
        "rustc",
        "go",
        "git",
        "wasm-bindgen",
    ):
        run(name, "version" if name == "go" else "--version")
    install = [b for b in BROWSERS if not os.getenv("BENCH_" + b.upper())]
    if install:
        run(
            "node",
            modules / "playwright-core/cli.js",
            "install",
            "--only-shell",
            *install,
        )
    shutil.copy(HERE / "browser.mjs", ".")


def build(label, sha):
    path = Path(label).resolve()
    path.mkdir()
    with sp.Popen(["git", "archive", sha], cwd=ROOT, stdout=sp.PIPE) as archive:
        run("tar", "-x", cwd=path, stdin=archive.stdout)
        if archive.wait():
            raise RuntimeError("git archive failed")
    print(f"Building {label} {sha}", flush=True)
    (path / "examples").mkdir(exist_ok=True)
    shutil.copy(HERE / "perf.rs", path / "examples")
    flags = ["--check-cfg=cfg(stream)"]
    if "DiscoveryDecoder" in (path / "src/lib.rs").read_text():
        flags.append("--cfg=stream")
    run(
        "cargo",
        "rustc",
        "--locked",
        "--release",
        "--example",
        "perf",
        "--",
        *flags,
        cwd=path,
    )
    run(
        "cargo",
        "build",
        "--locked",
        "--release",
        "--package",
        "git-remote-refs-wasm",
        "--target",
        "wasm32-unknown-unknown",
        cwd=path,
    )
    run(
        "wasm-bindgen",
        "--target",
        "web",
        "--out-dir",
        "ts/wasm",
        "target/wasm32-unknown-unknown/release/git_remote_refs_wasm.wasm",
        cwd=path,
    )
    run(
        "npm",
        "ci",
        "--ignore-scripts",
        "--include=optional",
        "--no-audit",
        "--no-fund",
        cwd=path,
    )
    run("../node_modules/.bin/tsdown", cwd=path / "ts")
    for file in ("runtime.mjs", "memory.mjs", "worker.js"):
        shutil.copy(HERE / file, path)
    # The Go host embeds the matching component committed at this revision.
    for variant in ("native", "component"):
        run(
            "go",
            "build",
            "-o",
            variant,
            HERE / "testdata/main.go",
            HERE / f"testdata/{variant}.go",
            cwd=path,
        )
    shutil.copy(ROOT / "stream_benchmark_test.go", path)
    run("go", "test", "-c", "-o", "alloc.test", ".", cwd=path)
