use git_remote_refs::*;
use std::io::Read;

fn feed(name: &str, mut push: impl FnMut(&[u8])) {
    let mut buf = vec![0; 65_536];
    let mut file = std::fs::File::open(name).unwrap();
    loop {
        let n = file.read(&mut buf).unwrap();
        if n == 0 {
            break;
        }
        push(&buf[..n]);
    }
}

fn main() {
    let kind = std::env::args().nth(1).unwrap();
    let ids: Vec<ObjectId> = std::fs::read_to_string("ids")
        .unwrap()
        .lines()
        .map(|s| s.parse().unwrap())
        .collect();
    let prefixes = ["refs/tags/v1", "refs/tags/v2"];
    let start = std::time::Instant::now();
    let r = Remote::new("https://example.com/action").unwrap();
    std::hint::black_box(r.discovery_request());
    let ad = if kind == "legacy" { "refs" } else { "v2" };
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
        body: &std::fs::read(ad).unwrap(),
        ..advertisement
    })
    .unwrap();
    #[cfg(stream)]
    let discovery = {
        let mut d = DiscoveryDecoder::default();
        feed(ad, |b| d.push(b));
        d.finish(&advertisement).unwrap()
    };
    match discovery {
        Discovery::V0(list) => {
            assert_eq!(
                std::hint::black_box(list.restrict(&prefixes).unwrap())
                    .refs
                    .len(),
                22_222
            );
        }
        Discovery::V2(c) if kind == "trees" => {
            std::hint::black_box(r.fetch_request(&c, &ids).unwrap());
            let mut d =
                FetchDecoder::new(&c, 200, reply.content_type, &ids, Limits::default()).unwrap();
            feed("trees", |b| d.push(b).unwrap());
            let objects = d.finish().unwrap();
            assert_eq!(objects.len(), 8);
            assert!(
                objects
                    .values()
                    .all(|obj| matches!(obj, Object::Tree(t) if t.len() == 10_000))
            );
        }
        Discovery::V2(c) => {
            std::hint::black_box(r.ls_refs_request(&c, &prefixes).unwrap());
            #[cfg(not(stream))]
            let list = parse_ls_refs(
                &c,
                &Response {
                    body: &std::fs::read("refs").unwrap(),
                    ..reply
                },
                &prefixes,
            )
            .unwrap();
            #[cfg(stream)]
            let list = {
                let mut d = RefListDecoder::new(&c);
                feed("refs", |b| d.push(b));
                d.finish(&reply, &prefixes).unwrap()
            };
            assert_eq!(std::hint::black_box(list).refs.len(), 22_222);
        }
    }
    println!("{}", start.elapsed().as_secs_f64() * 1000.);
}
