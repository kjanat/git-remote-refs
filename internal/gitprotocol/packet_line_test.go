package gitprotocol

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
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

func TestStreamedDiscoveryAndListingFraming(t *testing.T) {
	stream := func(body string) *packetReader {
		return &packetReader{src: iotest.OneByteReader(strings.NewReader(body))}
	}
	refs := string(packetLine([]byte(objectA+" refs/heads/main\n"))) + string(packetLine([]byte(objectB+" refs/heads/next\n"))) + "0000"
	for _, body := range []string{refs, githubProtocolV2Advertisement, "000eversion 1\n" + refs} {
		want, err := parseDiscoveryBody([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		got, err := parseDiscovery(stream(body))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("discovery=%v, %v", got, err)
		}
		for _, invalid := range []string{body[:len(body)-1], body + "x"} {
			if _, err := parseDiscovery(stream(invalid)); err == nil {
				t.Fatal("accepted invalid discovery framing")
			}
		}
	}
	prefixes := []string{"refs/heads/main"}
	attrs := string(packetLine([]byte(objectA+" refs/heads/main symref-target:refs/heads/next peeled:"+objectB+"\n"))) +
		string(packetLine([]byte(objectB+" refs/heads/"+strings.Repeat("x", 100)+"\n"))) + "0000"
	got, err := parseRefs(ObjectFormatSHA1, stream(attrs), prefixes)
	if err != nil || len(got.Refs) != 1 || got.Refs[prefixes[0]].ID.String() != objectA {
		t.Fatalf("listing=%v, %v", got, err)
	}
	ref := got.Refs[prefixes[0]]
	symref, ok := ref.SymrefTarget.Get()
	peeled, present := ref.Peeled.Get()
	if !ok || symref != "refs/heads/next" || !present || peeled.String() != objectB {
		t.Fatalf("attributes after buffer reuse: %+v", ref)
	}
	for _, bad := range []string{refs + "x", refs[:len(refs)-1], refs[:len(refs)-4] + "000cbad"} {
		if _, err := parseRefs(ObjectFormatSHA1, stream(bad), prefixes); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
