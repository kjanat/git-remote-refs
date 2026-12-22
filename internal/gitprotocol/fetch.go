package gitprotocol

import (
	"bytes"
	"context"
	"io"
)

type IdentifiedObject struct {
	ID     ObjectID
	Object Object
}

type Fetched struct {
	Wanted  []IdentifiedObject
	Objects []IdentifiedObject
}

func checkWantedFormat(capabilities Capabilities, wants []ObjectID) error {
	for _, want := range wants {
		if want.Format() != capabilities.ObjectFormat() {
			return errorWithCode(ErrorCodeUnsupportedObjectFormat)
		}
	}
	return nil
}

func (remote *Remote) FetchRequest(capabilities Capabilities, wants []ObjectID) (HTTPRequest, error) {
	if _, present := capabilities.Lookup("fetch"); !present {
		return HTTPRequest{}, unsupportedFeature("fetch")
	}
	if !capabilities.Supports("fetch", "shallow") {
		return HTTPRequest{}, unsupportedFeature("shallow fetch")
	}
	if len(wants) == 0 {
		return HTTPRequest{}, errorWithCode(ErrorCodeInvalidObjectID)
	}
	if err := checkWantedFormat(capabilities, wants); err != nil {
		return HTTPRequest{}, err
	}
	var writer packetWriter
	if err := writer.line("command=fetch"); err != nil {
		return HTTPRequest{}, err
	}
	if err := capabilities.writeObjectFormat(&writer); err != nil {
		return HTTPRequest{}, err
	}
	writer.delimiter()
	lines := []string{"ofs-delta", "no-progress", "deepen 1"}
	if capabilities.Supports("fetch", "filter") {
		lines = append(lines, "filter tree:0")
	}
	for _, want := range wants {
		lines = append(lines, "want "+want.String())
	}
	lines = append(lines, "done")
	for _, line := range lines {
		if err := writer.line(line); err != nil {
			return HTTPRequest{}, err
		}
	}
	writer.flush()
	return remote.post(writer.finish()), nil
}

func extractPackfile(body []byte) ([]byte, error) {
	return extractPackInto(body, nil)
}

func extractPackInto(body, dst []byte) ([]byte, error) {
	reader := newPacketReader(body)
	if err := findPackfile(reader); err != nil {
		return nil, err
	}
	for {
		chunk, err := nextBand(reader)
		if err == io.EOF {
			if !reader.isEmpty() {
				return nil, protocolViolation("unexpected data after packfile")
			}
			return dst, nil
		}
		if err != nil {
			return nil, err
		}
		dst = append(dst, chunk...)
	}
}

type packetSource interface{ read() (packet, error) }

func findPackfile(reader packetSource) error {
	for {
		header, err := reader.read()
		if err != nil {
			return err
		}
		switch header.kind {
		case packetKindFlush, packetKindResponseEnd:
			return protocolViolation("response has no packfile")
		case packetKindDelimiter:
			return protocolViolation("unexpected packet")
		}
		line := trimPacketNewline(header.payload)
		if message, isError := bytes.CutPrefix(line, []byte("ERR ")); isError {
			return remoteFailure(message)
		}
		if !bytes.Equal(line, []byte("packfile")) {
			if err := skipResponseSection(reader); err != nil {
				return err
			}
			continue
		}
		return nil
	}
}

func skipResponseSection(reader packetSource) error {
	for {
		next, err := reader.read()
		if err != nil {
			return err
		}
		switch next.kind {
		case packetKindDelimiter:
			return nil
		case packetKindFlush, packetKindResponseEnd:
			return protocolViolation("response has no packfile")
		}
	}
}

func nextBand(reader packetSource) ([]byte, error) {
	for {
		next, err := reader.read()
		if err != nil {
			return nil, err
		}
		switch next.kind {
		case packetKindFlush:
			return nil, io.EOF
		case packetKindDelimiter, packetKindResponseEnd:
			return nil, protocolViolation("unexpected packet")
		}
		if len(next.payload) == 0 {
			return nil, protocolViolation("invalid sideband packet")
		}
		switch band, chunk := next.payload[0], next.payload[1:]; band {
		case 1:
			if len(chunk) > 0 {
				return chunk, nil
			}
		case 2:
		case 3:
			return nil, remoteFailure(chunk)
		default:
			return nil, protocolViolation("invalid sideband packet")
		}
	}
}

