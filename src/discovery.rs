use crate::Error;
use crate::ObjectFormat;
use crate::RefList;
use crate::Response;
use crate::http::ADVERTISEMENT;
use crate::http::{self};
use crate::pkt::Packet;
use crate::pkt::Stream;
use crate::pkt::Writer;
use crate::pkt::text;
use crate::refs::Legacy;
use alloc::collections::BTreeMap;
use alloc::format;
use alloc::string::String;

#[derive(Clone, Debug, PartialEq, Eq)]
pub enum Discovery {
    V0(RefList),
    V2(Capabilities),
}

impl Discovery {
    /// Returns the hash format negotiated during discovery, without listing refs.
    pub const fn object_format(&self) -> ObjectFormat {
        match self {
            Self::V0(list) => list.format,
            Self::V2(capabilities) => capabilities.object_format(),
        }
    }
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Capabilities {
    format: ObjectFormat,
    entries: BTreeMap<String, Option<String>>,
}

impl Capabilities {
    /// Returns the hash format used for object IDs in this repository.
    pub const fn object_format(&self) -> ObjectFormat {
        self.format
    }

    /// Returns the first value for `object-format` and the last for other capabilities.
    /// A flag has value `Some(None)`, and an absent key returns `None`.
    pub fn get(&self, key: &str) -> Option<Option<&str>> {
        self.entries.get(key).map(Option::as_deref)
    }

    /// Checks whether the server lists this feature for the given command.
    pub fn supports(&self, command: &str, feature: &str) -> bool {
        matches!(self.get(command), Some(Some(features)) if features.split(' ').any(|name| name == feature))
    }

