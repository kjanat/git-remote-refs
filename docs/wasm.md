# WebAssembly component

Download [git-remote-refs.component.wasm](https://github.com/kjanat/git-remote-refs/releases/latest/download/git-remote-refs.component.wasm) or choose a [specific release](https://github.com/kjanat/git-remote-refs/releases). For the npm package and its WebAssembly loader, see [JavaScript](javascript.md#runtime-setup).

The component exports `kjanat:git-remote-refs/git` and has no imports. The [WIT file](../bindings/component/wit/world.wit) defines the exported world `git-remote-refs` and the matching `host` world for generating host bindings.

## Connect the host

The component constructs Git requests. Your host sends each request using the supplied method, URL, headers and body. Return the HTTP status, optional content type and response bytes to the component. Keep the Git protocol headers intact.

| Step     | Host operation                                                                                                                                      |
| -------- | --------------------------------------------------------------------------------------------------------------------------------------------------- |
| Discover | Construct a `remote` with the repository URL. Send `discovery-request()` and pass the response to `accept-discovery`.                               |
| List     | Call `list-request(prefixes)`. If it returns a request, send it and call `accept-list`. Otherwise the discovery response already supplied the refs. |
| Resolve  | Read `refs()` for exact names. For a short name, use `candidates(name)` as the listing prefixes and then call `resolve(name)`.                      |
| Fetch    | Send `fetch-request(oids)` and pass the response and the same IDs to `accept-fetch`.                                                                |

Reuse the remote for subsequent calls to the same repository and release it when finished. If you already know the object IDs, go straight from discovery to fetch. See [server requirements](protocol.md#server-requirements).

## Read the result

`fetched.wanted` contains the exact objects in input order. `fetched.objects` pairs object IDs with all decoded objects, including any tag targets the server included. For an annotated tag, look up its `target` in those pairs before requesting another object.

For a saved v0 advertisement, pass the bytes directly to `parse-advertisement`. This operation needs no remote or HTTP client.
