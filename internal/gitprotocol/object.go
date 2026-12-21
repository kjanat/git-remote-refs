package gitprotocol

import (
	"bytes"
	"strconv"
)

type Kind uint8

const (
	KindCommit Kind = iota
	KindTree
	KindBlob
	KindTag
)

func (kind Kind) Name() string {
	switch kind {
	case KindTree:
		return "tree"
	case KindBlob:
		return "blob"
	case KindTag:
		return "tag"
	default:
		return "commit"
	}
}

func kindFromName(name []byte) (Kind, bool) {
	switch string(name) {
	case "commit":
		return KindCommit, true
	case "tree":
		return KindTree, true
	case "blob":
		return KindBlob, true
	case "tag":
		return KindTag, true
	default:
		return 0, false
	}
}

func kindFromPackType(code byte) (Kind, bool) {
	switch code {
	case 1:
		return KindCommit, true
	case 2:
		return KindTree, true
	case 3:
		return KindBlob, true
	case 4:
		return KindTag, true
	default:
		return 0, false
	}
}

type Signature struct {
	Name          []byte
	Email         []byte
	Time          int64
	OffsetMinutes int32
}

type Commit struct {
	Tree      ObjectID
	Parents   []ObjectID
	Author    Signature
	Committer Signature
	Encoding  OptionalValue[[]byte]
	Message   []byte
}

type Tag struct {
	Target     ObjectID
	TargetKind Kind
	Name       []byte
	Tagger     OptionalValue[Signature]
	Message    []byte
}

type TreeEntry struct {
	Mode uint32
	Name []byte
	ID   ObjectID
}

type Tree struct {
	Entries []TreeEntry
}

type Blob struct {
	Data []byte
}

type Object interface {
	Kind() Kind
	sealedObject()
}

func (*Commit) Kind() Kind { return KindCommit }
func (*Tree) Kind() Kind   { return KindTree }
func (*Blob) Kind() Kind   { return KindBlob }
func (*Tag) Kind() Kind    { return KindTag }

func (*Commit) sealedObject() {}
func (*Tree) sealedObject()   {}
func (*Blob) sealedObject()   {}
func (*Tag) sealedObject()    {}

func ParseObject(format ObjectFormat, kind Kind, data []byte) (Object, error) {
	switch kind {
	case KindCommit:
		return parseCommit(format, data)
	case KindTree:
		return parseTree(format, data)
	case KindTag:
		return parseTag(format, data)
	default:
		return &Blob{Data: data}, nil
	}
}

func ComputeObjectID(format ObjectFormat, kind Kind, data []byte) ObjectID {
	hasher := newObjectHasher(format)
	hasher.Write(strconv.AppendInt(append([]byte(kind.Name()), ' '), int64(len(data)), 10))
	hasher.Write([]byte{0})
	hasher.Write(data)
	return finishObjectHasher(format, hasher)
}

type objectHeader struct {
	key   []byte
	value []byte
}

func splitObjectHeaders(data []byte) ([]objectHeader, []byte) {
	head, message := data, []byte{}
	if end := bytes.Index(data, []byte("\n\n")); end >= 0 {
		head, message = data[:end], data[end+2:]
	}
	var headers []objectHeader
	for line := range bytes.SplitSeq(head, []byte("\n")) {
		if len(line) == 0 || line[0] == ' ' {
			continue
		}
		key, value, _ := bytes.Cut(line, []byte(" "))
		headers = append(headers, objectHeader{key: key, value: value})
	}
	return headers, message
}

func embeddedObjectID(format ObjectFormat, value []byte) (ObjectID, error) {
	id, ok := parseObjectIDInFormat(format, value)
	if !ok {
		return ObjectID{}, protocolViolation("invalid object ID in object")
	}
	return id, nil
}

func isRustASCIIWhitespace(character byte) bool {
	switch character {
	case ' ', '\t', '\n', '\f', '\r':
		return true
	default:
		return false
	}
}

func trimRustASCIIWhitespace(data []byte) []byte {
	start, end := 0, len(data)
	for start < end && isRustASCIIWhitespace(data[start]) {
		start++
	}
	for end > start && isRustASCIIWhitespace(data[end-1]) {
		end--
	}
	return data[start:end]
}

