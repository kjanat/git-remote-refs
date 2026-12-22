package gitprotocol

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"math"
	"slices"
)

type Limits struct {
	MaxObjects    uint32
	MaxObjectSize uint64
	MaxTotalSize  uint64
}

func DefaultLimits() Limits {
	return Limits{MaxObjects: 100_000, MaxObjectSize: 64 << 20, MaxTotalSize: 256 << 20}
}

type packedObject struct {
	id   ObjectID
	kind Kind
	data []byte
}

type deltaBaseReference struct {
	offset    int
	id        ObjectID
	hasOffset bool
}

type pendingDelta struct {
	index int
	base  deltaBaseReference
	delta []byte
}

type resolvedEntry struct {
	kind     Kind
	data     []byte
	resolved bool
}

type objectSizeBudget struct {
	limits Limits
	used   uint64
}

func (budget *objectSizeBudget) reserve(size uint64) (int, error) {
	if size > budget.limits.MaxObjectSize || size > math.MaxInt {
		return 0, limitExceeded("object size")
	}
	if budget.used > budget.limits.MaxTotalSize || size > budget.limits.MaxTotalSize-budget.used {
		return 0, limitExceeded("total object size")
	}
	budget.used += size
	return int(size), nil
}

func readPackByte(input []byte, position *int) (byte, error) {
	if *position >= len(input) {
		return 0, protocolViolation("truncated pack")
	}
	value := input[*position]
	*position++
	return value, nil
}

func readDeltaSize(input []byte, position *int) (uint64, error) {
	var value uint64
	shift := 0
	for {
		next, err := readPackByte(input, position)
		if err != nil {
			return 0, err
		}
		if shift > 56 {
			return 0, protocolViolation("size overflow")
		}
		value |= uint64(next&0x7f) << shift
		shift += 7
		if next&0x80 == 0 {
			return value, nil
		}
	}
}

type resettableZlibReader interface {
	io.Reader
	zlib.Resetter
}

type zlibInflater struct {
	decompressor  resettableZlibReader
	trailingProbe [1]byte
}

func (inflater *zlibInflater) inflate(source *packInput, size int) ([]byte, error) {
	invalidCompressedObject := protocolViolation("invalid compressed object")

	if inflater.decompressor == nil {
		decompressor, err := zlib.NewReader(source)
		if err != nil {
			return nil, invalidCompressedObject
		}
		resettable, isResettable := decompressor.(resettableZlibReader)
		if !isResettable {
			return nil, invalidCompressedObject
		}
		inflater.decompressor = resettable
	} else if err := inflater.decompressor.Reset(source, nil); err != nil {
		return nil, invalidCompressedObject
	}
	output := make([]byte, size)
	if _, err := io.ReadFull(inflater.decompressor, output); err != nil {
		return nil, invalidCompressedObject
	}
	if extra, err := inflater.decompressor.Read(inflater.trailingProbe[:]); extra != 0 || !errors.Is(err, io.EOF) {
		return nil, invalidCompressedObject
	}

	return output, nil
}

func applyDelta(base, delta []byte, budget *objectSizeBudget) ([]byte, error) {
	invalidDelta := protocolViolation("invalid delta")
	position := 0
	baseSize, err := readDeltaSize(delta, &position)
	if err != nil {
		return nil, err
	}
	if baseSize != uint64(len(base)) {
		return nil, protocolViolation("delta base size mismatch")
	}
	resultSize, err := readDeltaSize(delta, &position)
	if err != nil {
		return nil, err
	}
	size, err := budget.reserve(resultSize)
	if err != nil {
		return nil, err
	}
	output := make([]byte, 0, size)
	for position < len(delta) {
		operation, _ := readPackByte(delta, &position)
		var chunk []byte
		switch {
		case operation&0x80 != 0:
			var offset, length uint64
			for bit := range 4 {
				if operation&(1<<bit) != 0 {
					value, err := readPackByte(delta, &position)
					if err != nil {
						return nil, err
					}
					offset |= uint64(value) << (8 * bit)
				}
			}
			for bit := range 3 {
				if operation&(0x10<<bit) != 0 {
					value, err := readPackByte(delta, &position)
					if err != nil {
						return nil, err
					}
					length |= uint64(value) << (8 * bit)
				}
			}
			if length == 0 {
				length = 0x10000
			}
			if offset > uint64(len(base)) || length > uint64(len(base))-offset {
				return nil, invalidDelta
			}
			chunk = base[offset : offset+length]
		case operation != 0:
			end := position + int(operation)
			if end > len(delta) {
				return nil, invalidDelta
			}
			chunk = delta[position:end]
			position = end
		default:
			return nil, invalidDelta
		}
		if len(output)+len(chunk) > size {
			return nil, invalidDelta
		}
		output = append(output, chunk...)
	}
	if len(output) != size {
		return nil, invalidDelta
	}
	return output, nil
}

