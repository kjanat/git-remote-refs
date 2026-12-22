# WebAssembly component

Download `git-remote-refs.component.wasm` from a [specific release](https://github.com/kjanat/git-remote-refs/releases). Pin its SHA-256 digest alongside your host version. For the npm package and its WebAssembly loader, see [JavaScript](javascript.md#runtime-setup).

The component exports `kjanat:git-remote-refs/git` and has no imports. The [WIT file](../bindings/component/wit/world.wit) defines the exported world `git-remote-refs` and the matching `host` world for generating host bindings.

## Resolve a GitHub release

Run the [example host](../go/examples/resolve/main.go) from the repository root.
Use the component shipped with your Go module version.
`LoadReleaseRuntime` checks the SHA-256 digest against the component embedded in that module, then checks the interface. CI tests both orders of repeated `object-format` declarations against the file staged for release. To repeat that check from the matching checkout, run `GIT_REMOTE_REFS_COMPONENT=/absolute/path/to/component.wasm go test -count=1 -run '^TestReleaseComponent$' ./go`.

```sh
go run ./go/examples/resolve ./go/git-remote-refs.wasm kjanat/actionlint@v1.17.1
```

The host loads the file into a wacogo engine with `WithAsync()`. It opens one Git session, resolves `v1.17.1` to the annotated tag and fetches its chain. It checks that the target is a commit before printing `220b76cfa568e00ed8b3c476898f849a722b88e2`. The host supplies HTTP. The component still has a synchronous Git interface.

Both Go loaders accept a caller-owned engine, including one running WASI Preview 3 guests. For a trusted custom build, `LoadRuntime(ctx, engine, reader)` checks interface compatibility only. Close the Git runtime before the engine. Other guests keep their own imports and lifetimes. For the embedded component with a private engine, use `NewRuntime(ctx)`.

## Connect the host

The component constructs Git requests. Your host sends each request using the supplied method, URL, headers and body. Return the HTTP status, optional content type and response bytes to the component. Keep the Git protocol headers intact.

| Step     | Host operation                                                                                                                                      |
| -------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| Discover | Construct a `remote` with the repository URL. Send `discovery-request()` and pass the response to `accept-discovery`.                               |
| List     | Call `list-request(prefixes)`. If it returns a request, send it and call `accept-list`. Otherwise the discovery response already supplied the refs. |
| Resolve  | Read `refs()` for exact names. For a short name, use `candidates(name)` as the listing prefixes and then call `resolve(name)`.                      |
| Fetch    | Send `fetch-request(oids)` and pass the response and the same IDs to `accept-fetch`.                                                                |

For incremental discovery, pass each body chunk to `push-discovery`. At HTTP EOF call `accept-discovery` with the status, content type and any remaining bytes. Use `push-list` and `accept-list` the same way for a v2 listing. Use an empty body if you already supplied every byte. The first discovery chunk clears the previous observation. A listing stays private until completion. On transport failure, complete the corresponding operation with status zero and an empty body.

The Go host requires both chunk methods. Older hosts can still pass a complete response to the corresponding `accept` method. The wasm-bindgen names are `pushDiscovery`, `acceptDiscovery`, `pushList` and `acceptList`.

For streaming fetches, call `begin-fetch(status, content-type, oids)` with the IDs from the request. Pass each body chunk to `fetch-decoder.push` and call `finish` once at HTTP EOF. It returns each verified object once, including extras. Index the objects by ID to recover request order. Drop the decoder on success, error or cancellation. The Go host requires these exports and rejects older components. The buffered `accept-fetch` method remains available.

Keep only one discovery in flight per remote. Replies carry no request ID, so a late response can overwrite a newer one. `discovery-request()` only builds a request. Until the first `push-discovery` or `accept-discovery` call, `object-format()` still reads the last accepted discovery. Reading the format leaves pending and completed listings intact.

Every `accept-discovery` call clears the previous format, refs and capabilities before parsing the response. If the transport fails, call `accept-discovery` with status `0`, no content type and an empty body. Expect an error. The format stays unavailable until discovery succeeds again. In JavaScript, use `acceptDiscovery(0, undefined, new Uint8Array())`.

After discovery, `advertisement()` returns the complete v0 ref list or `none` on v2. Reading it leaves both the current filtered list and any pending listing request intact.

Give each request a single completion callback. For a v2 listing, call `accept-list` exactly once. A timeout reported with status zero and an empty body completes that operation even though the call returns an error. For both discovery and listing, stop chunk delivery before reporting cancellation. Suppress every late push and completion, even after a retry starts. The remote has no request ID. A late chunk can corrupt the new decoder and a late completion can consume the new slot. If callbacks cannot be stopped, discard the remote and retry on a new one.

If you accept a discovery response while a listing is in flight, finish that listing with `accept-list` before starting another. The remote rejects the stale reply. These rules also apply to the JavaScript Wasm binding.

Finish or discard outstanding fetches before accepting rediscovery. `accept-fetch` uses the current capabilities. A change of format invalidates the old IDs. Even when the format stays the same, only the host can identify a reply from a previous discovery. Drop discarded replies without calling `accept-fetch`.

Reuse the remote for subsequent calls to the same repository and release it when finished.
If you already know the object IDs, go straight from discovery to fetch.
See [server requirements](protocol.md#server-requirements).

### Serialize exchanges in a JavaScript host

Use `bindRemote` from `git-remote-refs/host` for all HTTP operations on the same handle. It rejects overlapping operations. Return a fresh promise for each request and reject it on cancellation or timeout. Only the first settlement reaches the binding. Use separate handles for concurrent work.

For a [Jco](#use-the-component-from-javascript) remote, `send` below is your transport. It receives a WIT request and resolves to a WIT response record. The arrays hold the arguments to the binding’s `accept` methods.

```js
import { bindRemote } from 'git-remote-refs/host';

const host = bindRemote(remote, async request => [await send(request)], [
  { status: 0, body: new Uint8Array() },
]);
await host.discover();
const heads = await host.list(['refs/heads/']);
```

For wasm-bindgen, return `[status, contentType, body]` and pass `[0, null, new Uint8Array()]` as the third argument. `host.fetch(oids)` keeps the requested IDs with the reply. Avoid mixing these operations with direct `accept*` calls.

## Read the result

A malformed Wasm result can fail during decoding. For example, an invalid `object-format` enum value causes a call error before Go receives a typed result. This differs from `unsupported-object-format`, which reports an unsupported format advertised by a Git server.

`fetched.wanted` contains the exact objects in input order. `fetched.objects` pairs object IDs with all decoded objects, including any tag targets the server included. For an annotated tag, look up its `target` in those pairs before requesting another object.

For a saved v0 advertisement, pass the bytes directly to `parse-advertisement`. This operation needs no remote or HTTP client.

## Use the component from JavaScript

[Jco](https://bytecodealliance.github.io/jco/transpiling.html) can generate JavaScript bindings for the same component Go uses. From the repository root, transpile it into a temporary directory.

```sh
out=$(mktemp -d)
npx --yes --package=@bytecodealliance/jco@1.44.0 jco transpile \
  go/git-remote-refs.wasm --out-dir "${out}" --name git-remote-refs \
  --instantiation sync --no-nodejs-compat
git upload-pack --advertise-refs . >"${out}/refs.bin"
```

Read the checkout’s advertised `HEAD` with Node.js 22.22.2 or newer.
This runs locally without a Git server or WASI shim.

```sh
(
  cd "${out}" && node --input-type=module <<'JS'
import { readFileSync } from 'node:fs';
import { instantiate } from './git-remote-refs.js';

const { git } = instantiate(path => new WebAssembly.Module(readFileSync(path)), {});
const listing = git.parseAdvertisement(readFileSync('refs.bin'));
console.log(new Map(listing.refs).get('HEAD')?.oid);
JS
)
```
