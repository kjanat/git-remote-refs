# Go

```sh
go get github.com/kjanat/git-remote-refs
```

```go
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"

	gitremoterefs "github.com/kjanat/git-remote-refs"
)

func main() {
	ctx := context.Background()
	if err := lookup(ctx); err != nil {
		log.Fatal(err)
	}
}

func lookup(ctx context.Context) error {
	client := gitremoterefs.New(http.DefaultClient)

	const repoURL = "https://github.com/kjanat/actionlint.git"
	resolved, err := client.ResolveObject(ctx, repoURL, "v1.17.1")
	if err != nil {
		return err
	}
	if resolved.Object == nil {
		return fmt.Errorf("release ref not found")
	}
	fmt.Println(resolved.Object.Kind(), resolved.Object.ObjectID())
	return nil
}
```

For an annotated tag, `ResolveObject` returns the tag itself. Use `Peel` to follow it to its target.

The module implements the Git protocol in Go with only the standard library and needs no cgo. A client is safe for concurrent use. Names, emails and messages hold the raw bytes from the object. Protocol failures are `*gitremoterefs.Error` values with a `Code`, a `Status` for HTTP failures and a `Detail`.

## List and fetch in one session

Use `WithSession` to compare two releases in the same repository. With Git protocol v2, discovery, listing and fetching take three requests when the first pack includes both targets.

Replace the body of `lookup` after the `repoURL` declaration with the following code.

```go
names := []string{"refs/tags/v1.17.0", "refs/tags/v1.17.1"}
return client.WithSession(ctx, repoURL, func(s *gitremoterefs.Session) error {
    list, err := s.ListRefs(names...)
    if err != nil {
        return err
    }
    var ids []string
    for _, name := range names {
        ref, ok := list.Refs[name] // A prefix can also match longer names.
        if !ok {
            return fmt.Errorf("missing ref %q", name)
        }
        ids = append(ids, ref.OID)
    }
    chains, err := s.PeelMany(ids...)
    if err != nil {
        return err
    }
    for i, chain := range chains {
        fmt.Println(names[i], chain.Target.Kind(), chain.Target.ObjectID())
    }
    return nil
})
```

Use a session sequentially inside the callback. Its context covers discovery and all subsequent requests. Returning releases the session. Concurrent callers can open separate sessions on the same client. Each v2 listing queries the server again. Legacy servers supply a single advertisement during discovery.

For a batch of short names, call `s.Advertisement()` first. Legacy servers have already supplied the whole listing. On v2 it returns `nil` without sending a request. Combine the results of `s.Candidates(name)` and pass the prefixes to one `s.ListRefs` call. Check exact names in the result because a prefix can also match longer names.

Call `s.ObjectFormat()` to read the negotiated SHA-1 or SHA-256 format before requesting any refs. It uses the existing discovery state and works even on servers without `ls-refs`. Use it to validate a full object ID before fetching it directly.

Both `Client` and `Session` provide `ListRefs`, `GetRef`, `Resolve`, `ResolveObject`, `GetObject`, `GetObjects`, `Peel` and `PeelMany`. Use `client.ParseAdvertisement` for a saved v0 advertisement.

- `GetObjects` fetches exact objects, including annotated tags themselves. `PeelMany` follows tags and batches missing targets together. When chains converge at different depths, they reuse verified objects from earlier rounds of the same call. Each chain includes its final target and can contain up to 16 objects.
- Supply at least one OID. Results follow input order, including duplicates. Duplicate IDs share an object. Treat the results as read-only.
- A batch normally uses one fetch for all distinct OIDs. Git can omit an explicitly requested tree when its commit is in the same filtered pack. The client splits a verified but incomplete batch in half and retries both halves. A rejected request, malformed pack or missing singleton fails the call immediately. Errors never return partial results.

Each call can retain up to 100,000 distinct objects and 256 MiB of decoded payload across all rounds and splits. This counts blob contents, text and referenced object IDs once per object, including extras the server sends. The limit covers data kept between fetches. Temporary decoding buffers and Go bookkeeping use additional memory.

All rounds share a budget of eight splits, or at most 16 extra fetches. Exceeding any limit returns `CodeLimitExceeded`. For large inputs, especially mixed commit and tree requests, send smaller batches in the same session to reuse discovery. Each batch gets a fresh budget and releases its lookup table when it returns.

See [Git protocol behavior](protocol.md) for prefix matching, object formats and server requirements.

## HTTP clients and response limits

Create one client for each transport, credential set or limit. In `lookup`, replace client creation with the following code.

```go
client, err := gitremoterefs.NewWithOptions(http.DefaultClient, gitremoterefs.ClientOptions{
    MaxResponseBytes: 16 << 20,
})
if err != nil {
    return err
}
```

The response limit applies to each successful HTTP response and defaults to 264 MiB. The caller owns the HTTP client. A client holds no other resources and needs no closing.

## WebAssembly component runtime

The `github.com/kjanat/git-remote-refs/go` module runs the Rust core's WebAssembly component through wacogo and wazero. It offers the same `Client` and `Session` methods. Its constructors take a context and compile the embedded component, and `Client.Close` releases a private runtime.

```sh
go get github.com/kjanat/git-remote-refs/go
```

Change the import in the example to `gitremoterefs "github.com/kjanat/git-remote-refs/go"`. The root module has no runtime API. Use `NewRuntime` to compile the embedded component once when callers need different transports, credentials or limits. Call `runtime.NewClient` again for each additional HTTP client.

```go
runtime, err := gitremoterefs.NewRuntime(ctx)
if err != nil {
    return err
}
defer runtime.Close(context.WithoutCancel(ctx)) // Runs after the clients close.

client, err := runtime.NewClient(http.DefaultClient, gitremoterefs.ClientOptions{
    MaxResponseBytes: 16 << 20,
})
if err != nil {
    return err
}
defer client.Close(context.WithoutCancel(ctx))
```

Closing a borrowed client leaves other clients usable. The standalone `New` and `NewWithOptions` constructors create a private runtime that `Client.Close` releases.

For an external release artifact, pin the Go module and the Wasm file to the same release. `LoadReleaseRuntime(ctx, engine, reader)` verifies the file’s SHA-256 digest against the component embedded in your pinned Go module before loading it. A mismatch leaves the caller’s engine usable.

Use `LoadRuntime` for a trusted custom build. It checks the required exports and their types and accepts additional exports. An older build with the same interface can still negotiate the wrong object format. Pin its digest separately and test both orders of repeated `object-format` declarations before deploying. Both loaders require `remote.object-format` even if you never call `ObjectFormat`.

The example runs synchronously. In a concurrent service, stop accepting work, wait for every operation and `WithSession` callback to return, then close the clients and finally the runtime. If you supplied an engine to `LoadRuntime`, close it last. Give one owner responsibility for shutdown. `Runtime.Close` starts teardown immediately, and a second call can return while the first is still running.
