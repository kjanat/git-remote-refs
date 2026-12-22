use crate::Capabilities;
use crate::Error;
use crate::ObjectFormat;
use crate::ObjectId;
use crate::Remote;
use crate::Request;
use crate::Response;
use crate::http::RESULT;
use crate::http::{self};
use crate::pkt::Stream;
use crate::pkt::Writer;
use alloc::collections::BTreeMap;
use alloc::collections::btree_map::Entry;
use alloc::format;
use alloc::string::String;
use alloc::string::ToString;
use alloc::vec::Vec;

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct Ref {
    pub oid: ObjectId,
    pub peeled: Option<ObjectId>,
    pub symref_target: Option<String>,
}

#[derive(Clone, Debug, PartialEq, Eq)]
pub struct RefList {
    pub format: ObjectFormat,
    pub refs: BTreeMap<String, Ref>,
    pub unborn: BTreeMap<String, String>,
    pub prefixes: Option<Vec<String>>,
}

impl RefList {
    fn new(format: ObjectFormat) -> Self {
        Self {
            format,
            refs: BTreeMap::new(),
            unborn: BTreeMap::new(),
            prefixes: None,
        }
    }

    /// Looks up an exact name in the current refs. Unborn names appear separately in [`Self::unborn`].
    pub fn get(&self, name: &str) -> Option<&Ref> {
        self.refs.get(name)
    }

    /// Returns whether this listing covers every possible ref name.
    pub fn is_complete(&self) -> bool {
        self.prefixes.is_none()
    }

    /// Checks whether the listing can establish the presence or absence of this name.
    pub fn covers(&self, name: &str) -> bool {
        self.prefixes.as_ref().is_none_or(|prefixes| {
            prefixes
                .iter()
                .any(|prefix| name.starts_with(prefix.as_str()))
        })
    }

    /// Keeps refs and unborn names matching any supplied prefix.
    /// An empty slice preserves the listing. Repeated calls intersect coverage, so widening a prefix cannot recover excluded refs.
    pub fn restrict(mut self, prefixes: &[&str]) -> Result<Self, Error> {
        if prefixes.is_empty() {
            return Ok(self);
        }
        for prefix in prefixes {
            check_prefix(prefix)?;
        }
        let keep = |name: &String| prefixes.iter().any(|prefix| name.starts_with(prefix));
        self.refs.retain(|name, _| keep(name));
        self.unborn.retain(|name, _| keep(name));
        self.prefixes = Some(match self.prefixes {
            None => prefixes.iter().map(ToString::to_string).collect(),
            Some(previous) => {
                let mut intersection = Vec::new();
                for &prefix in prefixes {
                    for old in &previous {
                        let overlap = if prefix.starts_with(old.as_str()) {
                            prefix
                        } else if old.starts_with(prefix) {
                            old
                        } else {
                            continue;
                        };
                        if !intersection.contains(&overlap) {
                            intersection.push(overlap);
                        }
                    }
                }
                intersection.into_iter().map(ToString::to_string).collect()
            }
        });
        Ok(self)
    }
}

/// Validates a literal ref name, including single components such as `HEAD`. Revision expressions are invalid.
pub fn check_ref_name(name: &str) -> Result<(), Error> {
    let forbidden = |byte: u8| {
        byte < 0x20
            || byte == 0x7f
            || matches!(byte, b' ' | b'~' | b'^' | b':' | b'?' | b'*' | b'[' | b'\\')
    };
    let invalid = name.is_empty()
        || name == "@"
        || name.starts_with('/')
        || name.ends_with('/')
        || name.ends_with('.')
        || name.contains("..")
        || name.contains("//")
        || name.contains("@{")
        || name.bytes().any(forbidden)
        || name
            .split('/')
            .any(|component| component.starts_with('.') || component.ends_with(".lock"));
    if invalid {
        Err(Error::InvalidRefName)
    } else {
        Ok(())
    }
}

pub(crate) fn check_prefix(prefix: &str) -> Result<(), Error> {
    if prefix.is_empty() || prefix.bytes().any(|byte| byte <= b' ' || byte == 0x7f) {
        return Err(Error::InvalidPrefix);
    }
    Ok(())
}

