use crate::Capabilities;
use crate::Error;
use crate::Limits;
use crate::Object;
use crate::ObjectFormat;
use crate::ObjectId;
use crate::Remote;
use crate::Request;
use crate::Response;
use crate::http::RESULT;
use crate::http::{self};
use crate::pack;
use crate::pkt::Packet;
use crate::pkt::Reader;
use crate::pkt::Writer;
use crate::pkt::text;
use alloc::collections::BTreeMap;
use alloc::format;
use alloc::string::String;
use alloc::vec::Vec;

fn check_format(capabilities: &Capabilities, wants: &[ObjectId]) -> Result<(), Error> {
    if wants
        .iter()
        .any(|want| want.format() != capabilities.object_format())
    {
        return Err(Error::UnsupportedObjectFormat);
    }
    Ok(())
}

impl Remote {
    /// Builds a depth-one v2 request for one or more IDs in the remote’s format.
    /// The server must advertise shallow fetch support. When available, the request uses the `tree:0` filter.
    pub fn fetch_request(
        &self,
        capabilities: &Capabilities,
        wants: &[ObjectId],
    ) -> Result<Request, Error> {
        if capabilities.get("fetch").is_none() {
            return Err(Error::UnsupportedFeature("fetch"));
        }
        if !capabilities.supports("fetch", "shallow") {
            return Err(Error::UnsupportedFeature("shallow fetch"));
        }
        if wants.is_empty() {
            return Err(Error::InvalidObjectId);
        }
        check_format(capabilities, wants)?;
        let mut writer = Writer::default();
        writer.line("command=fetch")?;
        capabilities.write_object_format(&mut writer)?;
        writer.delim();
        writer.line("ofs-delta")?;
        writer.line("no-progress")?;
        writer.line("deepen 1")?;
        if capabilities.supports("fetch", "filter") {
            writer.line("filter tree:0")?;
        }
        for want in wants {
            writer.line(&format!("want {want}"))?;
        }
        writer.line("done")?;
        writer.flush();
        Ok(self.post(writer.finish()))
    }
}

fn remote(message: &[u8]) -> Error {
    Error::Remote(String::from_utf8_lossy(text(message)).into_owned())
}

#[derive(Default)]
enum Section {
    #[default]
    Header,
    Skip,
    Pack,
    Done,
}

impl Section {
    fn accept<'a>(&mut self, packet: Packet<'a>) -> Result<Option<&'a [u8]>, Error> {
        use Packet::*;
        match (&*self, packet) {
            (Self::Done, _) => return Err(Error::Protocol("unexpected data after packfile")),
            (Self::Header, Data(line)) => {
                let line = text(line);
                if let Some(message) = line.strip_prefix(b"ERR ") {
                    return Err(remote(message));
                }
                *self = if line == b"packfile" {
                    Self::Pack
                } else {
                    Self::Skip
                };
            }
            (Self::Skip, Data(_)) => {}
            (Self::Skip, Delim) => *self = Self::Header,
            (Self::Pack, Data(data)) => match data.split_first() {
                Some((1, chunk)) => return Ok(Some(chunk)),
                Some((2, _)) => {}
                Some((3, message)) => return Err(remote(message)),
                _ => return Err(Error::Protocol("invalid sideband packet")),
            },
            (Self::Pack, Flush) => *self = Self::Done,
            (Self::Header | Self::Skip, Flush | ResponseEnd) => {
                return Err(Error::Protocol("response has no packfile"));
            }
            _ => return Err(Error::Protocol("unexpected packet")),
        }
        Ok(None)
    }
}

fn packfile(body: &[u8]) -> Result<Vec<u8>, Error> {
    let mut reader = Reader::new(body);
    let mut section = Section::default();
    let mut pack = Vec::new();
    while !matches!(section, Section::Done) {
        if let Some(chunk) = section.accept(reader.read()?)? {
            pack.extend_from_slice(chunk);
        }
    }
    if !reader.is_empty() {
        return Err(Error::Protocol("unexpected data after packfile"));
    }
    Ok(pack)
}

/// Incrementally consume a v2 upload-pack response. Hosts must bound HTTP
/// bytes independently. No objects are exposed until finish verifies the pack.
pub struct FetchDecoder {
    format: ObjectFormat,
    wants: Vec<ObjectId>,
    section: Section,
    packet: Vec<u8>,
    pack: Option<pack::Decoder>,
}

impl FetchDecoder {
    /// Check the HTTP metadata and negotiated ID format before reading the body.
    pub fn new(
        capabilities: &Capabilities,
        status: u16,
        content_type: Option<&str>,
        wants: &[ObjectId],
        limits: Limits,
    ) -> Result<Self, Error> {
        http::body(
            &Response {
                status,
                content_type,
                body: &[],
            },
            RESULT,
        )?;
        check_format(capabilities, wants)?;
        let format = capabilities.object_format();
        Ok(Self {
            format,
            wants: wants.to_vec(),
            section: Section::Header,
            packet: Vec::new(),
            pack: Some(pack::Decoder::new(format, limits)),
        })
    }

