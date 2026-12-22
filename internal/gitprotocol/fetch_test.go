package gitprotocol

import (
	"bytes"
	"strings"
	"testing"
)

func TestFetchRequestRequiresShallowAndUsesFilterWhenOffered(t *testing.T) {
	remote, err := NewRemote("https://example.com/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	oid := mustParseObjectID(t, objectA)
	full := protocolV2Capabilities(t, "fetch=shallow filter", "object-format=sha1")
	request, err := remote.FetchRequest(full, []ObjectID{oid})
	if err != nil {
		t.Fatal(err)
	}
	if request.URL != "https://example.com/repo.git/git-upload-pack" || request.Method != HTTPMethodPost {
		t.Fatalf("request = %#v", request)
	}
	want := "0012command=fetch\n0017object-format=sha1\n0001000eofs-delta\n0010no-progress\n000ddeepen 1\n0012filter tree:0\n0032want 1111111111111111111111111111111111111111\n0009done\n0000"
	if string(request.Body) != want {
		t.Fatalf("body = %q", request.Body)
	}
	plain, err := remote.FetchRequest(protocolV2Capabilities(t, "fetch=shallow"), []ObjectID{oid})
	if err != nil || bytes.Contains(plain.Body, []byte("filter")) || bytes.Contains(plain.Body, []byte("object-format")) {
		t.Fatalf("plain = %q, %v", plain.Body, err)
	}
	_, err = remote.FetchRequest(protocolV2Capabilities(t, "fetch=filter"), []ObjectID{oid})
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedFeature, Detail: "shallow fetch"})
	_, err = remote.FetchRequest(protocolV2Capabilities(t, "ls-refs"), []ObjectID{oid})
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedFeature, Detail: "fetch"})
	_, err = remote.FetchRequest(full, nil)
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidObjectID})
	_, err = remote.FetchRequest(full, []ObjectID{mustParseObjectID(t, strings.Repeat("a", 64))})
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedObjectFormat})
	_, err = remote.LsRefsRequest(protocolV2Capabilities(t, "fetch=shallow"), nil)
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedFeature, Detail: "ls-refs"})
	listing, err := remote.LsRefsRequest(protocolV2Capabilities(t, "ls-refs"), []string{"refs/tags/"})
	if err != nil || string(listing.Body) != "0014command=ls-refs\n00010009peel\n000csymrefs\n001aref-prefix refs/tags/\n0000" {
		t.Fatalf("listing = %q, %v", listing.Body, err)
	}
	unborn, err := remote.LsRefsRequest(protocolV2Capabilities(t, "ls-refs=unborn"), nil)
	if err != nil || !bytes.Contains(unborn.Body, []byte("unborn\n")) {
		t.Fatalf("unborn listing = %q, %v", unborn.Body, err)
	}
	_, err = remote.LsRefsRequest(protocolV2Capabilities(t, "ls-refs"), []string{"a b"})
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidPrefix})
}

func TestDemultiplexesSidebandAfterOtherSections(t *testing.T) {
	body := packetLine([]byte("shallow-info\n"))
	body = append(body, packetLine([]byte("shallow "+objectA+"\n"))...)
	body = append(body, "0001"...)
	body = append(body, packetLine([]byte("packfile\n"))...)
	body = append(body, packetLine([]byte("\x01PA"))...)
	body = append(body, packetLine([]byte("\x02progress\n"))...)
	body = append(body, packetLine([]byte("\x01CK"))...)
	body = append(body, "0000"...)
	if pack, err := extractPackfile(body); err != nil || string(pack) != "PACK" {
		t.Fatalf("pack = %q, %v", pack, err)
	}
	pack, err := extractPackInto(body, body[:0])
	if err != nil || string(pack) != "PACK" || &pack[0] != &body[0] {
		t.Fatalf("in-place pack = %q, %v", pack, err)
	}
}

func TestSurfacesServerErrors(t *testing.T) {
	_, err := extractPackfile(packetLine([]byte("ERR upload-pack: not our ref 1111\n")))
	requireProtocolError(t, err, Error{Code: ErrorCodeRemote, Detail: "upload-pack: not our ref 1111"})
	fatal := append(packetLine([]byte("packfile\n")), packetLine([]byte("\x03fatal: oops\n"))...)
	_, err = extractPackfile(fatal)
	requireProtocolError(t, err, Error{Code: ErrorCodeRemote, Detail: "fatal: oops"})
	latin1 := append(packetLine([]byte("packfile\n")), packetLine([]byte("\x03caf\xe9\n"))...)
	_, err = extractPackfile(latin1)
	requireProtocolError(t, err, Error{Code: ErrorCodeRemote, Detail: "caf�"})
	for _, body := range [][]byte{
		[]byte("0000"),
		append(packetLine([]byte("packfile\n")), packetLine([]byte("\x09x"))...),
		append(packetLine([]byte("packfile\n")), "00000000"...),
		append(packetLine([]byte("packfile\n")), "0004"...),
		append(packetLine([]byte("packfile\n")), "0001"...),
		append(packetLine([]byte("acknowledgments\n")), "0000"...),
		[]byte("0001"),
	} {
		if _, err := extractPackfile(body); err == nil {
			t.Errorf("extractPackfile(%q) succeeded", body)
		}
	}
	_, err = extractPackfile(nil)
	requireProtocolError(t, err, protocolViolationValue("truncated packet header"))
}

func TestParseFetchReportsMissingWantsAndChecksFormatFirst(t *testing.T) {
	capabilities := protocolV2Capabilities(t, "fetch=shallow")
	blob := []byte("one\n")
	pack := sha1PackFromEntries(fullPackEntry(t, 3, blob))
	body := append(packetLine([]byte("packfile\n")), packetLine(append([]byte{1}, pack...))...)
	body = append(body, "0000"...)
	response := HTTPResponse{Status: 200, ContentType: SomeValue(resultContentType), Body: body}
	blobID := ComputeObjectID(ObjectFormatSHA1, KindBlob, blob)
	fetched, err := ParseFetch(t.Context(), capabilities, response, []ObjectID{blobID, blobID}, DefaultLimits())
	if err != nil || len(fetched.Wanted) != 2 || len(fetched.Objects) != 1 || fetched.Wanted[0].ID != blobID {
		t.Fatalf("fetched = %#v, %v", fetched, err)
	}
	missing := mustParseObjectID(t, objectA)
	_, err = ParseFetch(t.Context(), capabilities, response, []ObjectID{blobID, missing}, DefaultLimits())
	requireProtocolError(t, err, Error{Code: ErrorCodeMissingObject, Detail: objectA})
	_, err = ParseFetch(t.Context(), capabilities, HTTPResponse{Status: 200, ContentType: SomeValue(resultContentType), Body: []byte("garbage")}, []ObjectID{mustParseObjectID(t, strings.Repeat("a", 64))}, DefaultLimits())
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedObjectFormat})
	invalidCommit := sha1PackFromEntries(fullPackEntry(t, 1, []byte("not a commit")))
	body = append(packetLine([]byte("packfile\n")), packetLine(append([]byte{1}, invalidCommit...))...)
	_, err = ParseFetch(t.Context(), capabilities, HTTPResponse{Status: 200, ContentType: SomeValue(resultContentType), Body: append(body, "0000"...)}, []ObjectID{blobID}, DefaultLimits())
	requireProtocolError(t, err, protocolViolationValue("commit without tree"))
}