type sidebandReader struct {
	src     io.Reader
	storage [maximumPacketLength]byte
	pending []byte
	err     error
}

// Packet payloads borrow the buffer until the next call to read.
func (r *sidebandReader) read() (packet, error) {
	header := r.storage[:4]
	if _, err := io.ReadFull(r.src, header); err != nil {
		return packet{}, protocolViolation("truncated packet header")
	}
	size, err := packetSize(header)
	if err != nil {
		return packet{}, err
	}
	if size < 4 {
		return packet{kind: packetKind(size)}, nil
	}
	payload := r.storage[4:size]
	if _, err := io.ReadFull(r.src, payload); err != nil {
		return packet{}, protocolViolation("truncated packet")
	}
	return packet{kind: packetKindData, payload: payload}, nil
}

func (r *sidebandReader) Read(p []byte) (int, error) {
	if len(r.pending) == 0 && r.err == nil {
		r.pending, r.err = nextBand(r)
		if r.err == io.EOF {
			if _, err := io.ReadFull(r.src, r.storage[:1]); err != io.EOF {
				r.err = protocolViolation("unexpected data after packfile")
			}
		}
	}
	n := copy(p, r.pending)
	r.pending = r.pending[n:]
	return n, r.err
}

func (session *RemoteSession) ReadFetch(ctx context.Context, response HTTPResponse, oids []string, body io.Reader) (Fetched, error) {
	wants, err := parseWantedObjectIDs(oids)
	if err != nil {
		return Fetched{}, err
	}
	caps, err := session.protocolV2Capabilities()
	if err != nil {
		return Fetched{}, err
	}
	if _, err := successfulResponseBody(response, resultContentType); err != nil {
		return Fetched{}, err
	}
	if err := checkWantedFormat(caps, wants); err != nil {
		return Fetched{}, err
	}
	r := &sidebandReader{src: body}
	if err := findPackfile(r); err != nil {
		return Fetched{}, err
	}
	format := caps.ObjectFormat()
	packed, err := readPack(ctx, format, r, DefaultLimits())
	if r.err != nil && r.err != io.EOF {
		return Fetched{}, r.err
	}
	if err != nil {
		return Fetched{}, err
	}
	return decodeObjects(ctx, format, packed, wants)
}

func ParseFetch(ctx context.Context, capabilities Capabilities, response HTTPResponse, wants []ObjectID, limits Limits) (Fetched, error) {
	return parseFetch(ctx, capabilities, response, wants, limits, nil)
}

func parseFetch(ctx context.Context, capabilities Capabilities, response HTTPResponse, wants []ObjectID, limits Limits, dst []byte) (Fetched, error) {
	body, err := successfulResponseBody(response, resultContentType)
	if err != nil {
		return Fetched{}, err
	}
	// A host may have rediscovered the remote while this pack was in flight.
	// Reject IDs from the previous format before decoding with the wrong width.
	if err := checkWantedFormat(capabilities, wants); err != nil {
		return Fetched{}, err
	}
	format := capabilities.ObjectFormat()
	pack, err := extractPackInto(body, dst)
	if err != nil {
		return Fetched{}, err
	}
	packed, err := parsePack(ctx, format, pack, limits)
	if err != nil {
		return Fetched{}, err
	}
	return decodeObjects(ctx, format, packed, wants)
}

func decodeObjects(ctx context.Context, format ObjectFormat, packed []packedObject, wants []ObjectID) (Fetched, error) {
	objects := make([]IdentifiedObject, len(packed))
	byID := make(map[ObjectID]Object, len(packed))
	for index, entry := range packed {
		if index%cancellationCheckInterval == 0 {
			if err := ctx.Err(); err != nil {
				return Fetched{}, err
			}
		}
		var object Object
		if entry.kind == KindBlob {
			object = &Blob{Data: entry.data}
		} else {
			var err error
			object, err = ParseObject(format, entry.kind, entry.data)
			if err != nil {
				return Fetched{}, err
			}
		}
		objects[index] = IdentifiedObject{ID: entry.id, Object: object}
		byID[entry.id] = object
	}
	wanted := make([]IdentifiedObject, len(wants))
	for index, want := range wants {
		object, found := byID[want]
		if !found {
			return Fetched{}, missingObject(want)
		}
		wanted[index] = IdentifiedObject{ID: want, Object: object}
	}
	if err := ctx.Err(); err != nil {
		return Fetched{}, err
	}
	return Fetched{Wanted: wanted, Objects: objects}, nil
}
