package gitprotocol

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"testing"
	"time"
)

func packObjectHeader(code byte, size int) []byte {
	header := []byte{code<<4 | byte(size&15)}
	for rest := size >> 4; rest > 0; rest >>= 7 {
		header[len(header)-1] |= 0x80
		header = append(header, byte(rest&0x7f))
	}
	return header
}

func sha1PackFromEntries(entries ...[]byte) []byte {
	pack := binary.BigEndian.AppendUint32([]byte("PACK\x00\x00\x00\x02"), uint32(len(entries)))
	for _, entry := range entries {
		pack = append(pack, entry...)
	}
	checksum := sha1.Sum(pack)
	return append(pack, checksum[:]...)
}

func fullPackEntry(t *testing.T, code byte, data []byte) []byte {
	t.Helper()
	return append(packObjectHeader(code, len(data)), zlibCompress(t, data)...)
}

var deltaTestBase = []byte("hello world, this is the base blob\n")

func deltaTestInstructions() []byte {
	delta := []byte{byte(len(deltaTestBase)), 17, 0x91, 0, 11, 6}
	return append(delta, "!!!!!\n"...)
}

func packedObjectByID(objects []packedObject, id ObjectID) (packedObject, bool) {
	for _, object := range objects {
		if object.id == id {
			return object, true
		}
	}
	return packedObject{}, false
}

func TestResolvesOffsetAndRefDeltas(t *testing.T) {
	base := fullPackEntry(t, 3, deltaTestBase)
	baseID := ComputeObjectID(ObjectFormatSHA1, KindBlob, deltaTestBase)
	offsetDelta := append(packObjectHeader(6, len(deltaTestInstructions())), byte(len(base)))
	offsetDelta = append(offsetDelta, zlibCompress(t, deltaTestInstructions())...)
	refDelta := append(packObjectHeader(7, len(deltaTestInstructions())), baseID.Bytes()...)
	refDelta = append(refDelta, zlibCompress(t, deltaTestInstructions())...)
	objects, err := parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(base, offsetDelta, refDelta), DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	expected := []byte("hello world!!!!!\n")
	derived, found := packedObjectByID(objects, ComputeObjectID(ObjectFormatSHA1, KindBlob, expected))
	if len(objects) != 2 || !found || derived.kind != KindBlob || !bytes.Equal(derived.data, expected) {
		t.Fatalf("objects = %#v", objects)
	}
	original, found := packedObjectByID(objects, baseID)
	if !found || !bytes.Equal(original.data, deltaTestBase) {
		t.Fatalf("base = %#v", original)
	}
	if compareObjectIDs(objects[0].id, objects[1].id) >= 0 {
		t.Fatal("objects are not sorted by ID")
	}
}

func TestResolvesRefDeltaBeforeItsBase(t *testing.T) {
	baseID := ComputeObjectID(ObjectFormatSHA1, KindBlob, deltaTestBase)
	refDelta := append(packObjectHeader(7, len(deltaTestInstructions())), baseID.Bytes()...)
	refDelta = append(refDelta, zlibCompress(t, deltaTestInstructions())...)
	objects, err := parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(refDelta, fullPackEntry(t, 3, deltaTestBase)), DefaultLimits())
	if err != nil || len(objects) != 2 {
		t.Fatalf("objects = %#v, %v", objects, err)
	}
}

