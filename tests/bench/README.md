# Cross-runtime benchmarks

Run `mise run bench` from a full checkout on Linux x86-64. The task compares the pre-streaming revision `947e379` with the committed `HEAD`. It builds both Git snapshots under `target/bench` and leaves your working tree alone. Use trusted revisions because the task runs code from each one.

Install the repository toolchain, Git, tar, Python 3.10+ and the [Playwright Linux dependencies](https://playwright.dev/docs/browsers#install-system-dependencies). The task downloads pinned Node 26.15.1, Bun 1.5.0, Deno 2.9.9, workerd 2026-12-17 and Playwright 1.66.1 with its three browser engines. Each revision supplies its npm lockfile, Rust sources and checked-in Go Wasm component. Allow several GB of temporary space and time for hundreds of browser launches. Only loopback HTTP is used during measurement.

## Reproducing a run

- `BENCH_SMOKE=1 mise run bench` runs one pair per case to check setup and output validation. It writes to `target/bench/smoke/`.
- `BENCH_HEAD=c1c6fb5 mise run bench` selects the exact implementation measured in PR #133. Override `BENCH_BASE` to compare another compatible revision. Both revisions must support streaming fetch and batch lookups.
- To use the original browser controls, set `BENCH_PLAYWRIGHT=1.65.1` and `BENCH_CHROMIUM` to the path of Chromium 156. The older Playwright build supplies Firefox 159 and WebKit 2388. The task also accepts `BENCH_FIREFOX` and `BENCH_WEBKIT` paths for Playwright-compatible builds.

Read `target/bench/summary.md` for medians and `target/bench/samples.jsonl` for individual measurements, revision IDs and browser versions. Save these files before rerunning. Times are milliseconds. RSS and Wasm linear memory are MiB. Go allocation counts and bytes are per operation. The `wasm-input` row compares whole-response and 64 KiB input on the head build.

## Workloads

- `legacy` reads a v0 advertisement. `refs` reads a v2 advertisement followed by ls-refs. Both filter 50,000 tags by two prefixes and check 22,222 matches.
- `trees` reads a Git-generated pack with eight trees of 10,000 entries each. The CLI accepts one prefix and one peel target, so it checks 11,111 names and peels one tree ID from the same pack.
- Rust, Go, the Go component host and `node-file` read local files. The npm clients and CLI use the HTTP fixture server. Workers run in local workerd. CLI timing includes startup and output. Other clients initialize before timing.

The main table uses six fresh processes per revision with alternating order. Linux wait4 measures peak RSS. Browser RSS sums the browser subprocesses sampled roughly every 20 ms, which can count shared pages twice or miss peaks. Supplemental runs cover the Go component tree fetch (12 pairs), Go allocations (10 iterations per process) and Wasm memory (three pairs).

Browser latency checks disable memory polling. `cold` restarts the browser for each operation (16 pairs). `context` opens a new context per operation (24 pairs). `navigation` and `repeat` time two calls per page load (24 pairs). `isolated` randomizes the order of 32 Chromium tree-only pairs. Workloads run serially, pinned to one logical CPU. Each paired change is the median of 100 × (head / base − 1). Brackets show a two-sided sign-test interval with at least 95% nominal coverage when enough pairs are available. Machine load and runtime caching can correlate measurements.
