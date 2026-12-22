use crate::Error;
use crate::Kind;
use crate::ObjectFormat;
use crate::ObjectId;
use crate::object::object_id;
use crate::oid::Hasher;
use alloc::boxed::Box;
use alloc::collections::BTreeMap;
use alloc::vec;
use alloc::vec::Vec;
use miniz_oxide::inflate::TINFLStatus;
use miniz_oxide::inflate::core::DecompressorOxide;
use miniz_oxide::inflate::core::decompress;
use miniz_oxide::inflate::core::inflate_flags;

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub struct Limits {
    pub max_objects: u32,
    pub max_object_size: usize,
    pub max_total_size: usize,
}

impl Default for Limits {
    fn default() -> Self {
        Self {
            max_objects: 100_000,
            max_object_size: 64 << 20,
            max_total_size: 256 << 20,
        }
    }
}

#[derive(PartialEq, Eq, PartialOrd, Ord)]
enum Base {
    Offset(usize),
    Id(ObjectId),
}

struct Pending {
    offset: usize,
    delta: Vec<u8>,
}

struct Budget {
    limits: Limits,
    used: usize,
}

impl Budget {
    fn reserve(&mut self, size: u64) -> Result<usize, Error> {
        let size = usize::try_from(size).map_err(|_| Error::LimitExceeded("object size"))?;
        if size > self.limits.max_object_size {
            return Err(Error::LimitExceeded("object size"));
        }
        self.used = self
            .used
            .checked_add(size)
            .filter(|&used| used <= self.limits.max_total_size)
            .ok_or(Error::LimitExceeded("total object size"))?;
        Ok(size)
    }
}

fn byte(input: &[u8], pos: &mut usize) -> Result<u8, Error> {
    let value = *input.get(*pos).ok_or(Error::Protocol("truncated pack"))?;
    *pos += 1;
    Ok(value)
}

fn varint(input: &[u8], pos: &mut usize) -> Result<u64, Error> {
    let mut value = 0u64;
    let mut shift = 0;
    loop {
        let next = byte(input, pos)?;
        if shift > 56 {
            return Err(Error::Protocol("size overflow"));
        }
        value |= u64::from(next & 0x7f) << shift;
        shift += 7;
        if next & 0x80 == 0 {
            return Ok(value);
        }
    }
}

fn apply_delta(base: &[u8], delta: &[u8], budget: &mut Budget) -> Result<Vec<u8>, Error> {
    let error = || Error::Protocol("invalid delta");
    let mut pos = 0;
    if varint(delta, &mut pos)? != base.len() as u64 {
        return Err(Error::Protocol("delta base size mismatch"));
    }
    let size = budget.reserve(varint(delta, &mut pos)?)?;
    let mut output = Vec::with_capacity(size);
    while pos < delta.len() {
        let op = byte(delta, &mut pos)?;
        let chunk = if op & 0x80 != 0 {
            let mut offset = 0usize;
            let mut len = 0usize;
            for bit in 0..4 {
                if op & (1 << bit) != 0 {
                    offset |= usize::from(byte(delta, &mut pos)?) << (8 * bit);
                }
            }
            for bit in 0..3 {
                if op & (0x10 << bit) != 0 {
                    len |= usize::from(byte(delta, &mut pos)?) << (8 * bit);
                }
            }
            if len == 0 {
                len = 0x10000;
            }
            base.get(offset..offset.checked_add(len).ok_or_else(error)?)
                .ok_or_else(error)?
        } else if op != 0 {
            let end = pos + usize::from(op);
            let insert = delta.get(pos..end).ok_or_else(error)?;
            pos = end;
            insert
        } else {
            return Err(error());
        };
        if output.len() + chunk.len() > size {
            return Err(error());
        }
        output.extend_from_slice(chunk);
    }
    if output.len() != size {
        return Err(error());
    }
    Ok(output)
}

type Objects = BTreeMap<ObjectId, (Kind, Vec<u8>)>;

fn pack_count(pack: &[u8], limits: &Limits) -> Result<u32, Error> {
    if pack.len() < 12 || &pack[..4] != b"PACK" {
        return Err(Error::Protocol("invalid pack header"));
    }
    let version = u32::from_be_bytes([pack[4], pack[5], pack[6], pack[7]]);
    if !matches!(version, 2 | 3) {
        return Err(Error::Protocol("unsupported pack version"));
    }
    let count = u32::from_be_bytes([pack[8], pack[9], pack[10], pack[11]]);
    if count > limits.max_objects {
        return Err(Error::LimitExceeded("object count"));
    }
    Ok(count)
}

