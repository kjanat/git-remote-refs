"""Build both revisions without changing the checkout or including uncommitted edits."""

import json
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


def revisions():
    head = revision(os.getenv("BENCH_HEAD", "HEAD"))
    if base := os.getenv("BENCH_BASE"):
        return {"base": revision(base), "head": head}

    # Compare branch changes even when the upstream branch has advanced.
    upstream = "refs/remotes/origin/master"
    if not sp.run(
        ["git", "show-ref", "--verify", "--quiet", upstream], cwd=ROOT, check=False
    ).returncode:
        fork = sp.check_output(
            ["git", "merge-base", upstream, head], cwd=ROOT, text=True
        ).strip()
        if fork != head:
            return {"base": fork, "head": head}
    return {"base": revision(head + "^"), "head": head}


def tools():
    packages = [
        "@cloudflare/workerd-linux-64@" + os.getenv("BENCH_WORKERD", "latest"),
        "playwright-core@" + os.getenv("BENCH_PLAYWRIGHT", "latest"),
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
    worker = modules / "@cloudflare/workerd-linux-64"
    os.environ["PATH"] = str(worker / "bin") + os.pathsep + os.environ["PATH"]
    versions = {}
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
        flag = "version" if name == "go" else "--version"
        versions[name] = sp.check_output([name, flag], text=True).splitlines()[0]
    for package in (worker, modules / "playwright-core"):
        manifest = json.loads((package / "package.json").read_text())
        versions[manifest["name"]] = manifest["version"]
    print(versions, flush=True)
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
    return versions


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
    run(
        "go",
        "test",
        "-c",
        "-o",
        "alloc.test",
        HERE / "testdata/main.go",
        HERE / "testdata/native.go",
        HERE / "testdata/alloc_test.go",
        cwd=path,
    )
