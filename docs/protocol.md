# Git protocol behavior

Use the repository’s HTTP or HTTPS clone URL, such as `https://github.com/kjanat/actionlint.git`. GitHub, GitLab, Gitea, Forgejo and self-hosted Git servers support smart HTTP. Public repositories generally allow anonymous reads.

## Server requirements

| Operation        | Protocol v0                                              | Protocol v2                                                     |
| ---------------- | -------------------------------------------------------- | --------------------------------------------------------------- |
| List refs        | Discovery returns the full advertisement in one request. | Discovery and one `ls-refs` request.                            |
| Filter by prefix | The client filters the advertisement locally.            | The client sends the prefixes and filters the response locally. |
| Fetch objects    | Unavailable.                                             | Requires `fetch` with shallow support.                          |

If a server advertises several [`object-format` capabilities](https://git-scm.com/docs/gitprotocol-capabilities#_object_format), the first determines the width of ref IDs in protocol v0 and v1 and the format sent in v2 requests. Discovery fails if the first value is unsupported. With no declaration, the format defaults to SHA-1.

A prefix such as `refs/tags/v1` also matches `refs/tags/v10`. A v2 server can return refs outside the requested prefixes. The client includes refs and unborn refs that match any requested prefix. With no prefixes, the listing includes every ref the server advertises. [Git protocol v2 `ls-refs`](https://git-scm.com/docs/gitprotocol-v2#_ls_refs)

Object requests use a depth of one. When the server supports filtering, the client requests `tree:0` to avoid downloading a commit’s entire file tree. Without that filter the server may send the whole snapshot. A pack can include more than the requested objects, including the targets of annotated tags.

## Name resolution

Use the full ref name or `HEAD` with Rust’s `RefList::get`, JavaScript’s `getRef`, or Go’s `GetRef` to look up that exact name. The CLI uses exact lookup for `HEAD` and names beginning with `refs/`. The `--branch` and `--tag` flags add their respective namespace before lookup.

For a short name like `v2`, the resolver checks these candidates in order.

1. `v2`
2. `refs/v2`
3. `refs/tags/v2`
4. `refs/heads/v2`
5. `refs/remotes/v2`
6. `refs/remotes/v2/HEAD`

If a tag and branch share a name, the tag wins and the other match is reported. Revision expressions such as `v2^{}` are invalid ref names.

Rust’s `resolve`, JavaScript’s `resolve` and `resolveObject`, and Go’s `Resolve` and `ResolveObject` also expand fully qualified inputs. For example, if `refs/heads/master` is absent, resolving it can select `refs/tags/refs/heads/master`. An exact lookup for `refs/heads/master` returns no match in that case.

A full hexadecimal ID in the repository’s object format (SHA-1 or SHA-256) resolves as an object ID. An ID in a different format goes through ref lookup. Resolving an ID alone does not establish that the server can supply the object.

## Tags and commits

A lightweight tag points directly to its target. An annotated tag has its own object ID. When the server advertises a peeled ID, it identifies the final target after following the tag chain. The target can be a commit, tree or blob. Fetch the object to check its type.

GitHub can serve an object that exists only in another fork of the repository. To establish that a commit belongs to a particular branch or tag, check whether its history reaches that commit.

## Response memory

The HTTP limit applies to each response. A client can hold compressed bytes, inflated objects and retained results at the same time. Native Go compacts sideband data into the consumed portion of the HTTP buffer. The standalone parser preserves its caller's input. Rust moves decoded blobs into the object map, and JavaScript shares each wanted object with that map. The component's WIT result still represents ordered wants and the complete map as separate values.

Hosts still buffer each bounded response. Incremental HTTP decoding would require a chunked interface to both Wasm bindings and state across packet boundaries. It would also need to withhold results until the pack checksum, trailer and all requested IDs are verified. Set a smaller response limit for constrained hosts and use smaller batches to reduce peak memory.