    pub(crate) fn write_object_format(&self, writer: &mut Writer) -> Result<(), Error> {
        if self.get("object-format").is_some() {
            writer.line(&format!("object-format={}", self.format.name()))?;
        }
        Ok(())
    }
}

/// Validates the HTTP discovery response and reads legacy refs or protocol v2 capabilities.
pub fn parse_discovery(response: &Response) -> Result<Discovery, Error> {
    parse_body(http::body(response, ADVERTISEMENT)?)
}

/// Parses a saved legacy advertisement body. A v2 response contains capabilities and returns an error.
pub fn parse_advertisement(body: &[u8]) -> Result<RefList, Error> {
    match parse_body(body)? {
        Discovery::V0(list) => Ok(list),
        Discovery::V2(_) => Err(Error::Protocol("expected a protocol v0 advertisement")),
    }
}

pub(crate) fn parse_body(body: &[u8]) -> Result<Discovery, Error> {
    let mut decoder = DiscoveryDecoder::default();
    decoder.push(body);
    decoder.complete()
}

enum Phase {
    Start,
    Separator,
    Version,
    Legacy(Legacy),
    V2(Capabilities),
}

/// Incremental Git service advertisement, including v0, v1 and v2.
pub struct DiscoveryDecoder {
    stream: Stream,
    phase: Result<Phase, Error>,
}
impl Default for DiscoveryDecoder {
    fn default() -> Self {
        Self {
            stream: Stream::default(),
            phase: Ok(Phase::Start),
        }
    }
}
impl DiscoveryDecoder {
    /// Supply a chunk. A parse error discards pending refs and is reported at finish.
    pub fn push(&mut self, chunk: &[u8]) {
        let Ok(phase) = &mut self.phase else { return };
        if let Err(err) = self
            .stream
            .push(chunk, "unexpected data after flush", |packet| {
                phase.accept(packet)
            })
        {
            self.phase = Err(err)
        }
    }
    /// Validate HTTP metadata and any final bytes at EOF.
    pub fn finish(mut self, response: &Response) -> Result<Discovery, Error> {
        self.push(http::body(response, ADVERTISEMENT)?);
        self.complete()
    }
    fn complete(self) -> Result<Discovery, Error> {
        let phase = self.phase?;
        self.stream.finish()?;
        match phase {
            Phase::Legacy(records) => records.finish().map(Discovery::V0),
            Phase::V2(caps) => Ok(Discovery::V2(caps)),
            _ => Err(Error::Protocol("empty ref advertisement")),
        }
    }
}
impl Phase {
    fn accept(&mut self, packet: Packet<'_>) -> Result<bool, Error> {
        if matches!(self, Self::Start)
            && matches!(packet, Packet::Data(data) if text(data)==b"# service=git-upload-pack")
        {
            *self = Self::Separator;
            return Ok(false);
        }
        if matches!(self, Self::Separator) {
            if packet != Packet::Flush {
                return Err(Error::Protocol("expected flush after service announcement"));
            }
            *self = Self::Version;
            return Ok(false);
        }
        let Some(line) = packet.line()? else {
            return Ok(true);
        };
        if matches!(self, Self::Start | Self::Version) {
            if line == b"version 2" {
                *self = Self::V2(Capabilities {
                    format: ObjectFormat::Sha1,
                    entries: BTreeMap::new(),
                });
                return Ok(false);
            }
            *self = Self::Legacy(Legacy::new());
            if line == b"version 1" {
                return Ok(false);
            }
        }
        match self {
            Self::Legacy(records) => records.record(line)?,
            Self::V2(caps) => caps.record(line)?,
            _ => unreachable!(),
        }
        Ok(false)
    }
}

impl Capabilities {
    fn record(&mut self, line: &[u8]) -> Result<(), Error> {
        let line =
            core::str::from_utf8(line).map_err(|_| Error::Protocol("capability is not UTF-8"))?;
        let (key, value) = match line.split_once('=') {
            Some((key, value)) => (key, Some(value)),
            None => (line, None),
        };
        if key == "object-format" {
            // Git uses the first format for the advertised refs and the client's reply.
            if self.entries.contains_key(key) {
                return Ok(());
            }
            self.format = value
                .and_then(|name| ObjectFormat::from_name(name.as_bytes()))
                .ok_or(Error::UnsupportedObjectFormat)?;
        }
        self.entries.insert(key.into(), value.map(String::from));

        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const GITHUB_V2: &[u8] = b"001e# service=git-upload-pack\n0000000eversion 2\n0013ls-refs=unborn\n0027fetch=shallow wait-for-done filter\n0012server-option\n0017object-format=sha1\n0000";

    #[test]
    fn discovery_across_every_split_and_partial_eof() {
        let expected = parse_body(GITHUB_V2).unwrap();
        let reply = |body| Response {
            status: 200,
            content_type: Some(ADVERTISEMENT),
            body,
        };
        for split in 0..=GITHUB_V2.len() {
            let mut decoder = DiscoveryDecoder::default();
            decoder.push(&GITHUB_V2[..split]);
            assert_eq!(
                decoder.finish(&reply(&GITHUB_V2[split..])).unwrap(),
                expected
            );
        }
        for tail in [b"0".as_slice(), b"0000"] {
            let mut decoder = DiscoveryDecoder::default();
            decoder.push(GITHUB_V2);
            decoder.push(tail);
            assert_eq!(
                decoder.finish(&reply(&[])),
                Err(Error::Protocol("unexpected data after flush"))
            );
        }
        let mut decoder = DiscoveryDecoder::default();
        decoder.push(b"zzzz");
        assert_eq!(
            decoder.finish(&Response {
                status: 503,
                content_type: None,
                body: &[]
            }),
            Err(Error::Http(503))
        );
    }

    #[test]
    fn reads_v2_capabilities_with_or_without_service_line() {
        let Discovery::V2(capabilities) = parse_body(GITHUB_V2).unwrap() else {
            panic!("expected v2");
        };
        assert_eq!(capabilities.object_format(), ObjectFormat::Sha1);
        assert!(capabilities.supports("fetch", "filter"));
        assert!(capabilities.supports("ls-refs", "unborn"));
        assert!(!capabilities.supports("fetch", "sideband-all"));
        assert!(!capabilities.supports("server-option", "x"));
        assert_eq!(capabilities.get("server-option"), Some(None));
        let bare = &GITHUB_V2[34..];
        assert_eq!(parse_body(bare).unwrap(), Discovery::V2(capabilities));
    }

    #[test]
    fn reads_v0_and_version_1_advertisements() {
        let record = b"003d1111111111111111111111111111111111111111 refs/heads/main\n0000";
        let Discovery::V0(list) = parse_body(record).unwrap() else {
            panic!("expected v0");
        };
        assert!(list.get("refs/heads/main").is_some());
        let mut versioned = b"000eversion 1\n".to_vec();
        versioned.extend_from_slice(record);
        assert_eq!(parse_body(&versioned).unwrap(), Discovery::V0(list.clone()));
        assert_eq!(parse_advertisement(record), Ok(list));
        assert!(parse_advertisement(GITHUB_V2).is_err());
    }

    fn repeated_formats(version: u8, first: &str, second: &str) -> Result<Discovery, Error> {
        let mut writer = Writer::default();
        if version != 0 {
            writer.line(&format!("version {version}"))?;
        }
        if version == 2 {
            writer.line(&format!("object-format={first}"))?;
            writer.line("ls-refs")?;
            writer.line(&format!("object-format={second}"))?;
        } else {
            let oid = "1".repeat(if first == "sha256" { 64 } else { 40 });
            writer.line(&format!(
                "{oid} HEAD\0object-format={first} symref=HEAD:refs/heads/main object-format={second}"
            ))?;
        }
        writer.flush();
        parse_body(&writer.finish())
    }

    #[test]
    fn first_object_format_controls_ref_width_and_v2_requests() {
        let remote = crate::Remote::new("https://example.com/repo.git").unwrap();
        for (first, second) in [
            (ObjectFormat::Sha1, "sha256"),
            (ObjectFormat::Sha256, "sha1"),
            (ObjectFormat::Sha256, "unknown"),
        ] {
            for version in [0, 1] {
                let Discovery::V0(refs) = repeated_formats(version, first.name(), second).unwrap()
                else {
                    panic!("expected a legacy advertisement");
                };
                assert_eq!(refs.format, first);
                assert_eq!(
                    refs.get("HEAD").unwrap().symref_target.as_deref(),
                    Some("refs/heads/main")
                );
            }

            let Discovery::V2(caps) = repeated_formats(2, first.name(), second).unwrap() else {
                panic!("expected v2");
            };
            assert_eq!(caps.object_format(), first);
            assert_eq!(caps.get("object-format"), Some(Some(first.name())));
            let request = remote.ls_refs_request(&caps, &[]).unwrap();
            let mut reader = crate::pkt::Reader::new(&request.body);
            assert_eq!(
                reader.read().unwrap().line().unwrap(),
                Some(b"command=ls-refs".as_slice())
            );
            assert_eq!(
                reader.read().unwrap().line().unwrap(),
                Some(format!("object-format={}", first.name()).as_bytes())
            );
            assert_eq!(reader.read().unwrap(), Packet::Delim);
        }
    }

    #[test]
    fn unsupported_first_format_does_not_fall_back() {
        for version in 0..=2 {
            assert_eq!(
                repeated_formats(version, "unknown", "sha1"),
                Err(Error::UnsupportedObjectFormat)
            );
        }
    }

    #[test]
    fn rejects_bad_service_framing_and_formats() {
        assert!(parse_body(b"001e# service=git-upload-pack\n000eversion 2\n0000").is_err());
        assert_eq!(
            parse_body(b"000eversion 2\n0016object-format=md5\n0000"),
            Err(Error::UnsupportedObjectFormat)
        );
        assert!(parse_body(b"000eversion 2\n00000000").is_err());
    }
}
