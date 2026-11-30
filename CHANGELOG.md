# Changelog

## 0.2.0

- Add runtime exports for Bun, Node.js, Deno and Cloudflare Workers while preserving the root API and standalone browser loading.
- Load WebAssembly through native source-phase imports in supported Node.js and Deno versions. Node.js versions without source-phase syntax support retain the filesystem loader.
- Import WebAssembly as a static module in Workers, without consumer initialization code or `nodejs_compat`.
- Share the client implementation across runtime entrypoints.
- Export the raw WebAssembly file at `git-remote-refs/wasm` for direct imports and custom loaders. Direct imports of this extensionless subpath in Wrangler require a `CompiledWasm` module rule.