enum Entry {
    Full(Kind),
    Delta(Base),
}

// An entry header is at most ten size bytes followed by a raw ID or
// offset. Retry only this bounded prefix when a packet splits the header.
fn entry_header(
    content: &[u8],
    start: usize,
    format: ObjectFormat,
) -> Result<(Entry, u64, usize), Error> {
    let trailer_len = format.raw_len();
    let mut pos = 0;
    let first = byte(content, &mut pos)?;
    let mut size = u64::from(first & 15);
    let mut shift = 4;
    let mut next = first;
    while next & 0x80 != 0 {
        next = byte(content, &mut pos)?;
        if shift > 57 {
            return Err(Error::Protocol("size overflow"));
        }
        size |= u64::from(next & 0x7f) << shift;
        shift += 7;
    }
    let code = (first >> 4) & 7;
    let base = match code {
        6 => {
            let mut distance = u64::from(byte(content, &mut pos)? & 0x7f);
            let mut current = content[pos - 1];
            while current & 0x80 != 0 {
                current = byte(content, &mut pos)?;
                distance = distance
                    .checked_add(1)
                    .and_then(|d| d.checked_mul(128))
                    .ok_or(Error::Protocol("invalid delta base offset"))?
                    | u64::from(current & 0x7f);
            }
            let base = usize::try_from(distance)
                .ok()
                .and_then(|distance| start.checked_sub(distance))
                .ok_or(Error::Protocol("invalid delta base offset"))?;
            Entry::Delta(Base::Offset(base))
        }
        7 => {
            let raw = content
                .get(pos..pos + trailer_len)
                .ok_or(Error::Protocol("truncated pack"))?;
            let base = ObjectId::from_raw(format, raw).ok_or(Error::Protocol("truncated pack"))?;
            pos += trailer_len;
            Entry::Delta(Base::Id(base))
        }
        _ => Entry::Full(Kind::from_pack_type(code).ok_or(Error::Protocol("invalid object type"))?),
    };
    Ok((base, size, pos))
}

struct Inflating {
    start: usize,
    entry: Entry,
    output: Vec<u8>,
    written: usize,
}

pub(crate) struct Decoder {
    format: ObjectFormat,
    budget: Budget,
    checksum: Option<Hasher>,
    position: usize,
    remaining: Option<u32>,
    prefix: Vec<u8>,
    inflater: Box<DecompressorOxide>,
    current: Option<Inflating>,
    ready: Vec<(usize, Kind, Vec<u8>)>,
    waiting: BTreeMap<Base, Vec<Pending>>,
}

impl Decoder {
    pub(crate) fn new(format: ObjectFormat, limits: Limits) -> Self {
        Self {
            format,
            budget: Budget { limits, used: 0 },
            checksum: Some(Hasher::new(format)),
            position: 0,
            remaining: None,
            prefix: Vec::new(),
            inflater: Box::default(),
            current: None,
            ready: Vec::new(),
            waiting: BTreeMap::new(),
        }
    }

