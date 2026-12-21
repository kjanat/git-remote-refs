package gitprotocol

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const githubProtocolV2Advertisement = "001e# service=git-upload-pack\n0000000eversion 2\n0013ls-refs=unborn\n0027fetch=shallow wait-for-done filter\n0012server-option\n0017object-format=sha1\n0000"

func TestReadsV2CapabilitiesWithOrWithoutServiceLine(t *testing.T) {
	discovery, err := parseDiscoveryBody([]byte(githubProtocolV2Advertisement))
	if err != nil {
		t.Fatal(err)
	}
	v2, ok := discovery.(ProtocolV2Discovery)
	if !ok {
		t.Fatalf("expected v2, got %#v", discovery)
	}
	capabilities := v2.Capabilities
	if capabilities.ObjectFormat() != ObjectFormatSHA1 {
		t.Fatalf("format = %v", capabilities.ObjectFormat())
	}
	if !capabilities.Supports("fetch", "filter") || !capabilities.Supports("ls-refs", "unborn") {
		t.Fatal("missing advertised features")
	}
	if capabilities.Supports("fetch", "sideband-all") || capabilities.Supports("server-option", "x") {
		t.Fatal("reported unadvertised features")
	}
	if value, present := capabilities.Lookup("server-option"); !present || value.IsPresent() {
		t.Fatalf("server-option = %#v, %t", value, present)
	}
	bare, err := parseDiscoveryBody([]byte(githubProtocolV2Advertisement[34:]))
	if err != nil || !reflect.DeepEqual(bare, discovery) {
		t.Fatalf("bare = %#v, %v", bare, err)
	}
}

func TestReadsV0AndVersion1Advertisements(t *testing.T) {
	record := "003d1111111111111111111111111111111111111111 refs/heads/main\n0000"
	discovery, err := parseDiscoveryBody([]byte(record))
	if err != nil {
		t.Fatal(err)
	}
	legacy, ok := discovery.(LegacyDiscovery)
	if !ok {
		t.Fatalf("expected v0, got %#v", discovery)
	}
	if _, found := legacy.Advertisement.Get("refs/heads/main"); !found {
		t.Fatal("missing refs/heads/main")
	}
	versioned, err := parseDiscoveryBody([]byte("000eversion 1\n" + record))
	if err != nil || !reflect.DeepEqual(versioned, discovery) {
		t.Fatalf("version 1 = %#v, %v", versioned, err)
	}
	saved, err := ParseAdvertisement([]byte(record))
	if err != nil || !reflect.DeepEqual(saved, legacy.Advertisement) {
		t.Fatalf("ParseAdvertisement = %#v, %v", saved, err)
	}
	if _, err := ParseAdvertisement([]byte(githubProtocolV2Advertisement)); err == nil {
		t.Fatal("ParseAdvertisement accepted protocol v2")
	}
}

func repeatedObjectFormats(t *testing.T, version int, first, second string) (Discovery, error) {
	t.Helper()
	var writer packetWriter
	write := func(line string) {
		if err := writer.line(line); err != nil {
			t.Fatal(err)
		}
	}
	if version != 0 {
		write(fmt.Sprintf("version %d", version))
	}
	if version == 2 {
		write("object-format=" + first)
		write("ls-refs")
		write("object-format=" + second)
	} else {
		width := 40
		if first == "sha256" {
			width = 64
		}
		write(fmt.Sprintf("%s HEAD\x00object-format=%s symref=HEAD:refs/heads/main object-format=%s", strings.Repeat("1", width), first, second))
	}
	writer.flush()
	return parseDiscoveryBody(writer.finish())
}

func TestFirstObjectFormatControlsRefWidthAndV2Requests(t *testing.T) {
	remote, err := NewRemote("https://example.com/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		first  ObjectFormat
		second string
	}{
		{ObjectFormatSHA1, "sha256"},
		{ObjectFormatSHA256, "sha1"},
		{ObjectFormatSHA256, "unknown"},
	} {
		for _, version := range []int{0, 1} {
			discovery, err := repeatedObjectFormats(t, version, tc.first.Name(), tc.second)
			if err != nil {
				t.Fatal(err)
			}
			legacy, ok := discovery.(LegacyDiscovery)
			if !ok {
				t.Fatalf("expected a legacy advertisement, got %#v", discovery)
			}
			if legacy.Advertisement.Format != tc.first {
				t.Fatalf("format = %v, want %v", legacy.Advertisement.Format, tc.first)
			}
			head, _ := legacy.Advertisement.Get("HEAD")
			if target, _ := head.SymrefTarget.Get(); target != "refs/heads/main" {
				t.Fatalf("HEAD target = %q", target)
			}
		}
		discovery, err := repeatedObjectFormats(t, 2, tc.first.Name(), tc.second)
		if err != nil {
			t.Fatal(err)
		}
		v2, ok := discovery.(ProtocolV2Discovery)
		if !ok {
			t.Fatalf("expected v2, got %#v", discovery)
		}
		if v2.Capabilities.ObjectFormat() != tc.first {
			t.Fatalf("format = %v", v2.Capabilities.ObjectFormat())
		}
		if value, _ := v2.Capabilities.Lookup("object-format"); value != SomeValue(tc.first.Name()) {
			t.Fatalf("object-format = %#v", value)
		}
		request, err := remote.LsRefsRequest(v2.Capabilities, nil)
		if err != nil {
			t.Fatal(err)
		}
		reader := newPacketReader(request.Body)
		for _, want := range []string{"command=ls-refs", "object-format=" + tc.first.Name()} {
			if line, more, err := reader.line(); err != nil || !more || string(line) != want {
				t.Fatalf("line = %q, %t, %v, want %q", line, more, err, want)
			}
		}
		if next, err := reader.read(); err != nil || next.kind != packetKindDelimiter {
			t.Fatalf("expected delimiter, got %#v, %v", next, err)
		}
	}
}

func TestUnsupportedFirstFormatDoesNotFallBack(t *testing.T) {
	for version := range 3 {
		_, err := repeatedObjectFormats(t, version, "unknown", "sha1")
		requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedObjectFormat})
	}
}

func TestRejectsBadServiceFramingAndFormats(t *testing.T) {
	if _, err := parseDiscoveryBody([]byte("001e# service=git-upload-pack\n000eversion 2\n0000")); err == nil {
		t.Fatal("accepted a service line without flush")
	}
	_, err := parseDiscoveryBody([]byte("000eversion 2\n0016object-format=md5\n0000"))
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedObjectFormat})
	if _, err := parseDiscoveryBody([]byte("000eversion 2\n00000000")); err == nil {
		t.Fatal("accepted data after flush")
	}
	_, err = parseDiscoveryBody([]byte("000eversion 2\n0008\xff\xfe\xfd\xfc0000"))
	requireProtocolError(t, err, protocolViolationValue("capability is not UTF-8"))
}
