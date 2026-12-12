# git-remote-refs

[![GitHub release](https://img.shields.io/github/v/release/kjanat/git-remote-refs?logo=github&logoColor=white&label=release&labelColor=181717&color=black)](https://github.com/kjanat/git-remote-refs/releases/latest)
[![Go module version](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fproxy.golang.org%2Fgithub.com%2Fkjanat%2Fgit-remote-refs%2Fgo%2F%40latest&query=%24.Version&label=go&logo=go&logoColor=white&labelColor=00ADD8&color=black)](https://pkg.go.dev/github.com/kjanat/git-remote-refs/go)
[![NPM](https://img.shields.io/npm/v/git-remote-refs?logo=npm&labelColor=CB3837&color=black)](https://npm.im/git-remote-refs)
[![Crates.io](https://img.shields.io/crates/v/git-remote-refs?logo=rust&labelColor=B7410E&color=black)](https://crates.io/crates/git-remote-refs)

Look up branches and tags, follow annotated tags and fetch individual Git objects over smart HTTP without cloning a repository. The same Rust core runs in JavaScript, Go, Rust and WebAssembly component hosts.

## Which commit does a release tag point to?

With the [npm package](https://www.npmjs.com/package/git-remote-refs) installed, you can get both IDs from the server’s ref listing without downloading a packfile.

```js
import { getRef } from 'git-remote-refs';

const repo = 'https://github.com/kjanat/actionlint.git';
const tag = await getRef(repo, 'refs/tags/v1.17.1');
if (!tag) throw new Error('Release tag not found');

console.log(tag.oid); // 31ecd61e…  annotated tag
console.log(tag.peeled); // 220b76cf…  commit
```

## Platform guides

| Platform                                                                                              | Start here                                                                         |
| ----------------------------------------------------------------------------------------------------- | ---------------------------------------------------------------------------------- |
| [JavaScript and TypeScript](https://github.com/kjanat/git-remote-refs/blob/master/docs/javascript.md) | Use the npm package in Node.js, Bun, Deno, browsers and Cloudflare Workers.        |
| [Go](https://github.com/kjanat/git-remote-refs/blob/master/docs/go.md)                                | Share a repository session, batch object reads and reuse a compiled component.     |
| [Rust](https://github.com/kjanat/git-remote-refs/blob/master/docs/rust.md)                            | Build requests and parse responses with a `no_std` crate and your own HTTP client. |
| [WebAssembly component](https://github.com/kjanat/git-remote-refs/blob/master/docs/wasm.md)           | Drive discovery, listing and fetching from a component host using WIT.             |

[Git protocol behavior](https://github.com/kjanat/git-remote-refs/blob/master/docs/protocol.md) covers name resolution, server requirements and GitHub’s fork network.

## License

[MIT](https://github.com/kjanat/git-remote-refs/blob/master/LICENSE)