const cancellationCheckInterval = 64

func parsePack(ctx context.Context, format ObjectFormat, pack []byte, limits Limits) ([]packedObject, error) {
	trailerLength := format.RawLength()
	if len(pack) < 12+trailerLength || !bytes.Equal(pack[:4], []byte("PACK")) {
		return nil, protocolViolation("invalid pack header")
	}
	count, err := packCount(pack, limits)
	if err != nil {
		return nil, err
	}
	content, trailer := pack[:len(pack)-trailerLength], pack[len(pack)-trailerLength:]
	checksum := newObjectHasher(format)
	checksum.Write(content)
	if !bytes.Equal(finishObjectHasher(format, checksum).Bytes(), trailer) {
		return nil, errorWithCode(ErrorCodeChecksumMismatch)
	}

	return parseEntries(ctx, format, &packInput{src: bufio.NewReader(bytes.NewReader(content[12:])), position: 12}, limits, count)
}

func packCount(pack []byte, limits Limits) (uint32, error) {
	if version := binary.BigEndian.Uint32(pack[4:8]); version != 2 && version != 3 {
		return 0, protocolViolation("unsupported pack version")
	}
	count := binary.BigEndian.Uint32(pack[8:12])
	if count > limits.MaxObjects {
		return 0, limitExceeded("object count")
	}
	return count, nil
}

// Implement both Reader and ByteReader so zlib never reads past an entry.
// Offsets and the digest count consumed bytes, excluding buffered lookahead.
type packInput struct {
	src      *bufio.Reader
	position int
	checksum hash.Hash
	one      [1]byte
}

func (in *packInput) Read(p []byte) (int, error) {
	n, err := in.src.Read(p)
	if n > math.MaxInt-in.position {
		return 0, limitExceeded("pack size")
	}
	in.position += n
	if in.checksum != nil {
		in.checksum.Write(p[:n])
	}
	return n, err
}

func (in *packInput) ReadByte() (byte, error) {
	_, err := io.ReadFull(in, in.one[:])
	return in.one[0], err
}

func (in *packInput) next() (byte, error) {
	b, err := in.ReadByte()
	if err != nil {
		return 0, protocolViolation("truncated pack")
	}
	return b, nil
}

func readPack(ctx context.Context, format ObjectFormat, src io.Reader, limits Limits) ([]packedObject, error) {
	in := &packInput{src: bufio.NewReader(src), checksum: newObjectHasher(format)}
	var header [12]byte
	if _, err := io.ReadFull(in, header[:]); err != nil || string(header[:4]) != "PACK" {
		return nil, protocolViolation("invalid pack header")
	}
	count, err := packCount(header[:], limits)
	if err != nil {
		return nil, err
	}
	return parseEntries(ctx, format, in, limits, count)
}

