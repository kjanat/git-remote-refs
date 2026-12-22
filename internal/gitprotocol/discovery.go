package gitprotocol

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

type Discovery interface {
	ObjectFormat() ObjectFormat
	sealedDiscovery()
}

type LegacyDiscovery struct {
	Advertisement RefList
}

type ProtocolV2Discovery struct {
	Capabilities Capabilities
}

func (discovery LegacyDiscovery) ObjectFormat() ObjectFormat { return discovery.Advertisement.Format }

func (discovery ProtocolV2Discovery) ObjectFormat() ObjectFormat {
	return discovery.Capabilities.ObjectFormat()
}

func (LegacyDiscovery) sealedDiscovery()     {}
func (ProtocolV2Discovery) sealedDiscovery() {}

type Capabilities struct {
	format  ObjectFormat
	entries map[string]OptionalValue[string]
}

func (capabilities Capabilities) ObjectFormat() ObjectFormat { return capabilities.format }

func (capabilities Capabilities) Lookup(key string) (OptionalValue[string], bool) {
	value, present := capabilities.entries[key]
	return value, present
}

func (capabilities Capabilities) Supports(command, feature string) bool {
	value, present := capabilities.entries[command]
	if !present {
		return false
	}
	features, hasFeatures := value.Get()
	if !hasFeatures {
		return false
	}
	for name := range strings.SplitSeq(features, " ") {
		if name == feature {
			return true
		}
	}
	return false
}

func (capabilities Capabilities) writeObjectFormat(writer *packetWriter) error {
	if _, present := capabilities.entries["object-format"]; present {
		return writer.line("object-format=" + capabilities.format.Name())
	}
	return nil
}

func ParseDiscovery(response HTTPResponse) (Discovery, error) {
	body, err := successfulResponseBody(response, advertisementContentType)
	if err != nil {
		return nil, err
	}
	return parseDiscoveryBody(body)
}

func ParseAdvertisement(body []byte) (RefList, error) {
	discovery, err := parseDiscoveryBody(body)
	if err != nil {
		return RefList{}, err
	}
	legacy, ok := discovery.(LegacyDiscovery)
	if !ok {
		return RefList{}, protocolViolation("expected a protocol v0 advertisement")
	}
	return legacy.Advertisement, nil
}

func parseDiscoveryBody(body []byte) (Discovery, error) {
	return parseDiscovery(newPacketReader(body))
}

func parseDiscovery(reader *packetReader) (Discovery, error) {
	first, err := reader.peek()
	if err != nil {
		return nil, err
	}
	if first.kind == packetKindData && bytes.Equal(trimPacketNewline(first.payload), []byte("# service=git-upload-pack")) {
		if _, err := reader.read(); err != nil {
			return nil, err
		}
		separator, err := reader.read()
		if err != nil {
			return nil, err
		}
		if separator.kind != packetKindFlush {
			return nil, protocolViolation("expected flush after service announcement")
		}
	}
	version, err := reader.peek()
	if err != nil {
		return nil, err
	}
	versionLine := trimPacketNewline(version.payload)
	switch {
	case version.kind == packetKindData && bytes.Equal(versionLine, []byte("version 2")):
		if _, err := reader.read(); err != nil {
			return nil, err
		}
		capabilities, err := parseCapabilities(reader)
		if err != nil {
			return nil, err
		}
		return ProtocolV2Discovery{Capabilities: capabilities}, nil
	case version.kind == packetKindData && bytes.Equal(versionLine, []byte("version 1")):
		if _, err := reader.read(); err != nil {
			return nil, err
		}
	}
	advertisement, err := parseLegacyAdvertisement(reader)
	if err != nil {
		return nil, err
	}
	return LegacyDiscovery{Advertisement: advertisement}, nil
}

func parseCapabilities(reader *packetReader) (Capabilities, error) {
	capabilities := Capabilities{format: ObjectFormatSHA1, entries: make(map[string]OptionalValue[string])}
	for {
		line, more, err := reader.line()
		if err != nil {
			return Capabilities{}, err
		}
		if !more {
			break
		}
		if !utf8.Valid(line) {
			return Capabilities{}, protocolViolation("capability is not UTF-8")
		}
		key, rawValue, hasValue := strings.Cut(string(line), "=")
		value := OptionalValue[string]{}
		if hasValue {
			value = SomeValue(rawValue)
		}
		if key == "object-format" {
			// Git uses the first format for the advertised refs and the client's reply.
			if _, seen := capabilities.entries[key]; seen {
				continue
			}
			format, known := objectFormatFromName([]byte(rawValue))
			if !hasValue || !known {
				return Capabilities{}, errorWithCode(ErrorCodeUnsupportedObjectFormat)
			}
			capabilities.format = format
		}
		capabilities.entries[key] = value
	}
	if !reader.isEmpty() {
		return Capabilities{}, protocolViolation("unexpected data after flush")
	}
	return capabilities, nil
}