fn utf8(bytes: &[u8]) -> Result<String, Error> {
    core::str::from_utf8(bytes)
        .map(Into::into)
        .map_err(|_| Error::Protocol("ref name is not UTF-8"))
}

fn oid(format: ObjectFormat, hex: &[u8]) -> Result<ObjectId, Error> {
    ObjectId::parse_hex(format, hex).ok_or(Error::Protocol("invalid object ID"))
}

pub(crate) struct Legacy {
    list: RefList,
    symrefs: BTreeMap<String, String>,
    first: bool,
}
impl Legacy {
    pub(crate) fn new() -> Self {
        Self {
            list: RefList::new(ObjectFormat::Sha1),
            symrefs: BTreeMap::new(),
            first: true,
        }
    }
    pub(crate) fn record(&mut self, line: &[u8]) -> Result<(), Error> {
        let Self {
            list,
            symrefs,
            first,
        } = self;
        let (record, capabilities) = match line.iter().position(|&byte| byte == 0) {
            Some(nul) => (&line[..nul], Some(&line[nul + 1..])),
            None => (line, None),
        };
        if let Some(capabilities) = capabilities {
            if !*first {
                return Err(Error::Protocol("unexpected capability list"));
            }
            let mut format_seen = false;
            for capability in capabilities.split(|&byte| byte == b' ') {
                if let Some(pair) = capability.strip_prefix(b"symref=") {
                    let colon = pair
                        .iter()
                        .position(|&byte| byte == b':')
                        .ok_or(Error::Protocol("invalid symref capability"))?;
                    let name = utf8(&pair[..colon])?;
                    let target = utf8(&pair[colon + 1..])?;
                    if symrefs.get(&name).is_some_and(|old| old != &target) {
                        return Err(Error::Protocol("conflicting symref targets"));
                    }
                    symrefs.insert(name, target);
                }
                // Only the first object-format determines the width of advertised IDs.
                if !format_seen && let Some(name) = capability.strip_prefix(b"object-format=") {
                    format_seen = true;
                    list.format =
                        ObjectFormat::from_name(name).ok_or(Error::UnsupportedObjectFormat)?;
                }
            }
        }
        *first = false;
        let (hex, name) = record
            .split_at_checked(list.format.hex_len())
            .ok_or(Error::Protocol("short ref record"))?;
        let name = name
            .strip_prefix(b" ")
            .ok_or(Error::Protocol("missing ref name"))?;
        let id = oid(list.format, hex)?;
        if name == b"capabilities^{}" {
            if !id.is_null() {
                return Err(Error::Protocol(
                    "capabilities^{} must use the null object ID",
                ));
            }
            return Ok(());
        }
        let name = utf8(name)?;
        if name.is_empty() {
            return Err(Error::Protocol("missing ref name"));
        }
        match name.strip_suffix("^{}") {
            Some(base) => {
                let tag = list
                    .refs
                    .get_mut(base)
                    .ok_or(Error::Protocol("peeled entry without its ref"))?;
                if tag.peeled.replace(id).is_some() {
                    return Err(Error::Protocol("duplicate peeled entry"));
                }
            }
            None => {
                if list.refs.contains_key(&name) {
                    return Err(Error::Protocol("duplicate ref name"));
                }
                list.refs.insert(
                    name,
                    Ref {
                        oid: id,
                        peeled: None,
                        symref_target: None,
                    },
                );
            }
        }

        Ok(())
    }
    pub(crate) fn finish(self) -> Result<RefList, Error> {
        let Self {
            mut list,
            symrefs,
            first,
        } = self;
        if first {
            return Err(Error::Protocol("empty ref advertisement"));
        }
        for (name, target) in symrefs {
            match list.refs.get_mut(&name) {
                Some(entry) => entry.symref_target = Some(target),
                None => {
                    list.unborn.insert(name, target);
                }
            }
        }
        Ok(list)
    }
}

