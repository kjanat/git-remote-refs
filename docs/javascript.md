# JavaScript and TypeScript

```sh
npm install git-remote-refs
```

```js
import { resolveObject } from 'git-remote-refs';

const repo = 'https://github.com/denoland/setup-deno.git';
const { resolution, object } = await resolveObject(repo, 'v2');
console.log(resolution);
console.log(object?.kind, object?.oid);
```

## Choose an operation

| Function                       | Returns                                                                                                                           |
| ------------------------------ | --------------------------------------------------------------------------------------------------------------------------------- |
| `listRefs(repo, { prefixes })` | Every advertised ref with its `oid`, `peeled` tag target and `symrefTarget`, plus unborn symrefs such as `HEAD` of an empty repo. |
| `getRef(repo, name)`           | The ref with exactly this full name, or `undefined`.                                                                              |
| `resolve(repo, name)`          | The ref Git's `rev-parse` would pick for a short name, or the object for a full ID in the repository’s object format.             |
| `resolveObject(repo, name)`    | The resolution and exact object, using one discovery request.                                                                     |
| `getObject(repo, oid)`         | The commit, tag, tree or blob with this ID, checked against its hash.                                                             |
| `peel(repo, oid)`              | The chain of tags from `oid` to the first object that is not a tag.                                                               |
| `parseAdvertisement(bytes)`    | The refs in a saved `info/refs` response.                                                                                         |

`resolveObject` sets `object` to `undefined` for a name with no match. A full object ID in the repository’s object format resolves to `kind: 'object'`. If the server lacks that object, `resolveObject` rejects with `remote`. An annotated tag resolves to the tag object itself. Use `peel` to follow the tag to its target.

For an exact match, pass the full name to `getRef`. For a short name, `resolve` follows [Git’s lookup order](protocol.md#name-resolution). Check the result’s `kind` before reading its fields.

- `ref` gives the selected `name`, its `ref` and any other matching names in `others`.
- `object` gives the full `oid` and matching ref names in `refs`.
- `not-found` means no ref matched.

## HTTP and errors

Remote calls accept `{ fetch, signal, maxResponseBytes }` for a custom HTTP client, cancellation, and a per-response byte limit. Zero or an omitted limit selects 264 MiB. Errors carry a `code`, such as `not-found`, `auth-required` or `remote`, and HTTP failures carry a `status`. GitHub can return `401` for a missing repository.

Names, emails and messages are decoded as UTF-8. Text that is not valid UTF-8 also comes with its original bytes in `nameBytes`, `emailBytes` or `messageBytes`.

## Runtime setup

Node.js and Deno use native source-phase imports to load WebAssembly. Node.js versions that cannot parse source-phase imports retain the filesystem loader. Bun loads the file from disk.

Cloudflare Workers selects the package's `workerd` export, which imports WebAssembly as a static module. The same public imports work across these runtimes. You need no `nodejs_compat` flag or initialization code. Bundlers targeting Workers must resolve the `workerd` export condition and support static `.wasm` imports.

The `git-remote-refs/wasm` subpath exports the raw WebAssembly file for direct imports and custom loaders. When importing this extensionless subpath directly in Wrangler, add the following module rule.

```json
{
  "rules": [
    { "type": "CompiledWasm", "globs": ["git-remote-refs/wasm"], "fallthrough": true }
  ]
}
```

Browsers, including Chromium, use the default URL loader. Serve the package's `wasm/` directory next to `index.js`, and route requests through an origin that allows cross-origin reads.

### Initialization and retries

The first remote operation starts WebAssembly initialization automatically. To supply your own module or bytes, call `init({ module_or_path: moduleOrBytes })` first. The synchronous `parseAdvertisement` helper requires `await init()` before use.

Concurrent calls share one initialization promise per loaded package instance. While initialization is pending and after it succeeds, `init()` returns that same promise and ignores later inputs. If initialization fails, all waiting calls receive the same error. You can then retry with corrected bytes or a compiled module.

Node.js and Deno manage their own native module caches. A missing file may load after you restore it, but a module that threw during evaluation can keep failing in the same process. In that case, pass valid bytes or a compiled module to `init` to bypass the native import, or restart the process after repairing the installation.
