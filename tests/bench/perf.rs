use git_remote_refs::*;
use std::io::Read;
use std::io::Write;
use std::process::Command;
use std::process::Stdio;

// The Rust core is transport-independent. Pass its exact request to curl.
fn exchange(request: Request, mut push: impl FnMut(&[u8])) {
    let mut curl = Command::new("curl");
    curl.args([
        "--disable",
        "--fail",
        "--silent",
        "--show-error",
        "--noproxy",
        "*",
        "--max-time",
        "60",
        "--request",
        request.method.as_str(),
        &request.url,
    ]);
    for (name, value) in request.headers {
        curl.args(["--header", &format!("{name}: {value}")]);
    }
    if !request.body.is_empty() {
        curl.args(["--data-binary", "@-"]);
    }
    let mut child = curl
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .spawn()
        .unwrap();
    child
        .stdin
        .take()
        .unwrap()
        .write_all(&request.body)
        .unwrap();
    let mut file = child.stdout.take().unwrap();
    let mut buf = vec![0; 65_536];

    loop {
        let n = file.read(&mut buf).unwrap();
        if n == 0 {
            break;
        }
        push(&buf[..n]);
    }
    assert!(child.wait().unwrap().success());
}

#[cfg(not(stream))]
fn buffered(request: Request) -> Vec<u8> {
    let mut bytes = Vec::new();
    exchange(request, |chunk| bytes.extend_from_slice(chunk));
    bytes
}

fn check_refs(list: RefList) {
    let refs = std::hint::black_box(list).refs;
    assert_eq!(refs.len(), 22_222);
    assert!(refs.contains_key("refs/tags/v1") && refs.contains_key("refs/tags/v29999"));
    assert!(!refs.contains_key("refs/tags/v3"));
}

fn main() {
    let kind = std::env::args().nth(1).unwrap();
    let ids: Vec<ObjectId> = std::fs::read_to_string("ids")
        .unwrap()
        .lines()
        .map(|s| s.parse().unwrap())
        .collect();
    let prefixes = ["refs/tags/v1", "refs/tags/v2"];
    let r = Remote::new(&std::env::args().nth(2).unwrap()).unwrap();
    let start = std::time::Instant::now();
    let ad = r.discovery_request();
    let advertisement = Response {
        status: 200,
        content_type: Some("application/x-git-upload-pack-advertisement"),
        body: &[],
    };
    let reply = Response {
        status: 200,
        content_type: Some("application/x-git-upload-pack-result"),
        body: &[],
    };
    #[cfg(not(stream))]
    let discovery = parse_discovery(&Response {
        body: &buffered(ad),
        ..advertisement
    })
    .unwrap();
    #[cfg(stream)]
    let discovery = {
        let mut d = DiscoveryDecoder::default();
        exchange(ad, |b| d.push(b));
        d.finish(&advertisement).unwrap()
    };
    match (kind.as_str(), discovery) {
        ("legacy", Discovery::V0(list)) => check_refs(list.restrict(&prefixes).unwrap()),
        ("trees", Discovery::V2(c)) => {
            let request = r.fetch_request(&c, &ids).unwrap();
            let mut d =
                FetchDecoder::new(&c, 200, reply.content_type, &ids, Limits::default()).unwrap();
            exchange(request, |b| d.push(b).unwrap());
            let objects = d.finish().unwrap();

            assert!(
                ids.iter()
                    .all(|id| matches!(&objects[id], Object::Tree(t) if t.len() == 10_000))
            );
        }
        ("refs", Discovery::V2(c)) => {
            let request = r.ls_refs_request(&c, &prefixes).unwrap();
            #[cfg(not(stream))]
            let list = parse_ls_refs(
                &c,
                &Response {
                    body: &buffered(request),
                    ..reply
                },
                &prefixes,
            )
            .unwrap();
            #[cfg(stream)]
            let list = {
                let mut d = RefListDecoder::new(&c);
                exchange(request, |b| d.push(b));
                d.finish(&reply, &prefixes).unwrap()
            };
            check_refs(list);
        }
        _ => panic!("unexpected Git protocol for {kind}"),
    }
    println!("{}", start.elapsed().as_secs_f64() * 1000.);
}
