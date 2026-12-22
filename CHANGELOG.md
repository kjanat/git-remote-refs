# Changelog

## [Unreleased]

- Copy only matching refs when filtering legacy advertisements in both Wasm bindings.
- Reject Wasm modules missing the streaming exports during JavaScript initialization so callers can retry with a matching module.
- Keep benchmark runs separate and verify Git requests, ref names and sample completeness before reporting results.

## [0.9.0] - 2026-12-22

- Add `mise run bench` to compare latency and peak memory across Rust, both Go clients, JavaScript runtimes, browsers, Cloudflare Workers and the DreamCLI binary. Every target queries a local repository through `git http-backend`. The harness records the tool versions used for each run.
- Stream discovery and ref listings in JavaScript and both Go clients. Rust exposes `DiscoveryDecoder` and `RefListDecoder`. All clients validate the complete response before returning refs.
- The Go component host requires matching `push-discovery` and `push-list` exports. Existing hosts can still pass complete responses.

## [0.8.0] - 2026-12-22

- Add JavaScript `withSession`, `getObjects` and `peelMany` across all entry points. Batches preserve input order, reuse verified objects and recover from filtered pack omissions with up to eight splits per call.
- Reuse one inflater per Rust pack and resolve delta dependencies with a worklist. Add `parse_fetch_objects` for callers that need one owned object per ID. JavaScript ordered wants now share objects with the decoded map.
- Stream fetch responses in JavaScript and both Go clients. Rust exposes `FetchDecoder` for incremental input. Results remain private until verification completes.
- The Go component host now requires the matching component with `begin-fetch` and `fetch-decoder` exports. The new interface returns each object once. Existing hosts can still use `accept-fetch`.
- Both Go modules now share batch logic, HTTP response limits and conformance tests.

## [0.7.0] - 2026-12-21

- Add the Go module `github.com/kjanat/git-remote-refs`. It implements the protocol in Go with only the standard library and offers the `Client` and `Session` methods of `github.com/kjanat/git-remote-refs/go`. `New(httpClient)` and `NewWithOptions(httpClient, options)` take no context, and the clients hold no resources to close. The module in `go/` keeps the WebAssembly component runtime.

## [0.6.2] - 2026-12-21

- Release builds optimize for size, and `wasm-opt -Oz` shrinks the component further. Inflate and SHA hashing build at `opt-level = 3`. The component drops from 260,757 to 183,919 bytes and the JavaScript package's Wasm from 355 KB to 283 KB. On a Ryzen 9 3900X, Go `NewRuntime` falls from 110–111 ms to 86 ms. Fetching an object from a 1.3 MB pack takes 1.38–1.40 s.

## [0.6.1] - 2026-12-21