    pub(crate) fn push(&mut self, mut input: &[u8]) -> Result<(), Error> {
        while !input.is_empty() {
            if self.remaining == Some(0) {
                if input.len() > self.format.raw_len() - self.prefix.len() {
                    return Err(Error::Protocol("unexpected data after pack objects"));
                }
                self.prefix.extend_from_slice(input);
                break;
            }
            if self.current.is_none() {
                let max = if self.remaining.is_none() { 12 } else { 42 };
                let take = input.len().min(max - self.prefix.len());
                let prior = self.prefix.len();
                self.prefix.extend_from_slice(&input[..take]);
                let consumed = if self.remaining.is_none() {
                    if self.prefix.len() < 12 {
                        break;
                    }
                    self.remaining = Some(pack_count(&self.prefix, &self.budget.limits)?);
                    12
                } else {
                    let (entry, size, used) =
                        match entry_header(&self.prefix, self.position, self.format) {
                            Err(Error::Protocol("truncated pack")) if self.prefix.len() < max => {
                                break;
                            }
                            result => result?,
                        };
                    let size = self.budget.reserve(size)?;
                    self.inflater.init();
                    self.current = Some(Inflating {
                        start: self.position,
                        entry,
                        output: vec![0; size],
                        written: 0,
                    });
                    used
                };
                if let Some(hash) = &mut self.checksum {
                    hash.update(&self.prefix[..consumed]);
                }
                self.position = self
                    .position
                    .checked_add(consumed)
                    .ok_or(Error::Protocol("size overflow"))?;
                input = &input[consumed - prior..];
                self.prefix.clear();
                continue;
            }

            let current = self.current.as_mut().unwrap();
            let flags = inflate_flags::TINFL_FLAG_PARSE_ZLIB_HEADER
                | inflate_flags::TINFL_FLAG_COMPUTE_ADLER32
                | inflate_flags::TINFL_FLAG_USING_NON_WRAPPING_OUTPUT_BUF
                | inflate_flags::TINFL_FLAG_HAS_MORE_INPUT;
            let (status, used, written) = decompress(
                &mut self.inflater,
                input,
                &mut current.output,
                current.written,
                flags,
            );
            current.written += written;
            if let Some(hash) = &mut self.checksum {
                hash.update(&input[..used]);
            }
            self.position = self
                .position
                .checked_add(used)
                .ok_or(Error::Protocol("size overflow"))?;
            input = &input[used..];
            match status {
                // An exact output fill can precede the zlib trailer in the next chunk.
                TINFLStatus::NeedsMoreInput | TINFLStatus::HasMoreOutput if input.is_empty() => {
                    break;
                }
                TINFLStatus::Done if current.written == current.output.len() => {}
                _ => return Err(Error::Protocol("invalid compressed object")),
            }
            let current = self.current.take().unwrap();
            match current.entry {
                Entry::Full(kind) => self.ready.push((current.start, kind, current.output)),
                Entry::Delta(base) => self.waiting.entry(base).or_default().push(Pending {
                    offset: current.start,
                    delta: current.output,
                }),
            }
            *self.remaining.as_mut().unwrap() -= 1;
        }
        Ok(())
    }

    pub(crate) fn finish(self) -> Result<Objects, Error> {
        if self.remaining.is_none() {
            return Err(Error::Protocol("invalid pack header"));
        }
        if self.remaining != Some(0) || self.prefix.len() != self.format.raw_len() {
            return Err(Error::Protocol("truncated pack"));
        }
        if let Some(hash) = self.checksum
            && hash.finish().as_bytes() != self.prefix
        {
            return Err(Error::ChecksumMismatch);
        }
        let Self {
            format,
            mut ready,
            mut waiting,
            mut budget,
            ..
        } = self;
        // Each base wakes its dependents once, including forward REF_DELTA
        // references. Duplicate IDs can still have distinct offset dependents.
        let mut objects = BTreeMap::new();
        while let Some((offset, kind, data)) = ready.pop() {
            let id = object_id(format, kind, &data);
            for key in [Base::Offset(offset), Base::Id(id)] {
                if let Some(children) = waiting.remove(&key) {
                    for child in children {
                        let expanded = apply_delta(&data, &child.delta, &mut budget)?;
                        ready.push((child.offset, kind, expanded));
                    }
                }
            }
            objects.insert(id, (kind, data));
        }
        if !waiting.is_empty() {
            return Err(Error::Protocol("delta base missing from pack"));
        }
        Ok(objects)
    }
}

// Buffered callers can authenticate the whole pack before allocating object
// storage. The incremental path hashes exactly the bytes consumed instead.
pub(crate) fn parse(format: ObjectFormat, pack: &[u8], limits: &Limits) -> Result<Objects, Error> {
    if pack.len() < 12 + format.raw_len() {
        return Err(Error::Protocol("invalid pack header"));
    }
    pack_count(pack, limits)?;
    let (content, trailer) = pack.split_at(pack.len() - format.raw_len());
    let mut hash = Hasher::new(format);
    hash.update(content);
    if hash.finish().as_bytes() != trailer {
        return Err(Error::ChecksumMismatch);
    }
    let mut decoder = Decoder::new(format, *limits);
    decoder.checksum = None;
    decoder.push(pack)?;
    decoder.finish()
}

#[cfg(test)]
mod tests {
    use super::*;
    use miniz_oxide::deflate::compress_to_vec_zlib;

