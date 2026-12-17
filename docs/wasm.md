# WebAssembly component

Download [git-remote-refs.component.wasm](https://github.com/kjanat/git-remote-refs/releases/latest/download/git-remote-refs.component.wasm) or choose a [specific release](https://github.com/kjanat/git-remote-refs/releases). For the npm package and its WebAssembly loader, see [JavaScript](javascript.md#runtime-setup).

The component exports `kjanat:git-remote-refs/git` and has no imports. The [WIT file](../bindings/component/wit/world.wit) defines the exported world `git-remote-refs` and the matching `host` world for generating host bindings.

## Resolve a GitHub release

Run the [example host](../go/examples/resolve/main.go) from the repository root. If you use a downloaded component, match it to the Go module version. `LoadRuntime` checks the exported interface before returning a runtime. Older components without `remote.advertisement` will fail this check.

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

After discovery, `advertisement()` returns the complete v0 ref list or `none` on v2. Reading it leaves both the current filtered list and any pending listing request intact.

Reuse the remote for subsequent calls to the same repository and release it when finished. If you already know the object IDs, go straight from discovery to fetch. See [server requirements](protocol.md#server-requirements).

## Read the result

`fetched.wanted` contains the exact objects in input order. `fetched.objects` pairs object IDs with all decoded objects, including any tag targets the server included. For an annotated tag, look up its `target` in those pairs before requesting another object.

For a saved v0 advertisement, pass the bytes directly to `parse-advertisement`. This operation needs no remote or HTTP client.

## Use the component from JavaScript

[Jco](https://bytecodealliance.github.io/jco/transpiling.html) can generate JavaScript bindings for the same component Go uses. From the repository root, transpile it into a temporary directory.

```sh
out=$(mktemp -d)
npx --yes --package=@bytecodealliance/jco@1.43.0 jco transpile \
  go/git-remote-refs.wasm --out-dir "$out" --name git-remote-refs \
  --instantiation sync --no-nodejs-compat
```

The output contains an ES module, TypeScript declarations, and three core Wasm files. Call `instantiate` with a callback that returns each compiled `WebAssembly.Module` by filename and an empty imports object. The generated module needs no WASI shim.

A Git protocol v2 fixture resolved `HEAD` in Node.js 22 and 26, Bun, Deno, Chromium, and workerd. The workerd test loaded all three Wasm modules as static imports without `nodejs_compat`. The npm package currently uses `wasm-bindgen`. Switching it to Jco would require adapting the HTTP wrappers for `getRef()` and `resolveObject()` and checking the packaged entry points in each runtime.