    /// Supply arbitrary response chunks, including partial pkt-line headers.
    /// Any failure discards the decoder's pending objects.
    pub fn push(&mut self, mut input: &[u8]) -> Result<(), Error> {
        let mut pack = self
            .pack
            .take()
            .ok_or(Error::Protocol("failed fetch decoder"))?;
        while !input.is_empty() {
            if matches!(self.section, Section::Done) {
                return Err(Error::Protocol("unexpected data after packfile"));
            }
            if self.packet.len() < 4 {
                let take = input.len().min(4 - self.packet.len());
                self.packet.extend_from_slice(&input[..take]);
                input = &input[take..];
                if self.packet.len() < 4 {
                    break;
                }
            }
            let size = crate::pkt::packet_size(&self.packet)?.max(4);
            let take = input.len().min(size - self.packet.len());
            self.packet.extend_from_slice(&input[..take]);
            input = &input[take..];
            if self.packet.len() < size {
                break;
            }
            if let Some(chunk) = self.section.accept(Reader::new(&self.packet).read()?)? {
                pack.push(chunk)?;
            }
            self.packet.clear();
        }
        self.pack = Some(pack);
        Ok(())
    }

    /// Call at HTTP EOF. Reject incomplete framing, bad checksums, unresolved
    /// deltas, invalid objects and missing wants before returning the map.
    pub fn finish(self) -> Result<BTreeMap<ObjectId, Object>, Error> {
        let pack = self.pack.ok_or(Error::Protocol("failed fetch decoder"))?;
        if !matches!(self.section, Section::Done) {
            return Err(Error::Protocol(if self.packet.len() < 4 {
                "truncated packet header"
            } else {
                "truncated packet"
            }));
        }
        decode_objects(self.format, &self.wants, pack.finish()?)
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Fetched {
    pub wanted: Vec<(ObjectId, Object)>,
    pub objects: BTreeMap<ObjectId, Object>,
}

/// Verifies and decodes the pack under the supplied limits.
/// Returns requested objects in input order and all decoded objects by ID.
/// The call fails if the pack omits a requested object.
pub fn parse_fetch(
    capabilities: &Capabilities,
    response: &Response,
    wants: &[ObjectId],
    limits: &Limits,
) -> Result<Fetched, Error> {
    let objects = parse_fetch_objects(capabilities, response, wants, limits)?;
    let wanted = wants.iter().map(|id| (*id, objects[id].clone())).collect();
    Ok(Fetched { wanted, objects })
}

/// Verify all wants and return one owned copy per ID. Bindings can project
/// ordered wants from this map without duplicating payloads in the core.
pub fn parse_fetch_objects(
    capabilities: &Capabilities,
    response: &Response,
    wants: &[ObjectId],
    limits: &Limits,
) -> Result<BTreeMap<ObjectId, Object>, Error> {
    let body = http::body(response, RESULT)?;
    // A host may have rediscovered the remote while this pack was in flight.
    // Reject IDs from the previous format before decoding with the wrong width.
    check_format(capabilities, wants)?;
    let format = capabilities.object_format();
    let pack = packfile(body)?;
    decode_objects(format, wants, pack::parse(format, &pack, limits)?)
}

fn decode_objects(
    format: ObjectFormat,
    wants: &[ObjectId],
    packed: BTreeMap<ObjectId, (crate::Kind, Vec<u8>)>,
) -> Result<BTreeMap<ObjectId, Object>, Error> {
    let mut objects = BTreeMap::new();
    for (id, (kind, data)) in packed {
        let object = match kind {
            crate::Kind::Blob => Object::Blob(data),
            _ => Object::parse(format, kind, &data)?,
        };
        objects.insert(id, object);
    }
    for id in wants {
        if !objects.contains_key(id) {
            return Err(Error::MissingObject(*id));
        }
    }
    Ok(objects)
}

#[cfg(test)]
mod tests {
    use super::*;

    fn pkt(data: &[u8]) -> Vec<u8> {
        let mut out = format!("{:04x}", data.len() + 4).into_bytes();
        out.extend_from_slice(data);
        out
    }

    fn capabilities(lines: &[&str]) -> Capabilities {
        let mut body = pkt(b"version 2\n");
        for line in lines {
            body.extend(pkt(format!("{line}\n").as_bytes()));
        }
        body.extend_from_slice(b"0000");
        match crate::discovery::parse_body(&body) {
            Ok(crate::Discovery::V2(capabilities)) => capabilities,
            other => panic!("expected capabilities, got {other:?}"),
        }
    }

    #[test]
    fn incremental_fetch_rejects_partial_and_failed_responses() {
        let caps = capabilities(&["fetch=shallow"]);
        let start = || FetchDecoder::new(&caps, 200, Some(RESULT), &[], Limits::default()).unwrap();
        for partial in [b"00".as_slice(), b"000dpack"] {
            let mut decoder = start();
            decoder.push(partial).unwrap();
            assert!(matches!(decoder.finish(), Err(Error::Protocol(_))));
        }
        let mut decoder = start();
        decoder.push(&pkt(b"packfile\n")).unwrap();
        assert_eq!(
            decoder.push(&pkt(b"\x01PACK\0\0\0\x02\0\x01\x86\xa1")),
            Err(Error::LimitExceeded("object count"))
        );
        assert!(decoder.push(b"0000").is_err());
        assert!(decoder.finish().is_err());

        let mut decoder = start();
        decoder.push(&pkt(b"packfile\n")).unwrap();
        decoder.push(&pkt(b"\x01PACK\0\0\0\x02\0\0\0\0")).unwrap();
        decoder.push(&pkt(&[&[1][..], &[0; 20]].concat())).unwrap();
        decoder.push(b"0000").unwrap();
        assert_eq!(decoder.finish(), Err(Error::ChecksumMismatch));
    }

    #[test]
    fn fetch_request_requires_shallow_and_uses_filter_when_offered() {
        let remote = Remote::new("https://example.com/repo.git").unwrap();
        let oid: ObjectId = "1111111111111111111111111111111111111111".parse().unwrap();
        let full = capabilities(&["fetch=shallow filter", "object-format=sha1"]);
        let request = remote.fetch_request(&full, &[oid]).unwrap();
        assert_eq!(request.url, "https://example.com/repo.git/git-upload-pack");
        let body = String::from_utf8(request.body).unwrap();
        assert_eq!(
            body,
            "0012command=fetch\n0017object-format=sha1\n0001000eofs-delta\n0010no-progress\n000ddeepen 1\n0012filter tree:0\n0032want 1111111111111111111111111111111111111111\n0009done\n0000"
        );
        let plain = remote
            .fetch_request(&capabilities(&["fetch=shallow"]), &[oid])
            .unwrap();
        let plain = String::from_utf8(plain.body).unwrap();
        assert!(!plain.contains("filter") && !plain.contains("object-format"));
        assert_eq!(
            remote.fetch_request(&capabilities(&["fetch=filter"]), &[oid]),
            Err(Error::UnsupportedFeature("shallow fetch"))
        );
        assert_eq!(
            remote.fetch_request(&capabilities(&["ls-refs"]), &[oid]),
            Err(Error::UnsupportedFeature("fetch"))
        );
        assert_eq!(
            remote.fetch_request(&full, &[]),
            Err(Error::InvalidObjectId)
        );
        assert_eq!(
            remote.ls_refs_request(&capabilities(&["fetch=shallow"]), &[]),
            Err(Error::UnsupportedFeature("ls-refs"))
        );
        let listing = remote
            .ls_refs_request(&capabilities(&["ls-refs"]), &["refs/tags/"])
            .unwrap();
        assert_eq!(
            String::from_utf8(listing.body).unwrap(),
            "0014command=ls-refs\n00010009peel\n000csymrefs\n001aref-prefix refs/tags/\n0000"
        );
    }

    #[test]
    fn demultiplexes_sideband_after_other_sections() {
        let mut body = pkt(b"shallow-info\n");
        body.extend(pkt(b"shallow 1111111111111111111111111111111111111111\n"));
        body.extend_from_slice(b"0001");
        body.extend(pkt(b"packfile\n"));
        body.extend(pkt(b"\x01PA"));
        body.extend(pkt(b"\x02progress\n"));
        body.extend(pkt(b"\x01CK"));
        body.extend_from_slice(b"0000");
        assert_eq!(packfile(&body), Ok(b"PACK".to_vec()));
    }

    #[test]
    fn surfaces_server_errors() {
        assert_eq!(
            packfile(&pkt(b"ERR upload-pack: not our ref 1111\n")),
            Err(Error::Remote("upload-pack: not our ref 1111".into()))
        );
        let mut body = pkt(b"packfile\n");
        body.extend(pkt(b"\x03fatal: oops\n"));
        assert_eq!(packfile(&body), Err(Error::Remote("fatal: oops".into())));
        assert!(packfile(b"0000").is_err());
        let mut bad = pkt(b"packfile\n");
        bad.extend(pkt(b"\x09x"));
        assert!(packfile(&bad).is_err());
        let mut trailing = pkt(b"packfile\n");
        trailing.extend_from_slice(b"00000000");
        assert!(packfile(&trailing).is_err());
        assert_eq!(
            packfile(&[]),
            Err(Error::Protocol("truncated packet header"))
        );
    }
}
