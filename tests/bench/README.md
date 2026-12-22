# Cross-runtime benchmarks

Run `mise run bench` from a full checkout on Linux x86-64. The task compares committed `HEAD` with its merge base with the local `origin/master` ref. When that ref is missing or already contains the selected head, the comparison starts at the head's first parent. It builds both Git snapshots under `target/bench` and leaves your working tree alone. Use trusted revisions because the task runs code from each one.

Install the repository toolchain, Git, curl, tar, Python 3.10+ and the [Playwright Linux dependencies](https://playwright.dev/docs/browsers#install-system-dependencies). Node, Bun and Deno come from the active mise environment. The task resolves the latest npm releases of Playwright and workerd once for both snapshots. It installs the matching browser engines and uses workerd’s release date as the Worker compatibility date. Each revision supplies its npm lockfile, Rust sources and checked-in Go Wasm component. Allow several GB of temporary space and time for hundreds of browser launches. Only loopback HTTP is used during measurement.

## Reproducing a run

- `BENCH_SMOKE=1 mise run bench` runs one pair per case to check setup and output validation. It writes to `target/bench/smoke/`.
- Set `BENCH_BASE` and `BENCH_HEAD` to compare specific Git revisions. Both need streaming fetch and batch lookups. The head also needs incremental listings for the Wasm input comparison.
- To repeat a historical run, select the recorded Node, Bun and Deno versions in mise. Set `BENCH_PLAYWRIGHT` and `BENCH_WORKERD` to the recorded npm versions of `playwright-core` and `@cloudflare/workerd-linux-64`. Set `BENCH_CHROMIUM`, `BENCH_FIREFOX` or `BENCH_WEBKIT` to an executable path to use a specific Playwright-compatible browser.

Each invocation prints its own `run-*` directory under `target/bench/` or `target/bench/smoke/`. Read `versions.json` for the resolved tools and `samples.jsonl` for individual measurements, revisions, browser versions and the HTTP requests delivered to Git. The harness writes `summary.md` only after verifying the request sequences and checking for duplicate, missing or mixed-revision samples. Times are milliseconds. RSS and Wasm linear memory are MiB. Go allocation counts and bytes are per operation. The `wasm-input` row compares whole-response and streamed input in chunks up to 64 KiB on the head build.

## Workloads

Every measured operation contacts a local bare repository through `git http-backend`. Git creates a blob, writes eight trees with `git mktree`, and installs 50,000 lightweight tags pointing at those trees with `git update-ref --stdin`. The two revisions share this read-only workload. Git handles protocol negotiation, ref selection, pack generation and sideband framing.

- `legacy` reads a v0 advertisement. `refs` reads a v2 advertisement followed by ls-refs. The server drops the Git-Protocol request header on the legacy route, so the client filters the full advertisement. On v2 Git can filter by prefix on the server. Both paths check 22,222 matches.
- `trees` reads a Git-generated pack with eight trees of 10,000 entries each. The CLI checks 11,111 names for one prefix. Its tree workload peels a single tree ID and checks the printed result.
- The Rust driver passes each core request to curl. Go uses net/http. JavaScript uses Fetch, including a service binding for local workerd. Timings include Git server work, loopback HTTP and client decoding. Rust timings include spawning curl. CLI timing also includes startup and output. The Git server runs outside the client memory measurement.

The main table uses six fresh processes per revision with alternating order. Linux wait4 measures peak RSS. Browser RSS sums the browser subprocesses sampled roughly every 20 ms, which can count shared pages twice or miss peaks. Supplemental runs cover the Go component tree fetch (12 pairs), Go allocations (10 iterations per process) and Wasm memory (three pairs).

Browser latency checks disable memory polling. `cold` restarts the browser for each operation (16 pairs). `context` opens a new context per operation (24 pairs). `navigation` and `repeat` time two calls per page load (24 pairs). `isolated` randomizes the order of 32 Chromium tree-only pairs. Workloads run serially, pinned to one logical CPU. Each paired change is the median of 100 × (head / base − 1). Brackets show a two-sided sign-test interval with at least 95% nominal coverage when enough pairs are available. Machine load and runtime caching can correlate measurements.