func TestResolvesLongRefDeltaChainsListedBeforeTheirBases(t *testing.T) {
	const chainLength = 20_000
	blobs := make([][]byte, chainLength+1)
	for index := range blobs {
		blobs[index] = fmt.Appendf(nil, "blob %d", index)
	}
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	entries := make([][]byte, 0, len(blobs))
	for index := chainLength; index > 0; index-- {
		delta := []byte{byte(len(blobs[index-1])), byte(len(blobs[index])), byte(len(blobs[index]))}
		delta = append(delta, blobs[index]...)
		compressed.Reset()
		writer.Reset(&compressed)
		if _, err := writer.Write(delta); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		entry := append(packObjectHeader(7, len(delta)), ComputeObjectID(ObjectFormatSHA1, KindBlob, blobs[index-1]).Bytes()...)
		entries = append(entries, append(entry, compressed.Bytes()...))
	}
	entries = append(entries, fullPackEntry(t, 3, blobs[0]))
	pack := sha1PackFromEntries(entries...)
	started := time.Now()
	objects, err := parsePack(t.Context(), ObjectFormatSHA1, pack, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("resolving the chain took %v", elapsed)
	}
	if len(objects) != len(blobs) {
		t.Fatalf("got %d objects, want %d", len(objects), len(blobs))
	}
	last, found := packedObjectByID(objects, ComputeObjectID(ObjectFormatSHA1, KindBlob, blobs[chainLength]))
	if !found || !bytes.Equal(last.data, blobs[chainLength]) {
		t.Fatalf("chain end = %q, %t", last.data, found)
	}
}

func encodeOffsetDistance(distance int) []byte {
	encoded := []byte{byte(distance & 0x7f)}
	for distance >>= 7; distance > 0; distance >>= 7 {
		distance--
		encoded = append([]byte{0x80 | byte(distance&0x7f)}, encoded...)
	}
	return encoded
}

func TestResolvesDistantOffsetDeltasInVersion3Packs(t *testing.T) {
	data := make([]byte, 4000)
	for n := range data {
		data[n] = byte(uint32(n) * 2_654_435_761 >> 13)
	}
	base := fullPackEntry(t, 3, data)
	if len(base) <= 300 {
		t.Fatalf("base entry is only %d bytes", len(base))
	}
	delta := []byte{0xa0, 0x1f, 4, 0x91, 0, 4}
	entry := append(packObjectHeader(6, len(delta)), encodeOffsetDistance(len(base))...)
	entry = append(entry, zlibCompress(t, delta)...)
	packed := sha1PackFromEntries(base, entry)
	packed[7] = 3
	trailer := len(packed) - sha1.Size
	checksum := sha1.Sum(packed[:trailer])
	packed = append(packed[:trailer], checksum[:]...)
	objects, err := parsePack(t.Context(), ObjectFormatSHA1, packed, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	derived, found := packedObjectByID(objects, ComputeObjectID(ObjectFormatSHA1, KindBlob, data[:4]))
	if !found || !bytes.Equal(derived.data, data[:4]) {
		t.Fatalf("objects = %#v", objects)
	}
}

func TestEnforcesTotalSizeAcrossObjects(t *testing.T) {
	tight := DefaultLimits()
	tight.MaxTotalSize = uint64(len(deltaTestBase)*2 - 1)
	_, err := parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(fullPackEntry(t, 3, deltaTestBase), fullPackEntry(t, 3, deltaTestBase)), tight)
	requireProtocolError(t, err, Error{Code: ErrorCodeLimitExceeded, Detail: "total object size"})
}

func TestReadsEmptyObjects(t *testing.T) {
	objects, err := parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(fullPackEntry(t, 3, nil)), DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	empty, found := packedObjectByID(objects, ComputeObjectID(ObjectFormatSHA1, KindBlob, nil))
	if !found || empty.kind != KindBlob || len(empty.data) != 0 {
		t.Fatalf("objects = %#v", objects)
	}
}

