package gitprotocol

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"testing"
)

func packetLine(data []byte) []byte {
	return append(fmt.Appendf(nil, "%04x", len(data)+4), data...)
}

func packetLines(lines ...string) []byte {
	var body []byte
	for _, line := range lines {
		body = append(body, packetLine([]byte(line))...)
	}
	return append(body, "0000"...)
}

func mustParseObjectID(t *testing.T, text string) ObjectID {
	t.Helper()
	id, ok := ParseObjectID(text)
	if !ok {
		t.Fatalf("ParseObjectID(%q) failed", text)
	}
	return id
}

func zlibCompress(t *testing.T, data []byte) []byte {
	t.Helper()
	var compressed bytes.Buffer
	writer, err := zlib.NewWriterLevel(&compressed, 6)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return compressed.Bytes()
}

func requireProtocolError(t *testing.T, err error, want Error) {
	t.Helper()
	var got *Error
	if !errors.As(err, &got) {
		t.Fatalf("error = %v, want %#v", err, want)
	}
	if *got != want {
		t.Fatalf("error = %#v, want %#v", *got, want)
	}
}

func protocolViolationValue(detail string) Error {
	return Error{Code: ErrorCodeProtocol, Detail: detail}
}

func protocolV2Capabilities(t *testing.T, lines ...string) Capabilities {
	t.Helper()
	body := packetLine([]byte("version 2\n"))
	for _, line := range lines {
		body = append(body, packetLine([]byte(line+"\n"))...)
	}
	body = append(body, "0000"...)
	discovery, err := parseDiscoveryBody(body)
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := discovery.(ProtocolV2Discovery)
	if !ok {
		t.Fatalf("expected capabilities, got %#v", discovery)
	}
	return v2.Capabilities
}
