# Rust

```sh
cargo add git-remote-refs
```

The [crate](https://docs.rs/git-remote-refs) uses `no_std` with `alloc`. It builds Git requests and parses responses. Your HTTP client handles I/O, authentication, cancellation and timeouts.

## Decode discovery and listings incrementally

Create a `DiscoveryDecoder::default()` for an advertisement or a `RefListDecoder::new(&capabilities)` for a v2 listing. Pass each body chunk to `push`, including packet headers. At HTTP EOF use `finish(&response)` for discovery or `finish(&response, &prefixes)` for a listing. Set `response.body` to any bytes you have yet to feed, or `&[]` if you pushed the entire body.

Both decoders report parse errors at completion. Limit the total HTTP bytes in the transport and drop the decoder on cancellation. The one-shot functions use the same parsers.

## Resolve a short name

The example takes a `send` function so you can use your own HTTP client. Forward the request method, URL, headers and body. Return the status, optional content type and raw response bytes, including the status for HTTP errors.

```rust
use git_remote_refs::Discovery;
use git_remote_refs::Remote;
use git_remote_refs::Request;
use git_remote_refs::Resolution;
use git_remote_refs::Response;
use git_remote_refs::candidates;
use git_remote_refs::parse_discovery;
use git_remote_refs::parse_ls_refs;
use git_remote_refs::resolve;

type Reply = (u16, Option<String>, Vec<u8>);

pub fn lookup<E: From<git_remote_refs::Error>>(
    url: &str,
    name: &str,
    mut send: impl FnMut(Request) -> Result<Reply, E>,
) -> Result<Resolution, E> {
    let remote = Remote::new(url)?;
    let (status, content_type, body) = send(remote.discovery_request())?;
    let discovery = parse_discovery(&Response {
        status,
        content_type: content_type.as_deref(),
        body: &body,
    })?;
    let refs = match discovery {
        Discovery::V0(refs) => refs,
        Discovery::V2(capabilities) => {
            let names = candidates(name);
            let prefixes: Vec<&str> = names.iter().map(String::as_str).collect();
            let request = remote.ls_refs_request(&capabilities, &prefixes)?;
            let (status, content_type, body) = send(request)?;
            let response = Response {
                status,
                content_type: content_type.as_deref(),
                body: &body,
            };
            parse_ls_refs(&capabilities, &response, &prefixes)?
        }
    };
    Ok(resolve(&refs, name)?)
}
```

On protocol v2, pass the same prefixes to `ls_refs_request` and `parse_ls_refs`. If the listing omits a candidate outside those prefixes, `resolve` returns `Resolution::Incomplete` with the missing names. A listing that covers every candidate can produce `Ref`, `Object` or `NotFound`. See [name resolution](protocol.md#name-resolution) for the selection order.

## Fetch objects

Keep the `Remote` and the v2 `Capabilities` from discovery. If you already have object IDs, skip the listing.

1. Pass the capabilities and a slice of `ObjectId` values to `Remote::fetch_request`.
2. Send the request and call `parse_fetch` with the capabilities, response, original IDs and `Limits`.
3. Read `Fetched::wanted` in request order. Use `Fetched::objects` to follow tag targets already present in the pack.

Use `parse_fetch_objects` with the same arguments when you only need the map. It checks every requested ID and stores one owned value per ID, even for repeated wants. Iterate over the original IDs and borrow from the map to preserve order without cloning large objects.

`Limits::default()` allows up to 100,000 objects, 64 MiB per object and 256 MiB in total while unpacking. Apply a separate response size limit in your HTTP client while reading the body.

For incremental fetches, construct `FetchDecoder::new(&capabilities, status, content_type, &wants, limits)`. Pass each HTTP body chunk to `push(&chunk)`, including the Git packet framing. Stop reading on error. At HTTP EOF, call `finish()` to verify the pack and return the object map. Drop the decoder on cancellation.