func TestRejectsCorruptionAndEnforcesLimits(t *testing.T) {
	corrupt := sha1PackFromEntries(fullPackEntry(t, 3, deltaTestBase))
	corrupt[14] ^= 1
	_, err := parsePack(t.Context(), ObjectFormatSHA1, corrupt, DefaultLimits())
	requireProtocolError(t, err, Error{Code: ErrorCodeChecksumMismatch})

	small := DefaultLimits()
	small.MaxObjectSize = 4
	_, err = parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(fullPackEntry(t, 3, deltaTestBase)), small)
	requireProtocolError(t, err, Error{Code: ErrorCodeLimitExceeded, Detail: "object size"})

	few := DefaultLimits()
	few.MaxObjects = 0
	_, err = parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(fullPackEntry(t, 3, deltaTestBase)), few)
	requireProtocolError(t, err, Error{Code: ErrorCodeLimitExceeded, Detail: "object count"})

	missing := append(packObjectHeader(7, len(deltaTestInstructions())), bytes.Repeat([]byte{9}, 20)...)
	missing = append(missing, zlibCompress(t, deltaTestInstructions())...)
	_, err = parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(missing), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("delta base missing from pack"))

	wrongSize := append(packObjectHeader(3, len(deltaTestBase)+1), zlibCompress(t, deltaTestBase)...)
	_, err = parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(wrongSize), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("invalid compressed object"))
	shortSize := append(packObjectHeader(3, len(deltaTestBase)-1), zlibCompress(t, deltaTestBase)...)
	_, err = parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(shortSize), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("invalid compressed object"))
	badChecksum := fullPackEntry(t, 3, deltaTestBase)
	badChecksum[len(badChecksum)-1] ^= 1
	_, err = parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(badChecksum), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("invalid compressed object"))

	_, err = parsePack(t.Context(), ObjectFormatSHA1, []byte("PACK\x00\x00\x00\x04\x00\x00\x00\x00aaaaaaaaaaaaaaaaaaaa"), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("unsupported pack version"))
	_, err = parsePack(t.Context(), ObjectFormatSHA1, []byte("PACK"), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("invalid pack header"))
	_, err = parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(fullPackEntry(t, 5, deltaTestBase)), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("invalid object type"))
	trailing := append(fullPackEntry(t, 3, deltaTestBase), 0)
	_, err = parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(trailing), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("unexpected data after pack objects"))
	truncated := binary.BigEndian.AppendUint32([]byte("PACK\x00\x00\x00\x02"), 2)
	truncated = append(truncated, fullPackEntry(t, 3, deltaTestBase)...)
	checksum := sha1.Sum(truncated)
	_, err = parsePack(t.Context(), ObjectFormatSHA1, append(truncated, checksum[:]...), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("truncated pack"))
	overflow := sha1PackFromEntries(append([]byte{0xb0}, bytes.Repeat([]byte{0xff}, 9)...))
	_, err = parsePack(t.Context(), ObjectFormatSHA1, overflow, DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("size overflow"))
	tooFar := append(packObjectHeader(6, len(deltaTestInstructions())), 13)
	tooFar = append(tooFar, zlibCompress(t, deltaTestInstructions())...)
	_, err = parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(tooFar), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("invalid delta base offset"))
	hugeOffset := append(packObjectHeader(6, len(deltaTestInstructions())), bytes.Repeat([]byte{0xff}, 10)...)
	hugeOffset = append(hugeOffset, 0x7f)
	_, err = parsePack(t.Context(), ObjectFormatSHA1, sha1PackFromEntries(hugeOffset), DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("invalid delta base offset"))
}

func TestRejectsOutOfRangeDeltaCopies(t *testing.T) {
	budget := objectSizeBudget{limits: DefaultLimits()}
	baseSize := byte(len(deltaTestBase))
	for _, delta := range [][]byte{
		{baseSize, 4, 0x91, 200, 4},
		{baseSize, 4, 0},
		{1, 4, 4, 'a', 'b', 'c', 'd'},
		{baseSize, 4, 9, 'a'},
		{baseSize, 2, 3, 'a', 'b', 'c'},
		{baseSize, 3, 2, 'o', 'k'},
		{baseSize, 4, 0x91, 0},
	} {
		if _, err := applyDelta(deltaTestBase, delta, &budget); err == nil {
			t.Errorf("applyDelta(%v) succeeded", delta)
		}
	}
	result, err := applyDelta(deltaTestBase, []byte{baseSize, 2, 2, 'o', 'k'}, &budget)
	if err != nil || string(result) != "ok" {
		t.Fatalf("applyDelta = %q, %v", result, err)
	}
	_, err = applyDelta(deltaTestBase, []byte{baseSize, 0x80, 0x80, 0x80, 0x80, 0x01}, &budget)
	requireProtocolError(t, err, Error{Code: ErrorCodeLimitExceeded, Detail: "object size"})
}