impl Remote {
    /// Builds a v2 listing request for any of the supplied prefixes, or all refs for an empty slice.
    /// Pass the same prefixes to [`parse_ls_refs`] because servers may return extra names.
    pub fn ls_refs_request(
        &self,
        capabilities: &Capabilities,
        prefixes: &[&str],
    ) -> Result<Request, Error> {
        if capabilities.get("ls-refs").is_none() {
            return Err(Error::UnsupportedFeature("ls-refs"));
        }
        let mut writer = Writer::default();
        writer.line("command=ls-refs")?;
        capabilities.write_object_format(&mut writer)?;
        writer.delim();
        writer.line("peel")?;
        writer.line("symrefs")?;
        if capabilities.supports("ls-refs", "unborn") {
            writer.line("unborn")?;
        }
        for prefix in prefixes {
            check_prefix(prefix)?;
            writer.line(&format!("ref-prefix {prefix}"))?;
        }
        writer.flush();
        Ok(self.post(writer.finish()))
    }
}

/// Validates the full v2 reply, then filters refs and unborn names by the requested prefixes.
pub fn parse_ls_refs(
    capabilities: &Capabilities,
    response: &Response,
    prefixes: &[&str],
) -> Result<RefList, Error> {
    RefListDecoder::new(capabilities).finish(response, prefixes)
}

/// Incremental v2 ls-refs response. All records are validated before filtering.
pub struct RefListDecoder {
    stream: Stream,
    list: Result<RefList, Error>,
}
impl RefListDecoder {
    pub fn new(capabilities: &Capabilities) -> Self {
        Self {
            stream: Stream::default(),
            list: Ok(RefList::new(capabilities.object_format())),
        }
    }
    /// Feed an HTTP body chunk. Parsing errors are retained until finish.
    pub fn push(&mut self, chunk: &[u8]) {
        let Ok(list) = &mut self.list else { return };
        if let Err(err) = self
            .stream
            .push(chunk, "unexpected data after flush", |packet| {
                let Some(line) = packet.line()? else {
                    return Ok(true);
                };
                list.record(line)?;
                Ok(false)
            })
        {
            self.list = Err(err)
        }
    }
    /// Validate HTTP metadata, optional final bytes and the complete listing at EOF.
    pub fn finish(mut self, response: &Response, prefixes: &[&str]) -> Result<RefList, Error> {
        self.push(http::body(response, RESULT)?);
        let list = self.list?;
        self.stream.finish()?;
        list.restrict(prefixes)
    }
}

