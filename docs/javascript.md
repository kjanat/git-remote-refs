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

## Command line

Use Node.js 22.22.2 or newer. Pass a GitHub `owner/repo` or a full HTTP(S) URL.

```sh
npx git-remote-refs get kjanat/actionlint
npx git-remote-refs get kjanat/actionlint v1.17.1 --tag --peeled
npx git-remote-refs get kjanat/actionlint refs/tags/v1.17.1 --json
npx git-remote-refs list kjanat/actionlint v1. --tags --names
npx git-remote-refs ls https://github.com/kjanat/actionlint.git --branches
npx git-remote-refs peel kjanat/actionlint v1.17.1 --json
```

- **`get <repo> [name]`** prints one ID, defaulting to `HEAD`. The CLI looks up `HEAD` and names beginning with `refs/` exactly. Short names follow Git’s lookup order. Use `--branch` (`-b`) or `--tag` (`-t`) with a short name to disambiguate. A full object ID passes through without checking that the object exists.
- **`list <repo> [prefix]`** (alias `ls`) prints tab-separated IDs and full names. Unborn refs show `unborn` in the ID column. Filter by literal prefix or use `--tags` (`-t`) and `--branches` (`-b`) to match within those namespaces. `--names` (`-n`) drops IDs and strips the namespace when exactly one is selected.
- **`peel <repo> <name>`** downloads and verifies objects until it reaches a non-tag object, then prints its ID. It requires Git protocol v2 with `fetch` and `shallow` support. A full ID matching the remote’s object format skips the listing. With `--json` it returns the ordered chain of object kinds and IDs.

Both `get` and `list` avoid packfiles. Add `--peeled` (`-p`) to prefer the advertised target, falling back to the original ID. With `--json`, `id` is the selected value, `oid` is the original ID and `peeled` is present when advertised.

Choose either `--names` or `--peeled`. The CLI exits with status 2 for a missing ref (`NOT_FOUND`) or conflicting or incomplete selectors (`INVALID_ARGUMENT`).

All HTTP exchanges in a command share one 30-second timeout, including reads of response bodies.
Set `--timeout 60000` for one minute.
The timer can cancel network I/O but cannot interrupt synchronous Wasm parsing or verification.

Timeouts (`TIMEOUT`), connection failures (`TRANSPORT_ERROR`) and Git failures exit with status 1.
In `--json` mode, `error.code` retains Git error codes such as `auth-required` or `unsupported-feature`.
HTTP errors include the numeric status in `error.details.status`.

For regular use, run `npm install --global git-remote-refs`, then `git-remote-refs get --help` or `git-remote-refs --completions zsh` (also supports `bash`, `fish` and `powershell`). Omit the shell name for automatic detection. DreamCLI is optional. Installing with `--omit=optional` keeps the library usable and disables the CLI.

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

## List and fetch in one session

```js
import { withSession } from 'git-remote-refs';

const repo = 'https://github.com/denoland/setup-deno.git';
const signal = AbortSignal.timeout(30_000);
const targets = await withSession(repo, async session => {
  const { refs } = await session.listRefs(['refs/tags/v1.']);
  const ids = Array.from(refs.values(), ref => ref.oid);
  if (!ids.length) return [];
  const chains = await session.peelMany(ids);
  return chains.map(({ target }) => target.oid);
}, { signal });
```

`withSession(repo, work, options)` discovers the repository once and returns the callback's result. Await one operation at a time. The session expires when the callback exits. Each v2 listing makes a new request. Legacy listings filter the original advertisement locally.

Session methods take the same arguments as the standalone operations after dropping the repository and HTTP options. Pass the prefix array directly to `session.listRefs`. The synchronous helpers `objectFormat()`, `advertisement()` and `candidates(name)` read the negotiated format, the legacy listing (undefined for v2) and the names Git checks, respectively.

Use `getObjects(repo, ids, options)` for exact objects and `peelMany(repo, ids, options)` to follow tags. Both require a nonempty array of full IDs and preserve input order. Duplicate IDs share object instances. Each chain includes its final target and permits at most 16 objects. A failed batch rejects without returning partial results.

Each operation batches distinct missing IDs and reuses verified objects within that call. If a verified pack omits an explicit want, as Git can do with `tree:0`, the client halves the batch and retries. All rounds share eight splits. Missing singletons, HTTP errors and invalid packs fail immediately.

## HTTP and errors

Each `getObjects`, `peelMany` or `peel` call has its own cache.
It counts each object once and rejects with `limit-exceeded` above 100,000 objects or an estimated 256 MiB of retained payload.
The estimate excludes temporary pack decoding buffers and JavaScript collection overhead.

Remote calls accept `{ fetch, signal, maxResponseBytes }` for a custom HTTP client, cancellation, and a per-response byte limit.
Zero or an omitted limit selects 264 MiB.
Errors carry a `code`, such as `not-found`, `auth-required` or `remote`, and HTTP failures carry a `status`.
GitHub can return `401` for a missing repository.

Names, emails and messages are decoded as UTF-8.
Text that is not valid UTF-8 also comes with its original bytes in `nameBytes`, `emailBytes` or `messageBytes`.

## Runtime setup

Node.js and Deno use native source-phase imports to load WebAssembly. Node.js versions that cannot parse source-phase imports retain the filesystem loader. Bun loads the file from disk.

Cloudflare Workers selects the package's `workerd` export, which imports WebAssembly as a static module. The same public imports work across these runtimes. You need no `nodejs_compat` flag or initialization code. Bundlers targeting Workers must resolve the `workerd` export condition and support static `.wasm` imports.

The `git-remote-refs/wasm` subpath exports the raw WebAssembly file for direct imports and custom loaders. When importing this extensionless subpath directly in Wrangler, add the following module rule.

```json
{
  "rules": [
    {
      "type": "CompiledWasm",
      "globs": ["git-remote-refs/wasm"],
      "fallthrough": true
    }
  ]
}
```

Browsers, including Chromium, use the default URL loader. Serve the contents of `dist/` together and import `index.js` from that directory.

Loading the package assets and accessing the Git server are separate browser requests. For a cross-origin Git URL, the server must allow the page’s origin through CORS. It must handle preflight `OPTIONS` requests for the [discovery GET and upload-pack POST](../src/http.rs#L61-L82) and allow the `Git-Protocol` and `Content-Type` headers. If the remote lacks CORS support, run the Git client on a same-origin backend and return the result to the page.

### Initialization and retries

The first remote operation starts WebAssembly initialization automatically. To supply your own module or bytes, call `init({ module_or_path: moduleOrBytes })` first. The synchronous `parseAdvertisement` helper requires `await init()` before use.

Concurrent calls share one initialization promise per loaded package instance.
While initialization is pending and after it succeeds, `init()` returns that same promise and ignores later inputs.
If initialization fails, all waiting calls receive the same error.
You can then retry with corrected bytes or a compiled module.

If a native module import fails, repair the installation and call `init()` again.
The retry loads the Wasm file directly.