    fn header(code: u8, size: usize) -> Vec<u8> {
        let mut out = vec![(code << 4) | (size & 15) as u8];
        let mut rest = size >> 4;
        while rest > 0 {
            *out.last_mut().unwrap() |= 0x80;
            out.push((rest & 0x7f) as u8);
            rest >>= 7;
        }
        out
    }

    fn pack(entries: &[Vec<u8>]) -> Vec<u8> {
        let mut out = b"PACK\0\0\0\x02".to_vec();
        out.extend_from_slice(&(entries.len() as u32).to_be_bytes());
        for entry in entries {
            out.extend_from_slice(entry);
        }
        let mut hasher = Hasher::new(ObjectFormat::Sha1);
        hasher.update(&out);
        out.extend_from_slice(hasher.finish().as_bytes());
        out
    }

    fn full(code: u8, data: &[u8]) -> Vec<u8> {
        let mut out = header(code, data.len());
        out.extend(compress_to_vec_zlib(data, 6));
        out
    }

    const BASE: &[u8] = b"hello world, this is the base blob\n";

    fn delta() -> Vec<u8> {
        let mut delta = vec![BASE.len() as u8, 17];
        delta.extend_from_slice(&[0x91, 0, 11]);
        delta.extend_from_slice(&[6]);
        delta.extend_from_slice(b"!!!!!\n");
        delta
    }

    #[test]
    fn resolves_offset_and_ref_deltas() {
        let base = full(3, BASE);
        let base_id = object_id(ObjectFormat::Sha1, Kind::Blob, BASE);
        let mut ofs = header(6, delta().len());
        ofs.push(base.len() as u8);
        ofs.extend(compress_to_vec_zlib(&delta(), 6));
        let mut by_ref = header(7, delta().len());
        by_ref.extend_from_slice(base_id.as_bytes());
        by_ref.extend(compress_to_vec_zlib(&delta(), 6));
        let bytes = pack(&[base, ofs, by_ref]);
        let objects = parse(ObjectFormat::Sha1, &bytes, &Limits::default()).unwrap();
        for size in 1..=bytes.len() {
            let mut decoder = Decoder::new(ObjectFormat::Sha1, Limits::default());
            for chunk in bytes.chunks(size) {
                decoder.push(chunk).unwrap();
            }
            assert_eq!(decoder.finish().unwrap(), objects);
        }
        let expected = b"hello world!!!!!\n";
        let derived = object_id(ObjectFormat::Sha1, Kind::Blob, expected);
        assert_eq!(objects.len(), 2);
        assert_eq!(objects[&derived], (Kind::Blob, expected.to_vec()));
        assert_eq!(objects[&base_id], (Kind::Blob, BASE.to_vec()));
    }

    #[test]
    fn resolves_ref_delta_before_its_base() {
        let base = full(3, BASE);
        let base_id = object_id(ObjectFormat::Sha1, Kind::Blob, BASE);
        let mut by_ref = header(7, delta().len());
        by_ref.extend_from_slice(base_id.as_bytes());
        by_ref.extend(compress_to_vec_zlib(&delta(), 6));
        let objects = parse(
            ObjectFormat::Sha1,
            &pack(&[by_ref, base]),
            &Limits::default(),
        )
        .unwrap();
        assert_eq!(objects.len(), 2);
    }

    #[test]
    fn resolves_reverse_chain_without_recursion() {
        let format = ObjectFormat::Sha1;
        let mut entries = Vec::new();
        for n in (1..=1024u32).rev() {
            let base = object_id(format, Kind::Blob, &(n - 1).to_be_bytes());
            let mut entry = header(7, 7);
            entry.extend_from_slice(base.as_bytes());
            let mut delta = vec![4, 4, 4];
            delta.extend_from_slice(&n.to_be_bytes());
            entry.extend(compress_to_vec_zlib(&delta, 1));
            entries.push(entry);
        }
        entries.push(full(3, &0u32.to_be_bytes()));
        let objects = parse(format, &pack(&entries), &Limits::default()).unwrap();
        assert_eq!(objects.len(), 1025);
    }

    fn offset(mut distance: usize) -> Vec<u8> {
        let mut out = vec![(distance & 0x7f) as u8];
        distance >>= 7;
        while distance > 0 {
            distance -= 1;
            out.insert(0, 0x80 | (distance & 0x7f) as u8);
            distance >>= 7;
        }
        out
    }

