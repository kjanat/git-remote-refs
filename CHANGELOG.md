# Changelog

| Package      | Install or import                                                                                 |
| ------------ | ------------------------------------------------------------------------------------------------- |
| Rust         | [`git-remote-refs`](https://crates.io/crates/git-remote-refs)                                     |
| npm          | [`git-remote-refs`](https://www.npmjs.com/package/git-remote-refs)                                |
| Go with Wasm | [`github.com/kjanat/git-remote-refs/go`](https://pkg.go.dev/github.com/kjanat/git-remote-refs/go) |
| Native Go    | [`github.com/kjanat/git-remote-refs`](https://pkg.go.dev/github.com/kjanat/git-remote-refs)       |

## [Unreleased]

## [0.9.1] - 2026-12-22

### Rust

- Parse large protocol v2 listings with one fewer name lookup per ref while still rejecting duplicate names. ([#136](https://github.com/kjanat/git-remote-refs/pull/136))

### npm

- Filter legacy listings directly from the original advertisement so a prefix query no longer copies every ref into a second Wasm map. ([#136](https://github.com/kjanat/git-remote-refs/pull/136))
- `init()` rejects Wasm modules that lack streaming support. After replacing a stale module on disk, retry `init()` in the same Node.js or Deno process. ([#136](https://github.com/kjanat/git-remote-refs/pull/136))

### Go with Wasm

- Reduce peak memory in the Go Wasm client when filtering refs from legacy Git servers. With 50,000 tags and 22,222 matches, peak RSS fell from 82.9 MiB before streaming to 76.4 MiB. ([#136](https://github.com/kjanat/git-remote-refs/pull/136))

### Native Go

No changes.

## [0.9.0] - 2026-12-22

### Rust

- Feed discovery and protocol v2 ref listings to `DiscoveryDecoder` and `RefListDecoder` in chunks. Both validate the full response before returning results. ([#133](https://github.com/kjanat/git-remote-refs/pull/133))

### npm

- Read discovery and ref listings as streams so large repositories no longer require a separate copy of the entire response body. ([#133](https://github.com/kjanat/git-remote-refs/pull/133))

### Go with Wasm

- Stream discovery and ref listings into the component. Custom components must export `push-discovery` and `push-list`. `NewRuntime` bundles a compatible build. ([#133](https://github.com/kjanat/git-remote-refs/pull/133))

### Native Go

- Decode discovery and ref listings directly from the HTTP response body. Callers still receive a fully validated listing. ([#133](https://github.com/kjanat/git-remote-refs/pull/133))

## [0.8.0] - 2026-12-22

### Rust

- Decode a fetch incrementally with `FetchDecoder`. Objects become available once the pack passes verification. ([#129](https://github.com/kjanat/git-remote-refs/pull/129))
- Use `parse_fetch_objects` to get one owned object per ID. Pack decoding reuses one inflater and resolves dependent deltas as their bases become available. ([#128](https://github.com/kjanat/git-remote-refs/pull/128))

### npm

- Share discovery with `withSession`. Inspect the hash format with `session.objectFormat()` and the original legacy refs with `session.advertisement()`. ([#128](https://github.com/kjanat/git-remote-refs/pull/128))
- Batch reads with `getObjects` and follow multiple tag chains with `peelMany`. Both preserve input order and reuse verified objects. ([#128](https://github.com/kjanat/git-remote-refs/pull/128))
- Recover when a filtered pack omits requested objects by splitting the batch up to eight times per call. ([#128](https://github.com/kjanat/git-remote-refs/pull/128))
- Stream fetch responses into Wasm and return objects only after the pack passes verification. ([#129](https://github.com/kjanat/git-remote-refs/pull/129))

### Go with Wasm

- Stream fetch responses into the component and transfer each decoded object to Go once. External components now need `begin-fetch` and `fetch-decoder`. Older hosts can still call `accept-fetch`. ([#129](https://github.com/kjanat/git-remote-refs/pull/129))

### Native Go

- Decode packs directly from the HTTP response body without buffering the entire response. Objects are returned only after verification. ([#129](https://github.com/kjanat/git-remote-refs/pull/129))

## [0.7.0] - 2026-12-21

### Rust

No changes.

### npm

No changes.

### Go with Wasm

No changes.

### Native Go

- Fetch and verify objects, resolve refs and peel tags using only the Go standard library. The new root module supports SHA-1 and SHA-256 repositories. ([#116](https://github.com/kjanat/git-remote-refs/pull/116))
- Import `github.com/kjanat/git-remote-refs` for the native `Client` and `Session` APIs, including `WithSession`, `GetObjects` and `PeelMany`. Call `New(httpClient)` or `NewWithOptions(httpClient, options)` without a context. Clients require no `Close` call. ([#116](https://github.com/kjanat/git-remote-refs/pull/116))

## [0.6.2] - 2026-12-21

### Rust

No changes.

### npm

- Reduce the Wasm download from 355 KB to 283 KB. ([#121](https://github.com/kjanat/git-remote-refs/pull/121))

### Go with Wasm

- Shrink the bundled component from 260,757 to 183,919 bytes. On a Ryzen 9 3900X, `NewRuntime` startup fell from 110–111 ms to 86 ms. ([#121](https://github.com/kjanat/git-remote-refs/pull/121))

### Native Go

Not yet available.

## [0.6.1] - 2026-12-21

### Rust

No changes.

### npm

No changes.

### Go with Wasm

- Reduce the bundled component by 55 KiB, from 317,324 to 260,757 bytes. ([#114](https://github.com/kjanat/git-remote-refs/pull/114))

### Native Go

Not yet available.

## [0.6.0] - 2026-12-19

### Rust

- Reject fetches with object IDs that disagree with the discovered hash format before decoding the pack. The error is `unsupported-object-format`. ([#108](https://github.com/kjanat/git-remote-refs/pull/108))

### npm

- Use `bindRemote` from `git-remote-refs/host` to prevent overlapping requests and keep late callbacks from completing a retry. ([#108](https://github.com/kjanat/git-remote-refs/pull/108))
- Report `unsupported-object-format` before decoding a pack if the requested IDs use the wrong hash format. ([#108](https://github.com/kjanat/git-remote-refs/pull/108))

### Go with Wasm

- Use `LoadReleaseRuntime` to check an external component against the bundled component’s SHA-256 digest. Use `LoadRuntime` for compatible custom builds. ([#108](https://github.com/kjanat/git-remote-refs/pull/108))
- Report `unsupported-object-format` before decoding a pack if the requested IDs use the wrong hash format. ([#108](https://github.com/kjanat/git-remote-refs/pull/108))

### Native Go

Not yet available.

## [0.5.2] - 2026-12-19

### Rust

- Read the repository’s hash format through `Discovery::object_format()` for both legacy and v2 servers. ([#101](https://github.com/kjanat/git-remote-refs/pull/101))
- Follow Git’s first `object-format` declaration when a server advertises several formats. ([#106](https://github.com/kjanat/git-remote-refs/pull/106))

### npm

- Use the first advertised `object-format` when a server lists several, matching Git. ([#106](https://github.com/kjanat/git-remote-refs/pull/106))

### Go with Wasm

- Check whether a repository uses SHA-1 or SHA-256 with `Session.ObjectFormat()`. ([#101](https://github.com/kjanat/git-remote-refs/pull/101))
- **Breaking change for external components.** Upgrade the module and component together. `LoadRuntime` requires `remote.object-format` even if your code never calls it. `NewRuntime` includes a matching component. ([#101](https://github.com/kjanat/git-remote-refs/pull/101))
- Use the first advertised `object-format` when a server lists several, matching Git. ([#106](https://github.com/kjanat/git-remote-refs/pull/106))

### Native Go

Not yet available.

## [0.5.1] - 2026-12-17

### Rust

- Reject empty ref names in v2 replies even when a prefix filter would hide them. ([#97](https://github.com/kjanat/git-remote-refs/pull/97))

### npm

- Reject empty v2 ref names even outside the requested prefixes. ([#97](https://github.com/kjanat/git-remote-refs/pull/97))
- Retry `init()` after repairing a failed native Wasm import without restarting the process. ([#97](https://github.com/kjanat/git-remote-refs/pull/97))
- Reject overlapping listings and stale replies. Failed rediscovery clears previous refs and capabilities. Custom hosts must call `acceptList` with status `0` and an empty body after transport failure. ([#97](https://github.com/kjanat/git-remote-refs/pull/97))

### Go with Wasm

- Reject empty v2 ref names even outside the requested prefixes. ([#97](https://github.com/kjanat/git-remote-refs/pull/97))
- Reject overlapping listings and stale replies. Failed rediscovery clears previous refs and capabilities. Custom hosts must call `accept-list` with status `0` and an empty body after transport failure. ([#97](https://github.com/kjanat/git-remote-refs/pull/97))

### Native Go

Not yet available.

## [0.5.0] - 2026-12-17

### Rust

- Validate the entire v2 listing before filtering. Repeated calls to `RefList::restrict` now keep only refs covered by every filter. ([#87](https://github.com/kjanat/git-remote-refs/pull/87))

### npm

- The CLI shares one discovery request and one deadline per command. Set `--timeout` in milliseconds (default 30,000). Timeouts report `TIMEOUT`. JSON errors include the Git error code and HTTP status when available. ([#87](https://github.com/kjanat/git-remote-refs/pull/87))
- The CLI matches `HEAD` and full ref names exactly and skips listing for full IDs in the repository’s hash format. Combining `list --names --peeled` now exits with code 2. ([#87](https://github.com/kjanat/git-remote-refs/pull/87))
- Reuse verified objects when `peel` follows nested tags. A call that exceeds 100,000 retained objects or 256 MiB of payload fails with `limit-exceeded`. ([#87](https://github.com/kjanat/git-remote-refs/pull/87))
- Clear stale refs after rediscovery and when a new v2 listing begins. Malformed refs outside the requested prefixes now fail the listing. ([#87](https://github.com/kjanat/git-remote-refs/pull/87))

### Go with Wasm

- Clear stale refs after rediscovery and when a new v2 listing begins. Malformed refs outside the requested prefixes now fail the listing. ([#87](https://github.com/kjanat/git-remote-refs/pull/87))

### Native Go

Not yet available.

## [0.4.0] - 2026-12-15

### Rust

No changes.

### npm

- Run `git-remote-refs list`, `get` and `peel` from the terminal. The DreamCLI executable accepts GitHub shortcuts such as `owner/repo` and supports JSON output. ([#68](https://github.com/kjanat/git-remote-refs/pull/68))
- For direct browser hosting, serve the contents of `dist/` together. Library imports work with optional CLI dependencies omitted. ([#68](https://github.com/kjanat/git-remote-refs/pull/68))

### Go with Wasm

No changes.

### Native Go

Not yet available.

## [0.3.1] - 2026-12-15

### Rust

No changes.

### npm

- Bundlers can drop unused imports from the npm package through tree shaking. ([#65](https://github.com/kjanat/git-remote-refs/pull/65))

### Go with Wasm

No changes.

### Native Go

Not yet available.

## [0.3.0] - 2026-12-15

### Rust

- Reject duplicate refs, conflicting symbolic targets and discovery replies containing only a flush packet. Valid empty repositories and empty filtered listings still work. ([#62](https://github.com/kjanat/git-remote-refs/pull/62))

### npm

- Reject duplicate ref names and conflicting symbolic targets during discovery. ([#62](https://github.com/kjanat/git-remote-refs/pull/62))

### Go with Wasm

- Reject duplicate ref names and conflicting symbolic targets during discovery. ([#62](https://github.com/kjanat/git-remote-refs/pull/62))
- Share discovery across calls with `Client.WithSession`. Use `GetObjects` and `PeelMany` to batch reads and reuse objects across tag chains. ([#50](https://github.com/kjanat/git-remote-refs/pull/50))
- Recover omitted objects with up to eight batch splits per call. Each call retains up to 100,000 objects and 256 MiB of decoded payload. ([#62](https://github.com/kjanat/git-remote-refs/pull/62))
- Compile the component once with `NewRuntime` and share it across HTTP clients with `Runtime.NewClient`. ([#50](https://github.com/kjanat/git-remote-refs/pull/50))
- Load a component into an existing wacogo engine with `LoadRuntime`. Read the original ref advertisement with `Session.Advertisement()` without disturbing a filtered listing. ([#58](https://github.com/kjanat/git-remote-refs/pull/58))
- External components must provide `remote.advertisement`. Missing or incompatible exports now fail at load time. ([#58](https://github.com/kjanat/git-remote-refs/pull/58), [#62](https://github.com/kjanat/git-remote-refs/pull/62))

### Native Go

Not yet available.

## [0.2.0] - 2026-11-30

### Rust

No changes.

### npm

- Import the package directly in Bun, Node.js, Deno and Cloudflare Workers. Workers load Wasm without manual initialization or `nodejs_compat`. ([#36](https://github.com/kjanat/git-remote-refs/pull/36))
- Node.js and Deno use native Wasm imports where supported. Older Node.js versions fall back to reading the file from disk. ([#36](https://github.com/kjanat/git-remote-refs/pull/36))
- Import `git-remote-refs/wasm` for a custom loader. In Wrangler, add a `CompiledWasm` rule for this extensionless path. ([#36](https://github.com/kjanat/git-remote-refs/pull/36))

### Go with Wasm

No changes.

### Native Go

Not yet available.

## [0.1.1] - 2026-11-27

### Rust

No changes.

### npm

- Clarified how `resolveObject` handles missing targets. An unmatched name returns an undefined `object`. A full ID in the repository’s hash format that the server cannot supply raises a `remote` error. ([#20](https://github.com/kjanat/git-remote-refs/pull/20))

### Go with Wasm

No changes.

### Native Go

Not yet available.

## [0.1.0] - 2026-11-24

### Rust

No changes.

### npm

- Resolve a name and fetch its exact object with one discovery request using `resolveObject`. For annotated tags, this returns the tag itself. Use `peel` to follow it. ([#15](https://github.com/kjanat/git-remote-refs/pull/15))
- Limit each successful HTTP response with `maxResponseBytes`. The default is 264 MiB. ([#17](https://github.com/kjanat/git-remote-refs/pull/17))
- Read package metadata through `git-remote-refs/package.json`. ([`aad05db`](https://github.com/kjanat/git-remote-refs/commit/aad05dbc6957b5681306cf6b4fd08d6a97412f37))

### Go with Wasm

- Resolve a name and fetch its exact object with one discovery request using `ResolveObject`. For annotated tags, this returns the tag itself. Use `Peel` to follow it. ([#15](https://github.com/kjanat/git-remote-refs/pull/15))
- Limit each successful HTTP response with `ClientOptions.MaxResponseBytes`. The default is 264 MiB. ([#17](https://github.com/kjanat/git-remote-refs/pull/17))

### Native Go

Not yet available.

## [0.0.0] - 2026-11-23

### Rust

- Build Git smart HTTP requests and parse responses in a `no_std` crate with caller-provided I/O. List refs over protocols v0 and v2, resolve names in Git order and parse saved advertisements. ([`e806079`](https://github.com/kjanat/git-remote-refs/commit/e80607931513b623d82c5608d3121f31ce13d40f))
- Fetch and verify commits, trees, blobs and tags from SHA-1 and SHA-256 repositories. Object fetching requires protocol v2 with shallow fetch support. ([`e806079`](https://github.com/kjanat/git-remote-refs/commit/e80607931513b623d82c5608d3121f31ce13d40f))

### npm

- List refs, look up exact names and resolve short names without cloning. Use `getObject` to read an object and `peel` to follow annotated tags. ([`e806079`](https://github.com/kjanat/git-remote-refs/commit/e80607931513b623d82c5608d3121f31ce13d40f))
- Load Wasm automatically in the browser. Supply a custom `fetch` implementation or cancel requests with an `AbortSignal`. ([`65dc33c`](https://github.com/kjanat/git-remote-refs/commit/65dc33c612a5e5b768ea61165177b8cde84497d0), [`e806079`](https://github.com/kjanat/git-remote-refs/commit/e80607931513b623d82c5608d3121f31ce13d40f))

### Go with Wasm

- List and resolve remote refs, parse saved advertisements, fetch verified objects and peel tags with an embedded Wasm component. Supply your own `http.Client` and cancel requests through Go contexts. No cgo is required. ([`cd24971`](https://github.com/kjanat/git-remote-refs/commit/cd2497188aebf8a734838f2fc7f326f9b7e60ff2))

### Native Go

Not yet available.

[Unreleased]: https://github.com/kjanat/git-remote-refs/compare/v0.9.1...HEAD
[0.9.1]: https://github.com/kjanat/git-remote-refs/compare/v0.9.0...v0.9.1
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
