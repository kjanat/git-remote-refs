package gitprotocol

import (
	"bytes"
	"strings"
	"testing"
)

func TestReadsSpecialAndDataPackets(t *testing.T) {
	reader := newPacketReader([]byte("0000000100020009done\n0004"))
	for _, want := range []packetKind{packetKindFlush, packetKindDelimiter, packetKindResponseEnd} {
		if got, err := reader.read(); err != nil || got.kind != want {
			t.Fatalf("read = %#v, %v, want kind %d", got, err, want)
		}
	}
	if peeked, err := reader.peek(); err != nil || peeked.kind != packetKindData || string(peeked.payload) != "done\n" {
		t.Fatalf("peek = %#v, %v", peeked, err)
	}
	if line, more, err := reader.line(); err != nil || !more || string(line) != "done" {
		t.Fatalf("line = %q, %t, %v", line, more, err)
	}
	if empty, err := reader.read(); err != nil || empty.kind != packetKindData || len(empty.payload) != 0 {
		t.Fatalf("read = %#v, %v", empty, err)
	}
	if !reader.isEmpty() {
		t.Fatal("reader has leftover input")
	}
}

func TestRejectsMalformedPackets(t *testing.T) {
	for _, input := range []string{"00", "0003", "zzzz", "0008abc", "fff1"} {
		if _, err := newPacketReader([]byte(input)).read(); err == nil {
			t.Errorf("read(%q) succeeded", input)
		}
	}
	if _, _, err := newPacketReader([]byte("0001")).line(); err == nil {
		t.Error("line accepted a delimiter")
	}
}

func TestWritesLinesWithLengthPrefix(t *testing.T) {
	var writer packetWriter
	if err := writer.line("command=ls-refs"); err != nil {
		t.Fatal(err)
	}
	writer.delimiter()
	writer.flush()
	if got := writer.finish(); !bytes.Equal(got, []byte("0014command=ls-refs\n00010000")) {
		t.Fatalf("output = %q", got)
	}
	var long packetWriter
	requireProtocolError(t, long.line(strings.Repeat("x", maximumPacketLength)), Error{Code: ErrorCodeLimitExceeded, Detail: "packet length"})
}