- The embedded WebAssembly component is 55 KiB smaller. Git pack parsing no longer pulls in generic sorting code ([#114](https://github.com/kjanat/git-remote-refs/pull/114)).
- The Go module requires wacogo v0.8.0.

## [0.6.0] - 2026-12-19

- Go `LoadReleaseRuntime` checks the SHA-256 digest of an external component against the one bundled with the Go module. `LoadRuntime` still accepts compatible custom builds.
- JavaScript hosts can use `bindRemote` from `git-remote-refs/host` to prevent overlapping requests and late callbacks from consuming a retry.
- Fetch replies with requested IDs in a different format from the current discovery now fail with `unsupported-object-format` before pack decoding.

## [0.5.2] - 2026-12-19

- Expose the discovered hash format through Go `Session.ObjectFormat()`, Rust `Discovery::object_format()`, and the component's `remote.object-format` method.
- **Breaking for external Wasm users:** Pin both the Go module and the component to v0.5.2 when upgrading to this patch release. The WIT package name is unchanged, but `LoadRuntime` rejects components missing `remote.object-format` even if you never call `ObjectFormat`. `NewRuntime` bundles a matching component.
- Follow Git’s first `object-format` declaration when a server advertises several formats in protocol v0, v1 or v2.
- Upgrade wacogo and `wacogo-witgen` to v0.7.1. The generated Go bindings now reject invalid enum values for object formats, object kinds, and HTTP methods.

## [0.5.1] - 2026-12-17

- Both Wasm bindings reject overlapping v2 listings and stale replies. Custom hosts must finish each listing before retrying. If the transport fails, call `accept-list` (`acceptList` in JavaScript) with status `0` and an empty body.
- Failed rediscovery now clears previous refs and capabilities in both Wasm bindings.
- Reject empty ref names in protocol v2 replies even when a prefix filter would hide them.
- JavaScript callers can retry `init()` after repairing a failed native Wasm import without restarting the process.

## [0.5.0] - 2026-12-17

- The CLI now rejects `list --names --peeled` with `INVALID_ARGUMENT` and exit code 2. Use either flag on its own.
- Each CLI command shares one discovery session and one deadline across all Git requests. Set `--timeout` in milliseconds (default 30,000). If the deadline expires, the CLI reports `TIMEOUT`. JSON errors preserve the Git error code and HTTP status when available.
- The CLI matches `HEAD` and full ref names such as `refs/heads/master` exactly. It skips ref listing for full object IDs that match the remote’s object format.
- Git protocol v2 listings now validate the entire response before filtering out refs outside the requested prefixes. Repeated calls to `RefList::restrict` keep only the refs covered by every filter.
- Both Wasm bindings clear the previous listing after successful rediscovery and when a new v2 listing starts. If the new listing fails, callers can no longer read stale refs.
- JavaScript `peel` reuses verified objects across fetches when following nested tags. Each call can retain up to 100,000 objects and 256 MiB of payload. Exceeding either limit raises `limit-exceeded`.

## [0.4.0] - 2026-12-15

- Build the npm package with tsdown and TSRS. For direct browser hosting, serve the contents of `dist/` together.
- Add a DreamCLI-powered npm executable to list refs, resolve names and follow tag chains. Library imports still work with optional dependencies omitted.

## [0.3.1] - 2026-12-15

- Mark the npm package as side-effect-free so bundlers can drop unused imports.

## [0.3.0] - 2026-12-15

- Load a Git component into an existing wacogo engine with `LoadRuntime`, including engines shared with WASI Preview 3 guests. Missing or incompatible exports now fail at load time.
- Upgrade wacogo to v0.7.0 and use its prebuilt WIT generator through mise.
- Reject conflicting symbolic ref targets, duplicate refs and bare flush packets in discovery. Empty repositories and empty filtered listings still work.
- Share Git discovery across calls in Go with `Client.WithSession`. Read the original advertisement without disturbing filtered listings. External components must provide the new `remote.advertisement` method.
- Batch exact object reads and tag peeling in Go with `GetObjects` and `PeelMany`. Overlapping tag chains reuse verified objects. Each call retains up to 256 MiB of decoded payload and allows up to eight splits to recover from incomplete packs.
- Reuse one compiled WebAssembly component across independent Go HTTP clients with `NewRuntime` and `Runtime.NewClient`.

## [0.2.0] - 2026-11-30

- Add runtime exports for Bun, Node.js, Deno and Cloudflare Workers while preserving the root API and standalone browser loading.
- Load WebAssembly through native source-phase imports in supported Node.js and Deno versions. Node.js versions without source-phase syntax support retain the filesystem loader.
- Import WebAssembly as a static module in Workers, without consumer initialization code or `nodejs_compat`.
- Share the client implementation across runtime entrypoints.
- Export the raw WebAssembly file at `git-remote-refs/wasm` for direct imports and custom loaders. Direct imports of this extensionless subpath in Wrangler require a `CompiledWasm` module rule.

## [0.1.1] - 2026-11-27

- Clarify how `resolveObject` handles annotated tags, missing objects, and full object IDs in a different hash format. Add regression tests in JavaScript and Go and check the Rust quickstart against the same ref fixtures.
- Update the Go component runtime dependency `wacogo` to 0.3.9 and rebuild the embedded Wasm with `sha2` 0.11.2.

[Release](https://github.com/kjanat/git-remote-refs/releases/tag/v0.1.1)

## [0.1.0] - 2026-11-24

- Add JavaScript `resolveObject` and Go `ResolveObject` to resolve a name and fetch its exact object with one discovery request.
- Bound HTTP response bodies while streaming. JavaScript `maxResponseBytes` and Go `ClientOptions.MaxResponseBytes` configure the limit, which defaults to 264 MiB.
- Correct the Rust quickstart to request every ref candidate used by name resolution and explain incomplete ref coverage.
- Export `git-remote-refs/package.json` for package metadata access.

[Release](https://github.com/kjanat/git-remote-refs/releases/tag/v0.1.0)

## [0.0.0] - 2026-11-23

- Publish the initial JavaScript package, Rust crate, Go module and WebAssembly component, sharing one Rust core.
- Read refs over Git smart HTTP without cloning, resolve short names in Git order, fetch and verify objects, peel tag chains and parse saved ref advertisements.
- Support Git protocol v0 and v2, including peeled tags, symbolic refs and unborn refs. Server-side prefix filtering requires protocol v2. Fetching objects requires v2 with shallow fetch.
- Provide an I/O-free `no_std` Rust API, a Go client without cgo, and JavaScript support for custom fetch implementations, cancellation and standalone browser loading.

[Unreleased]: https://github.com/kjanat/git-remote-refs/compare/v0.9.0...HEAD
[0.9.0]: https://github.com/kjanat/git-remote-refs/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/kjanat/git-remote-refs/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/kjanat/git-remote-refs/compare/v0.6.2...v0.7.0
[0.6.2]: https://github.com/kjanat/git-remote-refs/compare/v0.6.1...v0.6.2
[0.6.1]: https://github.com/kjanat/git-remote-refs/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/kjanat/git-remote-refs/compare/v0.5.2...v0.6.0
[0.5.2]: https://github.com/kjanat/git-remote-refs/compare/v0.5.1...v0.5.2
[0.5.1]: https://github.com/kjanat/git-remote-refs/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/kjanat/git-remote-refs/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/kjanat/git-remote-refs/compare/v0.3.1...v0.4.0
[0.3.1]: https://github.com/kjanat/git-remote-refs/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/kjanat/git-remote-refs/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/kjanat/git-remote-refs/compare/v0.1.1...v0.2.0
[0.1.1]: https://github.com/kjanat/git-remote-refs/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/kjanat/git-remote-refs/compare/v0.0.0...v0.1.0
[0.0.0]: https://github.com/kjanat/git-remote-refs/releases/tag/v0.0.0

<!-- markdownlint-disable-file MD013 -->