    #[test]
    fn resolves_distant_offset_deltas_in_version_3_packs() {
        let data: Vec<u8> = (0..4000u32)
            .map(|n| (n.wrapping_mul(2_654_435_761) >> 13) as u8)
            .collect();
        let base = full(3, &data);
        assert!(base.len() > 300);
        let mut delta = vec![0xa0, 0x1f, 4];
        delta.extend_from_slice(&[0x91, 0, 4]);
        let mut entry = header(6, delta.len());
        entry.extend(offset(base.len()));
        entry.extend(compress_to_vec_zlib(&delta, 6));
        let mut packed = pack(&[base, entry]);
        packed[7] = 3;
        let trailer = packed.len() - 20;
        let mut hasher = Hasher::new(ObjectFormat::Sha1);
        hasher.update(&packed[..trailer]);
        packed.truncate(trailer);
        packed.extend_from_slice(hasher.finish().as_bytes());
        let objects = parse(ObjectFormat::Sha1, &packed, &Limits::default()).unwrap();
        let derived = object_id(ObjectFormat::Sha1, Kind::Blob, &data[..4]);
        assert_eq!(objects[&derived].1, data[..4]);
    }

    #[test]
    fn enforces_total_size_across_objects() {
        let tight = Limits {
            max_total_size: BASE.len() * 2 - 1,
            ..Limits::default()
        };
        assert_eq!(
            parse(
                ObjectFormat::Sha1,
                &pack(&[full(3, BASE), full(3, BASE)]),
                &tight
            ),
            Err(Error::LimitExceeded("total object size"))
        );
    }

    #[test]
    fn reads_empty_objects() {
        let objects = parse(
            ObjectFormat::Sha1,
            &pack(&[full(3, b"")]),
            &Limits::default(),
        )
        .unwrap();
        let id = object_id(ObjectFormat::Sha1, Kind::Blob, b"");
        assert_eq!(objects[&id], (Kind::Blob, Vec::new()));
    }

    #[test]
    fn rejects_corruption_and_enforces_limits() {
        let mut corrupt = pack(&[full(3, BASE)]);
        corrupt[14] ^= 1;
        assert_eq!(
            parse(ObjectFormat::Sha1, &corrupt, &Limits::default()),
            Err(Error::ChecksumMismatch)
        );
        let small = Limits {
            max_object_size: 4,
            ..Limits::default()
        };
        assert_eq!(
            parse(ObjectFormat::Sha1, &pack(&[full(3, BASE)]), &small),
            Err(Error::LimitExceeded("object size"))
        );
        let few = Limits {
            max_objects: 0,
            ..Limits::default()
        };
        assert_eq!(
            parse(ObjectFormat::Sha1, &pack(&[full(3, BASE)]), &few),
            Err(Error::LimitExceeded("object count"))
        );
        let mut missing = header(7, delta().len());
        missing.extend_from_slice(&[9; 20]);
        missing.extend(compress_to_vec_zlib(&delta(), 6));
        assert_eq!(
            parse(ObjectFormat::Sha1, &pack(&[missing]), &Limits::default()),
            Err(Error::Protocol("delta base missing from pack"))
        );
        let mut wrong_size = header(3, BASE.len() + 1);
        wrong_size.extend(compress_to_vec_zlib(BASE, 6));
        assert!(parse(ObjectFormat::Sha1, &pack(&[wrong_size]), &Limits::default()).is_err());
        assert!(
            parse(
                ObjectFormat::Sha1,
                b"PACK\0\0\0\x04\0\0\0\0aaaaaaaaaaaaaaaaaaaa",
                &Limits::default()
            )
            .is_err()
        );
    }

    #[test]
    fn rejects_out_of_range_delta_copies() {
        let mut budget = Budget {
            limits: Limits::default(),
            used: 0,
        };
        assert!(apply_delta(BASE, &[BASE.len() as u8, 4, 0x91, 200, 4], &mut budget).is_err());
        assert!(apply_delta(BASE, &[BASE.len() as u8, 4, 0], &mut budget).is_err());
        assert!(apply_delta(BASE, &[1, 4, 4, b'a', b'b', b'c', b'd'], &mut budget).is_err());
        assert_eq!(
            apply_delta(BASE, &[BASE.len() as u8, 2, 2, b'o', b'k'], &mut budget),
            Ok(b"ok".to_vec())
        );
    }
}