func parseSignature(value []byte) (Signature, error) {
	invalidSignature := protocolViolation("invalid signature")
	open := bytes.IndexByte(value, '<')
	if open < 0 {
		return Signature{}, invalidSignature
	}
	closeOffset := bytes.IndexByte(value[open:], '>')
	if closeOffset < 0 {
		return Signature{}, invalidSignature
	}
	closing := open + closeOffset
	name, _ := bytes.CutSuffix(value[:open], []byte(" "))
	parts := bytes.Split(trimRustASCIIWhitespace(value[closing+1:]), []byte(" "))
	if len(parts) != 2 {
		return Signature{}, invalidSignature
	}
	timestamp, err := strconv.ParseInt(string(parts[0]), 10, 64)
	if err != nil {
		return Signature{}, invalidSignature
	}
	zone := parts[1]
	if len(zone) != 5 || (zone[0] != '+' && zone[0] != '-') {
		return Signature{}, invalidSignature
	}
	for _, digit := range zone[1:] {
		if digit < '0' || digit > '9' {
			return Signature{}, invalidSignature
		}
	}
	twoDigits := func(pair []byte) int32 { return int32(pair[0]-'0')*10 + int32(pair[1]-'0') }
	offset := twoDigits(zone[1:3])*60 + twoDigits(zone[3:5])
	if zone[0] == '-' {
		offset = -offset
	}
	return Signature{Name: bytes.Clone(name), Email: bytes.Clone(value[open+1 : closing]), Time: timestamp, OffsetMinutes: offset}, nil
}

func parseCommit(format ObjectFormat, data []byte) (*Commit, error) {
	headers, message := splitObjectHeaders(data)
	commit := &Commit{Parents: []ObjectID{}, Message: bytes.Clone(message)}
	var hasTree, hasAuthor, hasCommitter bool
	for _, header := range headers {
		var err error
		switch {
		case string(header.key) == "tree" && !hasTree:
			commit.Tree, err = embeddedObjectID(format, header.value)
			hasTree = true
		case string(header.key) == "parent":
			var parent ObjectID
			parent, err = embeddedObjectID(format, header.value)
			commit.Parents = append(commit.Parents, parent)
		case string(header.key) == "author" && !hasAuthor:
			commit.Author, err = parseSignature(header.value)
			hasAuthor = true
		case string(header.key) == "committer" && !hasCommitter:
			commit.Committer, err = parseSignature(header.value)
			hasCommitter = true
		case string(header.key) == "encoding" && !commit.Encoding.IsPresent():
			commit.Encoding = SomeValue(bytes.Clone(header.value))
		}
		if err != nil {
			return nil, err
		}
	}
	switch {
	case !hasTree:
		return nil, protocolViolation("commit without tree")
	case !hasAuthor:
		return nil, protocolViolation("commit without author")
	case !hasCommitter:
		return nil, protocolViolation("commit without committer")
	}
	return commit, nil
}

func parseTag(format ObjectFormat, data []byte) (*Tag, error) {
	headers, message := splitObjectHeaders(data)
	tag := &Tag{Message: bytes.Clone(message)}
	var hasTarget, hasTargetKind, hasName bool
	for _, header := range headers {
		var err error
		switch {
		case string(header.key) == "object" && !hasTarget:
			tag.Target, err = embeddedObjectID(format, header.value)
			hasTarget = true
		case string(header.key) == "type" && !hasTargetKind:
			var known bool
			tag.TargetKind, known = kindFromName(header.value)
			if !known {
				err = protocolViolation("invalid tag target type")
			}
			hasTargetKind = true
		case string(header.key) == "tag" && !hasName:
			tag.Name = bytes.Clone(header.value)
			hasName = true
		case string(header.key) == "tagger" && !tag.Tagger.IsPresent():
			var tagger Signature
			tagger, err = parseSignature(header.value)
			tag.Tagger = SomeValue(tagger)
		}
		if err != nil {
			return nil, err
		}
	}
	switch {
	case !hasTarget:
		return nil, protocolViolation("tag without object")
	case !hasTargetKind:
		return nil, protocolViolation("tag without type")
	case !hasName:
		return nil, protocolViolation("tag without name")
	}
	return tag, nil
}

func parseTreeMode(text []byte) (uint32, bool) {
	if len(text) > 1 && text[0] == '+' {
		text = text[1:]
	}
	mode, err := strconv.ParseUint(string(text), 8, 32)
	return uint32(mode), err == nil
}

func parseTree(format ObjectFormat, data []byte) (*Tree, error) {
	invalidEntry := protocolViolation("invalid tree entry")
	tree := &Tree{Entries: []TreeEntry{}}
	for len(data) > 0 {
		space := bytes.IndexByte(data, ' ')
		if space < 0 {
			return nil, invalidEntry
		}
		nulOffset := bytes.IndexByte(data[space:], 0)
		if nulOffset < 0 {
			return nil, invalidEntry
		}
		nul := space + nulOffset
		mode, ok := parseTreeMode(data[:space])
		if !ok {
			return nil, invalidEntry
		}
		end := nul + 1 + format.RawLength()
		if end > len(data) {
			return nil, invalidEntry
		}
		id, _ := ObjectIDFromRaw(format, data[nul+1:end])
		tree.Entries = append(tree.Entries, TreeEntry{Mode: mode, Name: bytes.Clone(data[space+1 : nul]), ID: id})
		data = data[end:]
	}
	return tree, nil
}
