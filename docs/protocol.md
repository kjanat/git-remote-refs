# Git protocol behavior

Use the repository’s HTTP or HTTPS clone URL, such as `https://github.com/kjanat/actionlint.git`. GitHub, GitLab, Gitea, Forgejo and self-hosted Git servers support smart HTTP. Public repositories generally allow anonymous reads.

## Server requirements

| Operation        | Protocol v0                                              | Protocol v2                                           |
| ---------------- | -------------------------------------------------------- | ----------------------------------------------------- |
| List refs        | Discovery returns the full advertisement in one request. | Discovery and one `ls-refs` request.                  |
| Filter by prefix | The client filters the advertisement locally.            | The client can send multiple prefixes in one listing. |
| Fetch objects    | Unavailable.                                             | Requires `fetch` with shallow support.                |

A prefix such as `refs/tags/v1` also matches `refs/tags/v10`. Check the full name in the returned list when you want an exact match.

Object requests use a depth of one. When the server supports filtering, the client requests `tree:0` to avoid downloading a commit’s entire file tree. Without that filter the server may send the whole snapshot. A pack can include more than the requested objects, including the targets of annotated tags.

## Name resolution

For a short name like `v2`, the resolver checks these candidates in order.

1. `v2`
2. `refs/v2`
3. `refs/tags/v2`
4. `refs/heads/v2`
5. `refs/remotes/v2`
6. `refs/remotes/v2/HEAD`

If a tag and branch share a name, the tag wins and the other match is reported. Use a fully qualified name for an exact lookup. Revision expressions such as `v2^{}` are invalid ref names.

A full hexadecimal ID in the repository’s object format (SHA-1 or SHA-256) resolves as an object ID. An ID in a different format goes through ref lookup. Resolving an ID alone does not establish that the server can supply the object.

## Tags and commits

A lightweight tag points directly to its target. An annotated tag has its own object ID. When the server advertises a peeled ID, it identifies the final target after following the tag chain. The target can be a commit, tree or blob. Fetch the object to check its type.

GitHub can serve an object that exists only in another fork of the repository. To establish that a commit belongs to a particular branch or tag, check whether its history reaches that commit.
