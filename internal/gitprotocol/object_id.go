package gitprotocol

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"hash"
)

type ObjectFormat uint8

const (
	ObjectFormatSHA1 ObjectFormat = iota
	ObjectFormatSHA256
)

func (format ObjectFormat) Name() string {
	if format == ObjectFormatSHA256 {
		return "sha256"
	}
	return "sha1"
}

func (format ObjectFormat) RawLength() int {
	if format == ObjectFormatSHA256 {
		return sha256.Size
	}
	return sha1.Size
}

func (format ObjectFormat) HexLength() int { return format.RawLength() * 2 }

func objectFormatFromName(name []byte) (ObjectFormat, bool) {
	switch string(name) {
	case "sha1":
		return ObjectFormatSHA1, true
	case "sha256":
		return ObjectFormatSHA256, true
	default:
		return 0, false
	}
}

func newObjectHasher(format ObjectFormat) hash.Hash {
	if format == ObjectFormatSHA256 {
		return sha256.New()
	}
	return sha1.New()
}

func finishObjectHasher(format ObjectFormat, hasher hash.Hash) ObjectID {
	id := ObjectID{format: format}
	hasher.Sum(id.digest[:0])
	return id
}

type ObjectID struct {
	format ObjectFormat
	digest [sha256.Size]byte
}

func ObjectIDFromRaw(format ObjectFormat, raw []byte) (ObjectID, bool) {
	if len(raw) != format.RawLength() {
		return ObjectID{}, false
	}
	id := ObjectID{format: format}
	copy(id.digest[:], raw)
	return id, true
}

func ParseObjectID(text string) (ObjectID, bool) {
	switch len(text) {
	case ObjectFormatSHA1.HexLength():
		return parseObjectIDInFormat(ObjectFormatSHA1, []byte(text))
	case ObjectFormatSHA256.HexLength():
		return parseObjectIDInFormat(ObjectFormatSHA256, []byte(text))
	default:
		return ObjectID{}, false
	}
}

func parseObjectIDInFormat(format ObjectFormat, text []byte) (ObjectID, bool) {
	if len(text) != format.HexLength() {
		return ObjectID{}, false
	}
	id := ObjectID{format: format}
	for index := range format.RawLength() {
		high, highOK := hexDigitValue(text[2*index])
		low, lowOK := hexDigitValue(text[2*index+1])
		if !highOK || !lowOK {
			return ObjectID{}, false
		}
		id.digest[index] = high<<4 | low
	}
	return id, true
}

func hexDigitValue(digit byte) (byte, bool) {
	switch {
	case digit >= '0' && digit <= '9':
		return digit - '0', true
	case digit >= 'a' && digit <= 'f':
		return digit - 'a' + 10, true
	case digit >= 'A' && digit <= 'F':
		return digit - 'A' + 10, true
	default:
		return 0, false
	}
}

func (id ObjectID) Format() ObjectFormat { return id.format }

func (id ObjectID) Bytes() []byte { return id.digest[:id.format.RawLength()] }

func (id ObjectID) IsNull() bool {
	for _, digestByte := range id.Bytes() {
		if digestByte != 0 {
			return false
		}
	}
	return true
}

func (id ObjectID) String() string { return hex.EncodeToString(id.Bytes()) }

func compareObjectIDs(left, right ObjectID) int {
	if left.format != right.format {
		return int(left.format) - int(right.format)
	}
	return bytes.Compare(left.digest[:], right.digest[:])
}