func TestRejectsDeltaCopyOffsetsWithTheHighBitSet(t *testing.T) {
	budget := objectSizeBudget{limits: DefaultLimits()}
	for _, delta := range [][]byte{
		{1, 1, 0x98, 0x80, 1},
		{1, 1, 0x9f, 0xff, 0xff, 0xff, 0xff, 1},
	} {
		_, err := applyDelta([]byte("a"), delta, &budget)
		requireProtocolError(t, err, protocolViolationValue("invalid delta"))
	}
}

func TestPackHashesSHA256Trailers(t *testing.T) {
	pack := binary.BigEndian.AppendUint32([]byte("PACK\x00\x00\x00\x02"), 1)
	pack = append(pack, fullPackEntry(t, 3, deltaTestBase)...)
	hasher := newObjectHasher(ObjectFormatSHA256)
	hasher.Write(pack)
	pack = hasher.Sum(pack)
	objects, err := parsePack(t.Context(), ObjectFormatSHA256, pack, DefaultLimits())
	if err != nil || len(objects) != 1 || objects[0].id != ComputeObjectID(ObjectFormatSHA256, KindBlob, deltaTestBase) {
		t.Fatalf("objects = %#v, %v", objects, err)
	}
	_, err = parsePack(t.Context(), ObjectFormatSHA1, pack, DefaultLimits())
	requireProtocolError(t, err, Error{Code: ErrorCodeChecksumMismatch})
}

type contextCancelledAfterErrCalls struct {
	context.Context
	uncancelledCalls int
}

func (ctx *contextCancelledAfterErrCalls) Err() error {
	if ctx.uncancelledCalls == 0 {
		return context.Canceled
	}
	ctx.uncancelledCalls--
	return nil
}

func TestParsePackStopsResolvingTheDeltasOfOneBaseWhenCancelled(t *testing.T) {
	const deltaCount, deltasWithinBudget = 100, 80
	base := bytes.Repeat([]byte{'b'}, 32)
	baseID := ComputeObjectID(ObjectFormatSHA1, KindBlob, base)
	entries := [][]byte{fullPackEntry(t, 3, base)}
	reservedBeforeResolution := uint64(len(base))
	for index := range deltaCount {
		result := fmt.Appendf(nil, "%031d\n", index)
		delta := append([]byte{byte(len(base)), byte(len(result)), byte(len(result))}, result...)
		reservedBeforeResolution += uint64(len(delta))
		entry := append(packObjectHeader(7, len(delta)), baseID.Bytes()...)
		entries = append(entries, append(entry, zlibCompress(t, delta)...))
	}
	limits := DefaultLimits()
	limits.MaxTotalSize = reservedBeforeResolution + deltasWithinBudget*32
	headerChecks := (len(entries) + cancellationCheckInterval - 1) / cancellationCheckInterval
	ctx := &contextCancelledAfterErrCalls{Context: t.Context(), uncancelledCalls: headerChecks + 1}
	objects, err := parsePack(ctx, ObjectFormatSHA1, sha1PackFromEntries(entries...), limits)
	if !errors.Is(err, context.Canceled) || objects != nil {
		t.Fatalf("parsePack = %v, %v, want context.Canceled before the size limit", objects, err)
	}
}

func TestParsePackStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	objects, err := parsePack(ctx, ObjectFormatSHA1, sha1PackFromEntries(fullPackEntry(t, 3, deltaTestBase)), DefaultLimits())
	if !errors.Is(err, context.Canceled) || objects != nil {
		t.Fatalf("parsePack = %v, %v, want context.Canceled", objects, err)
	}
}
