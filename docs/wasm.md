# WebAssembly component

Download [git-remote-refs.component.wasm](https://github.com/kjanat/git-remote-refs/releases/latest/download/git-remote-refs.component.wasm) or choose a [specific release](https://github.com/kjanat/git-remote-refs/releases). For the npm package and its WebAssembly loader, see [JavaScript](javascript.md#runtime-setup).

The component exports `kjanat:git-remote-refs/git` and has no imports. The [WIT file](../bindings/component/wit/world.wit) defines the exported world `git-remote-refs` and the matching `host` world for generating host bindings.

## Resolve a GitHub release

Run the [example host](../go/examples/resolve/main.go) from the repository root.
Use the component shipped with your Go module version.
`LoadRuntime` checks the interface when it loads the file.

```sh
go run ./go/examples/resolve ./go/git-remote-refs.wasm kjanat/actionlint@v1.17.1
```

The host loads the file into a wacogo engine with `WithAsync()`. It opens one Git session, resolves `v1.17.1` to the annotated tag and fetches its chain. It checks that the target is a commit before printing `220b76cfa568e00ed8b3c476898f849a722b88e2`. The host supplies HTTP. The component still has a synchronous Git interface.

Use `LoadRuntime(ctx, engine, reader)` when the host already owns an engine, including a host running WASI Preview 3 guests. Close the Git runtime before the engine. Other guests keep their own imports and lifetimes. For the embedded component with a private engine, use `NewRuntime(ctx)`.

## Connect the host

The component constructs Git requests. Your host sends each request using the supplied method, URL, headers and body. Return the HTTP status, optional content type and response bytes to the component. Keep the Git protocol headers intact.

| Step     | Host operation                                                                                                                                      |
| -------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| Discover | Construct a `remote` with the repository URL. Send `discovery-request()` and pass the response to `accept-discovery`.                               |
| List     | Call `list-request(prefixes)`. If it returns a request, send it and call `accept-list`. Otherwise the discovery response already supplied the refs. |
| Resolve  | Read `refs()` for exact names. For a short name, use `candidates(name)` as the listing prefixes and then call `resolve(name)`.                      |
| Fetch    | Send `fetch-request(oids)` and pass the response and the same IDs to `accept-fetch`.                                                                |

After discovery, `object-format()` returns the negotiated hash format without listing refs. Hosts that require this method must use a component that exports it.

After discovery, `advertisement()` returns the complete v0 ref list or `none` on v2. Reading it leaves both the current filtered list and any pending listing request intact.

Each remote accepts one v2 listing at a time. Finish it with one `accept-list` call.
If the transport fails, send status zero and an empty body.
The call returns an error and releases the slot for a retry.

Every `accept-discovery` call invalidates previous refs and capabilities.
If discovery fails, retry it. If a listing was in flight, finish it before starting another.
The remote rejects the old reply. These rules also apply to the JavaScript Wasm binding.

Reuse the remote for subsequent calls to the same repository and release it when finished.
If you already know the object IDs, go straight from discovery to fetch.
See [server requirements](protocol.md#server-requirements).

## Read the result

`fetched.wanted` contains the exact objects in input order. `fetched.objects` pairs object IDs with all decoded objects, including any tag targets the server included. For an annotated tag, look up its `target` in those pairs before requesting another object.

For a saved v0 advertisement, pass the bytes directly to `parse-advertisement`. This operation needs no remote or HTTP client.

## Use the component from JavaScript

[Jco](https://bytecodealliance.github.io/jco/transpiling.html) can generate JavaScript bindings for the same component Go uses. From the repository root, transpile it into a temporary directory.

```sh
out=$(mktemp -d)
npx --yes --package=@bytecodealliance/jco@1.43.0 jco transpile \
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
