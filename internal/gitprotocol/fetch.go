package gitprotocol

import (
	"bytes"
	"context"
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
	for {
		header, err := reader.read()
		if err != nil {
			return nil, err
		}
		switch header.kind {
		case packetKindFlush, packetKindResponseEnd:
			return nil, protocolViolation("response has no packfile")
		case packetKindDelimiter:
			return nil, protocolViolation("unexpected packet")
		}
		line := trimPacketNewline(header.payload)
		if message, isError := bytes.CutPrefix(line, []byte("ERR ")); isError {
			return nil, remoteFailure(message)
		}
		if !bytes.Equal(line, []byte("packfile")) {
			if err := skipResponseSection(reader); err != nil {
				return nil, err
			}
			continue
		}
		return readSidebandPack(reader, dst)
	}
}

func skipResponseSection(reader *packetReader) error {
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

func readSidebandPack(reader *packetReader, pack []byte) ([]byte, error) {
	for {
		next, err := reader.read()
		if err != nil {
			return nil, err
		}
		switch next.kind {
		case packetKindFlush:
			if !reader.isEmpty() {
				return nil, protocolViolation("unexpected data after packfile")
			}
			return pack, nil
		case packetKindDelimiter, packetKindResponseEnd:
			return nil, protocolViolation("unexpected packet")
		}
		if len(next.payload) == 0 {
			return nil, protocolViolation("invalid sideband packet")
		}
		switch band, chunk := next.payload[0], next.payload[1:]; band {
		case 1:
			pack = append(pack, chunk...)
		case 2:
		case 3:
			return nil, remoteFailure(chunk)
		default:
			return nil, protocolViolation("invalid sideband packet")
		}
	}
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
	objects := make([]IdentifiedObject, len(packed))
	byID := make(map[ObjectID]Object, len(packed))
	for index, entry := range packed {
		if index%cancellationCheckInterval == 0 {
			if err := ctx.Err(); err != nil {
				return Fetched{}, err
			}
		}
		object, err := ParseObject(format, entry.kind, entry.data)
		if err != nil {
			return Fetched{}, err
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