impl RefList {
    fn record(&mut self, line: &[u8]) -> Result<(), Error> {
        let format = self.format;
        let mut fields = line.split(|&byte| byte == b' ');
        let (Some(first), Some(name)) = (fields.next(), fields.next()) else {
            return Err(Error::Protocol("short ref record"));
        };
        if name.is_empty() {
            return Err(Error::Protocol("empty ref name"));
        }
        let name = utf8(name)?;
        let Entry::Vacant(slot) = self.refs.entry(name) else {
            return Err(Error::Protocol("duplicate ref name"));
        };
        if self.unborn.contains_key(slot.key()) {
            return Err(Error::Protocol("duplicate ref name"));
        }
        let mut peeled = None;
        let mut symref_target = None;
        for attribute in fields {
            if let Some(target) = attribute.strip_prefix(b"symref-target:") {
                let target = utf8(target)?;
                if symref_target.as_ref().is_some_and(|old| old != &target) {
                    return Err(Error::Protocol("conflicting symref targets"));
                }
                symref_target = Some(target);
            } else if let Some(hex) = attribute.strip_prefix(b"peeled:")
                && peeled.replace(oid(format, hex)?).is_some()
            {
                return Err(Error::Protocol("duplicate peeled entry"));
            }
        }
        if first == b"unborn" {
            let target =
                symref_target.ok_or(Error::Protocol("unborn ref without symref target"))?;
            self.unborn.insert(slot.into_key(), target);
        } else {
            slot.insert(Ref {
                oid: oid(format, first)?,
                peeled,
                symref_target,
            });
        }

        Ok(())
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use alloc::vec;

    fn pkt(line: &[u8]) -> Vec<u8> {
        let mut out = format!("{:04x}", line.len() + 4).into_bytes();
        out.extend_from_slice(line);
        out
    }

    fn v0(lines: &[&[u8]]) -> Result<RefList, Error> {
        let mut input: Vec<u8> = lines.iter().flat_map(|line| pkt(line)).collect();
        input.extend_from_slice(b"0000");
        crate::parse_advertisement(&input)
    }

    fn v2_response(body: &[u8], prefixes: &[&str]) -> Result<RefList, Error> {
        let crate::Discovery::V2(caps) =
            crate::discovery::parse_body(b"000eversion 2\n0000").unwrap()
        else {
            panic!("expected a protocol v2 advertisement");
        };
        parse_ls_refs(
            &caps,
            &Response {
                status: 200,
                content_type: Some(http::RESULT),
                body,
            },
            prefixes,
        )
    }

    fn v2_body(lines: &[&str]) -> Vec<u8> {
        let mut body: Vec<_> = lines.iter().flat_map(|line| pkt(line.as_bytes())).collect();
        body.extend_from_slice(b"0000");
        body
    }

    const A: &str = "1111111111111111111111111111111111111111";
    const B: &str = "2222222222222222222222222222222222222222";

    #[test]
    fn v0_attaches_peeled_entries_and_symrefs() {
        let first = format!("{A} HEAD\0symref=HEAD:refs/heads/main agent=git/x\n");
        let main = format!("{A} refs/heads/main\n");
        let tag = format!("{B} refs/tags/v1\n");
        let peeled = format!("{A} refs/tags/v1^{{}}\n");
        let list = v0(&[
            first.as_bytes(),
            main.as_bytes(),
            tag.as_bytes(),
            peeled.as_bytes(),
        ])
        .unwrap();
        assert_eq!(
            list.get("HEAD").unwrap().symref_target.as_deref(),
            Some("refs/heads/main")
        );
        assert_eq!(
            list.get("refs/tags/v1").unwrap().peeled,
            Some(A.parse().unwrap())
        );
        assert_eq!(list.refs.len(), 3);
        assert!(list.is_complete());
    }

    #[test]
    fn v0_empty_repository_reports_unborn_head() {
        let record = format!(
            "{} capabilities^{{}}\0symref=HEAD:refs/heads/main object-format=sha1\n",
            "0".repeat(40)
        );
        let list = v0(&[record.as_bytes()]).unwrap();
        assert!(list.refs.is_empty());
        assert_eq!(
            list.unborn.get("HEAD").map(String::as_str),
            Some("refs/heads/main")
        );
    }

    #[test]
    fn v0_reads_sha256_ids_after_object_format() {
        let oid = "ab".repeat(32);
        let record = format!("{oid} refs/heads/main\0object-format=sha256\n");
        let list = v0(&[record.as_bytes()]).unwrap();
        assert_eq!(list.format, ObjectFormat::Sha256);
        assert_eq!(list.get("refs/heads/main").unwrap().oid.to_hex(), oid);
    }

    #[test]
    fn reject_ambiguous_advertisements_before_collecting_refs() {
        let tag = format!("{A} refs/tags/v1");
        let peeled = format!("{B} refs/tags/v1^{{}}");
        assert_eq!(v0(&[]), Err(Error::Protocol("empty ref advertisement")));
        assert_eq!(
            v0(&[tag.as_bytes(), tag.as_bytes()]),
            Err(Error::Protocol("duplicate ref name"))
        );
        assert!(v0(&[tag.as_bytes(), peeled.as_bytes(), peeled.as_bytes()]).is_err());

        let parse = |lines: &[&str]| v2_response(&v2_body(lines), &[]);
        assert!(parse(&[]).unwrap().refs.is_empty());
        assert_eq!(
            parse(&[&tag, &format!("{B} refs/tags/v1")]),
            Err(Error::Protocol("duplicate ref name"))
        );
        let unborn = "unborn HEAD symref-target:refs/heads/main";
        let head = format!("{A} HEAD");
        let legacy = format!("{head}\0symref=HEAD:refs/heads/main symref=HEAD:");
        let conflict = Err(Error::Protocol("conflicting symref targets"));
        assert_eq!(
            v0(&[format!("{legacy}refs/heads/other").as_bytes()]),
            conflict
        );
        assert!(v0(&[format!("{legacy}refs/heads/main").as_bytes()]).is_ok());
        for oid in [A, "unborn"] {
            let record = format!("{oid} HEAD symref-target:refs/heads/main symref-target:");
            assert_eq!(parse(&[&format!("{record}refs/heads/other")]), conflict);
            assert!(parse(&[&format!("{record}refs/heads/main")]).is_ok());
        }
        assert!(parse(&[unborn, &head]).is_err());
        assert!(parse(&[&head, unborn]).is_err());
        assert!(parse(&[unborn, unborn]).is_err());
        assert!(parse(&[&format!("{tag} peeled:{B} peeled:{A}")]).is_err());
    }

    #[test]
    fn v2_filters_refs_and_unborn_entries_by_requested_prefixes() {
        let body = v2_body(&[
            &format!("{A} refs/heads/main"),
            &format!("{B} refs/tags/v1"),
            "unborn HEAD symref-target:refs/heads/main",
        ]);
        let all = v2_response(&body, &[]).unwrap();
        assert!(all.is_complete());
        assert_eq!(all.refs.len(), 2);
        assert_eq!(all.unborn.len(), 1);

        let tags = v2_response(&body, &["refs/tags/v"]).unwrap();
        assert_eq!(tags.refs.keys().collect::<Vec<_>>(), ["refs/tags/v1"]);
        assert!(tags.unborn.is_empty());
        assert_eq!(tags.prefixes, Some(vec!["refs/tags/v".into()]));
        assert!(tags.covers("refs/tags/v2"));
        assert!(!tags.covers("refs/heads/main"));

        let multiple = v2_response(&body, &["HEAD", "refs/heads/ma", "missing"]).unwrap();
        assert_eq!(
            multiple.refs.keys().collect::<Vec<_>>(),
            ["refs/heads/main"]
        );
        assert_eq!(multiple.unborn, all.unborn);
        assert!(multiple.covers("missing"));
        assert!(!multiple.covers("refs/tags/v1"));

        let unmatched = v2_response(&body, &["missing"]).unwrap();
        assert!(unmatched.refs.is_empty());
        assert!(unmatched.unborn.is_empty());
        assert!(!unmatched.is_complete());
        assert!(unmatched.covers("missing"));
    }

    #[test]
    fn v2_checks_unrequested_records_and_framing_before_filtering() {
        for prefixes in [&[][..], &["refs/tags/"][..]] {
            for record in [
                format!("{A} "),
                "unborn  symref-target:refs/heads/master".into(),
            ] {
                assert_eq!(
                    v2_response(&v2_body(&[&record]), prefixes),
                    Err(Error::Protocol("empty ref name"))
                );
            }
        }
        let main = format!("{A} refs/heads/main");
        let tag = format!("{B} refs/tags/v1");
        let prefixes = &["refs/tags/"];
        assert_eq!(
            v2_response(&v2_body(&[&tag, &main, &main]), prefixes),
            Err(Error::Protocol("duplicate ref name"))
        );
        assert_eq!(
            v2_response(&v2_body(&[&tag, "invalid-id refs/heads/main"]), prefixes),
            Err(Error::Protocol("invalid object ID"))
        );
        let mut trailing = v2_body(&[&tag, &main]);
        trailing.extend_from_slice(b"0000");
        assert_eq!(
            v2_response(&trailing, prefixes),
            Err(Error::Protocol("unexpected data after flush"))
        );
    }

    #[test]
    fn v0_rejects_malformed_records() {
        let late = format!("{A} refs/heads/b\0agent=x\n");
        let first = format!("{A} refs/heads/a\n");
        assert!(v0(&[first.as_bytes(), late.as_bytes()]).is_err());
        let orphan = format!("{A} refs/tags/x^{{}}\n");
        assert!(v0(&[orphan.as_bytes()]).is_err());
        let fake = format!("{A} capabilities^{{}}\n");
        assert!(v0(&[fake.as_bytes()]).is_err());
        assert!(v0(&[b"1234 refs/heads/a\n"]).is_err());
        let unknown = format!("{A} HEAD\0object-format=md5\n");
        assert_eq!(
            v0(&[unknown.as_bytes()]),
            Err(Error::UnsupportedObjectFormat)
        );
        let mut trailing = pkt(format!("{A} HEAD\n").as_bytes());
        trailing.extend_from_slice(b"00000000");
        assert!(crate::parse_advertisement(&trailing).is_err());
    }

    #[test]
    fn ref_names_follow_check_ref_format() {
        for name in [
            "HEAD",
            "refs/heads/main",
            "refs/tags/v1.0",
            "heads/x",
            "a@b",
            "unicodé",
        ] {
            assert_eq!(check_ref_name(name), Ok(()), "{name}");
        }
        for name in [
            "",
            "@",
            "/a",
            "a/",
            "a.",
            "a..b",
            "a//b",
            "a@{1}",
            "a b",
            "a~1",
            "a^",
            "a:b",
            "a?",
            "a*",
            "a[b",
            "a\\b",
            "a/.b",
            "a.lock",
            "a/b.lock/c",
            "a\u{7f}",
            "a\nb",
        ] {
            assert_eq!(check_ref_name(name), Err(Error::InvalidRefName), "{name:?}");
        }
    }

    #[test]
    fn restrict_filters_and_records_coverage() {
        let main = format!("{A} refs/heads/main\n");
        let tag = format!("{B} refs/tags/v1\n");
        let list = v0(&[main.as_bytes(), tag.as_bytes()]).unwrap();
        let tags = list.clone().restrict(&["refs/tags/"]).unwrap();
        assert_eq!(tags.refs.keys().collect::<Vec<_>>(), vec!["refs/tags/v1"]);
        assert!(tags.covers("refs/tags/missing"));
        assert!(!tags.covers("refs/heads/main"));
        let narrower = tags
            .clone()
            .restrict(&["refs/tags/v", "refs/heads/"])
            .unwrap();
        assert_eq!(narrower.prefixes, Some(vec!["refs/tags/v".into()]));
        assert_eq!(list.clone().restrict(&[]).unwrap(), list);
        assert_eq!(list.restrict(&["bad prefix"]), Err(Error::InvalidPrefix));
    }

    #[test]
    fn restrict_intersects_previous_and_requested_coverage() {
        let tag = format!("{B} refs/tags/v1\n");
        let covered = v0(&[tag.as_bytes()])
            .unwrap()
            .restrict(&["refs/tags/v", "refs/heads/"])
            .unwrap();
        let cases: &[(&[&str], &[&str])] = &[
            (&["refs/tags/"], &["refs/tags/v"]),
            (&["refs/tags/v1"], &["refs/tags/v1"]),
            (&["refs/tags/v"], &["refs/tags/v"]),
            (
                &["refs/tags/", "refs/heads/main", "refs/remotes/"],
                &["refs/tags/v", "refs/heads/main"],
            ),
            (&["refs/remotes/"], &[]),
        ];
        for &(requested, expected) in cases {
            let result = covered.clone().restrict(requested).unwrap();
            let actual: Vec<&str> = result
                .prefixes
                .as_ref()
                .unwrap()
                .iter()
                .map(String::as_str)
                .collect();
            assert_eq!(actual, expected);
            assert!(!result.is_complete());
            for name in [
                "refs/tags/v1",
                "refs/tags/v2",
                "refs/tags/other",
                "refs/heads/main",
                "refs/remotes/origin/main",
            ] {
                assert_eq!(
                    result.covers(name),
                    expected.iter().any(|prefix| name.starts_with(prefix)),
                    "{name} with {requested:?}"
                );
            }
            assert_eq!(result.get("refs/tags/v1").is_some(), !expected.is_empty());
        }
        assert_eq!(covered.clone().restrict(&[]).unwrap(), covered);
    }
}
