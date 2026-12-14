# Go

```sh
go get github.com/kjanat/git-remote-refs/go
```

```go
package main

import (
	"context"
	"fmt"
	"log"
	"net/http"

	gitremoterefs "github.com/kjanat/git-remote-refs/go"
)

func main() {
	ctx := context.Background()
	if err := lookup(ctx); err != nil {
		log.Fatal(err)
	}
}

func lookup(ctx context.Context) error {
	client, err := gitremoterefs.New(ctx, http.DefaultClient)
	if err != nil {
		return err
	}
	defer client.Close(context.WithoutCancel(ctx))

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

The module is pure Go and needs no cgo. A client is safe for concurrent use. Names, emails and messages hold the raw bytes from the object. Protocol failures are `*gitremoterefs.Error` values with a `Code`, a `Status` for HTTP failures and a `Detail`.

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

Both `Client` and `Session` provide `ListRefs`, `GetRef`, `Resolve`, `ResolveObject`, `GetObject`, `GetObjects`, `Peel` and `PeelMany`. Use `client.ParseAdvertisement` for a saved v0 advertisement.

- `GetObjects` fetches exact objects, including annotated tags themselves. `PeelMany` follows tags and batches missing targets together. Each chain includes its final target and can contain up to 16 objects.
- Supply at least one OID. Results follow input order, including duplicates. Duplicate IDs share an object. Treat the results as read-only.
- A batch normally uses one fetch for all distinct OIDs. Git can omit an explicitly requested tree when its commit is in the same filtered pack. The client splits incomplete batches into smaller requests within the session. A rejected request or unresolved singleton fails the entire operation without partial results.

See [Git protocol behavior](protocol.md) for prefix matching, object formats and server requirements.

## Share compilation across HTTP clients

Use `NewRuntime` to compile the embedded component once when callers need different transports, credentials or limits. In `lookup`, replace client creation and its deferred close with the following code. Call `runtime.NewClient` again for each additional HTTP client.

```go
runtime, err := gitremoterefs.NewRuntime(ctx)
if err != nil {
    return err
}
defer runtime.Close(context.WithoutCancel(ctx))

client, err := runtime.NewClient(http.DefaultClient, gitremoterefs.ClientOptions{
    MaxResponseBytes: 16 << 20,
})
if err != nil {
    return err
}
defer client.Close(context.WithoutCancel(ctx))
```

Each client keeps its own HTTP configuration. The response limit applies to each successful HTTP response and defaults to 264 MiB. Closing a borrowed client leaves other clients usable. Finish all operations before closing the runtime. The caller owns the HTTP clients. The standalone `New` and `NewWithOptions` constructors still create a private runtime that `Client.Close` releases.