func parseEntries(ctx context.Context, format ObjectFormat, in *packInput, limits Limits, count uint32) ([]packedObject, error) {
	trailerLength := format.RawLength()
	budget := objectSizeBudget{limits: limits}
	var inflater zlibInflater
	entries := make([]resolvedEntry, 0, count)
	var pending []pendingDelta
	indexByOffset := make(map[int]int, count)
	startByIndex := make([]int, 0, count)

	for index := range int(count) {
		if index%cancellationCheckInterval == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		start := in.position
		first, err := in.next()
		if err != nil {
			return nil, err
		}
		size := uint64(first & 15)
		shift := 4
		for next := first; next&0x80 != 0; {
			if next, err = in.next(); err != nil {
				return nil, err
			}
			if shift > 57 {
				return nil, protocolViolation("size overflow")
			}
			size |= uint64(next&0x7f) << shift
			shift += 7
		}
		indexByOffset[start] = index
		startByIndex = append(startByIndex, start)
		switch code := (first >> 4) & 7; code {
		case 6:
			current, err := in.next()
			if err != nil {
				return nil, err
			}
			distance := uint64(current & 0x7f)
			for current&0x80 != 0 {
				if current, err = in.next(); err != nil {
					return nil, err
				}
				if distance >= math.MaxUint64/128 {
					return nil, protocolViolation("invalid delta base offset")
				}
				distance = (distance+1)*128 | uint64(current&0x7f)
			}
			if distance > uint64(start) {
				return nil, protocolViolation("invalid delta base offset")
			}
			reserved, err := budget.reserve(size)
			if err != nil {
				return nil, err
			}
			delta, err := inflater.inflate(in, reserved)
			if err != nil {
				return nil, err
			}
			base := deltaBaseReference{offset: start - int(distance), hasOffset: true}
			pending = append(pending, pendingDelta{index: index, base: base, delta: delta})
			entries = append(entries, resolvedEntry{})
		case 7:
			var raw [32]byte
			if _, err := io.ReadFull(in, raw[:trailerLength]); err != nil {
				return nil, protocolViolation("truncated pack")
			}
			baseID, _ := ObjectIDFromRaw(format, raw[:trailerLength])

			reserved, err := budget.reserve(size)
			if err != nil {
				return nil, err
			}
			delta, err := inflater.inflate(in, reserved)
			if err != nil {
				return nil, err
			}
			pending = append(pending, pendingDelta{index: index, base: deltaBaseReference{id: baseID}, delta: delta})
			entries = append(entries, resolvedEntry{})
		default:
			kind, known := kindFromPackType(code)
			if !known {
				return nil, protocolViolation("invalid object type")
			}
			reserved, err := budget.reserve(size)
			if err != nil {
				return nil, err
			}
			data, err := inflater.inflate(in, reserved)
			if err != nil {
				return nil, err
			}
			entries = append(entries, resolvedEntry{kind: kind, data: data, resolved: true})
		}
	}
	if in.checksum != nil {
		var trailer [32]byte
		if _, err := io.ReadFull(in.src, trailer[:trailerLength]); err != nil {
			return nil, protocolViolation("truncated pack")
		}
		if !bytes.Equal(finishObjectHasher(format, in.checksum).Bytes(), trailer[:trailerLength]) {
			return nil, errorWithCode(ErrorCodeChecksumMismatch)
		}
	}
	if _, err := in.src.ReadByte(); err != io.EOF {
		return nil, protocolViolation("unexpected data after pack objects")
	}

	ids := make([]ObjectID, len(entries))
	resolvedIndexes := make([]int, 0, len(entries))
	for index, entry := range entries {
		if entry.resolved {
			ids[index] = ComputeObjectID(format, entry.kind, entry.data)
			resolvedIndexes = append(resolvedIndexes, index)
		}
	}
	waitingOnOffset := make(map[int][]pendingDelta)
	waitingOnID := make(map[ObjectID][]pendingDelta)
	for _, item := range pending {
		if item.base.hasOffset {
			if _, found := indexByOffset[item.base.offset]; !found {
				return nil, protocolViolation("delta base missing from pack")
			}
			waitingOnOffset[item.base.offset] = append(waitingOnOffset[item.base.offset], item)
		} else {
			waitingOnID[item.base.id] = append(waitingOnID[item.base.id], item)
		}
	}
	unresolved := len(pending)
	resolutionSteps := 0
	checkCancellationEveryInterval := func() error {
		resolutionSteps++
		if resolutionSteps%cancellationCheckInterval == 1 {
			return ctx.Err()
		}
		return nil
	}
	for next := 0; next < len(resolvedIndexes); next++ {
		if err := checkCancellationEveryInterval(); err != nil {
			return nil, err
		}
		baseIndex := resolvedIndexes[next]
		waiters := waitingOnOffset[startByIndex[baseIndex]]
		delete(waitingOnOffset, startByIndex[baseIndex])
		waiters = append(waiters, waitingOnID[ids[baseIndex]]...)
		delete(waitingOnID, ids[baseIndex])
		base := entries[baseIndex]
		for _, item := range waiters {
			if err := checkCancellationEveryInterval(); err != nil {
				return nil, err
			}
			data, err := applyDelta(base.data, item.delta, &budget)
			if err != nil {
				return nil, err
			}
			ids[item.index] = ComputeObjectID(format, base.kind, data)
			entries[item.index] = resolvedEntry{kind: base.kind, data: data, resolved: true}
			resolvedIndexes = append(resolvedIndexes, item.index)
			unresolved--
		}
	}
	if unresolved > 0 {
		return nil, protocolViolation("delta base missing from pack")
	}

	latestByID := make(map[ObjectID]int, len(entries))
	for index := range entries {
		latestByID[ids[index]] = index
	}
	objects := make([]packedObject, 0, len(latestByID))
	for id, index := range latestByID {
		objects = append(objects, packedObject{id: id, kind: entries[index].kind, data: entries[index].data})
	}
	slices.SortFunc(objects, func(left, right packedObject) int { return compareObjectIDs(left.id, right.id) })
	return objects, nil
}
