# git-remote-refs

[![GitHub release](https://img.shields.io/github/v/release/kjanat/git-remote-refs?logo=github&logoColor=white&label=release&labelColor=181717&color=black)](https://github.com/kjanat/git-remote-refs/releases/latest)
[![Go module version](https://img.shields.io/badge/dynamic/json?url=https%3A%2F%2Fproxy.golang.org%2Fgithub.com%2Fkjanat%2Fgit-remote-refs%2F%40latest&query=%24.Version&label=go&logo=go&logoColor=white&labelColor=00ADD8&color=black)](https://pkg.go.dev/github.com/kjanat/git-remote-refs)
[![NPM](https://img.shields.io/npm/v/git-remote-refs?logo=npm&labelColor=CB3837&color=black)](https://npm.im/git-remote-refs)
[![Crates.io](https://img.shields.io/crates/v/git-remote-refs?logo=rust&labelColor=B7410E&color=black)](https://crates.io/crates/git-remote-refs)

Look up branches and tags, follow annotated tags and fetch individual Git objects over smart HTTP without cloning a repository. A Rust core powers the crate, the npm package and the WebAssembly component. The Go module implements the same protocol in Go.

For Go applications, start with the standard-library client at the repository root. We also maintain the [Go component host](https://github.com/kjanat/git-remote-refs/blob/master/docs/wasm.md) as a working example and integration test for wacogo. The npm CLI exercises DreamCLI against the same Git operations. Both integrations are intentional parts of the project.

## Rust

Use the [Rust crate](https://github.com/kjanat/git-remote-refs/blob/master/docs/rust.md) to read a saved Git v0 `info/refs` response and find the target of an annotated tag offline.

```rust
use git_remote_refs::Error;
use git_remote_refs::ObjectId;
use git_remote_refs::parse_advertisement;

fn release_target(body: &[u8]) -> Result<Option<ObjectId>, Error> {
    let refs = parse_advertisement(body)?;
    let tag = refs.get("refs/tags/v1.17.1");
    Ok(tag.map(|t| t.peeled.unwrap_or(t.oid)))
}
```

## JavaScript and TypeScript

The [npm package](https://github.com/kjanat/git-remote-refs/blob/master/docs/javascript.md) can look up the same tag on GitHub without downloading a packfile.

```js
import { getRef } from 'git-remote-refs';

const repo = 'https://github.com/kjanat/actionlint.git';
const tag = await getRef(repo, 'refs/tags/v1.17.1');
if (!tag) throw new Error('Release tag not found');

console.log(tag.oid); // 31ecd61e…  annotated tag
console.log(tag.peeled); // 220b76cf…  commit
```

### Command line

Print the advertised target of the same tag without cloning or downloading a packfile.

```sh
npx git-remote-refs get kjanat/actionlint v1.17.1 --peeled
```

See the [CLI guide](https://github.com/kjanat/git-remote-refs/blob/master/docs/javascript.md#command-line) for filtering branches and tags, JSON output and shell completions.

## Go

The [Go module](https://github.com/kjanat/git-remote-refs/blob/master/docs/go.md) depends only on the standard library. Follow two release tags to their commits in one batch. If you have tag names instead of object IDs, [list and fetch them in one session](https://github.com/kjanat/git-remote-refs/blob/master/docs/go.md#list-and-fetch-in-one-session) to share discovery.

```go
const repo = "https://github.com/kjanat/actionlint.git"
releases, err := client.PeelMany(ctx, repo,
    "2da2ceb4af2c7ecc48f5b9311d85080c3971b5f0", // v1.17.0
    "31ecd61e72413d638cd1a0d9b7b2fc62ba02086c", // v1.17.1
)
if err != nil {
    return err
}
for _, release := range releases {
    fmt.Println(release.Target.Kind(), release.Target.ObjectID())
}
```

## WebAssembly component

From a checkout, run the [Go host](https://github.com/kjanat/git-remote-refs/blob/master/go/examples/resolve/main.go) with the [WebAssembly component](https://github.com/kjanat/git-remote-refs/blob/master/docs/wasm.md). It asks GitHub for the tag and follows it to its commit.

```sh
go run ./go/examples/resolve ./go/git-remote-refs.wasm kjanat/actionlint@v1.17.1
# 220b76cfa568e00ed8b3c476898f849a722b88e2
```

## Further reading

Run `mise run bench` on Linux x86-64 to [compare latency and memory across all targets](https://github.com/kjanat/git-remote-refs/blob/master/tests/bench/README.md).

[Git protocol behavior](https://github.com/kjanat/git-remote-refs/blob/master/docs/protocol.md) covers name resolution, server requirements and GitHub’s fork network.

## License

[MIT](https://github.com/kjanat/git-remote-refs/blob/master/LICENSE)
