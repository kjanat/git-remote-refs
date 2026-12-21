package gitprotocol

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func newFixtureSession(t *testing.T, name string) *RemoteSession {
	t.Helper()
	session, err := NewRemoteSession(fixtureURL(name))
	if err != nil {
		t.Fatal(err)
	}
	return session
}

func discoverFixtureSession(t *testing.T, name string, protocolV2 bool) *RemoteSession {
	t.Helper()
	session := newFixtureSession(t, name)
	if err := session.AcceptDiscovery(exchangeWithGitHTTPBackend(t, session.DiscoveryRequest(), protocolV2)); err != nil {
		t.Fatal(err)
	}
	return session
}

func listSession(t *testing.T, session *RemoteSession, protocolV2 bool, prefixes ...string) RefList {
	t.Helper()
	request, err := session.ListRequest(prefixes)
	if err != nil {
		t.Fatal(err)
	}
	if pending, send := request.Get(); send {
		if err := session.AcceptList(exchangeWithGitHTTPBackend(t, pending, protocolV2)); err != nil {
			t.Fatal(err)
		}
	}
	list, err := session.Refs()
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func pendingListRequest(t *testing.T, session *RemoteSession, prefixes ...string) HTTPRequest {
	t.Helper()
	request, err := session.ListRequest(prefixes)
	if err != nil {
		t.Fatal(err)
	}
	pending, send := request.Get()
	if !send {
		t.Fatal("expected a protocol v2 listing request")
	}
	return pending
}

func requireErrorCode(t *testing.T, err error, code ErrorCode) {
	t.Helper()
	var got *Error
	if !errors.As(err, &got) || got.Code != code {
		t.Fatalf("error = %#v, want code %s", err, code)
	}
}

func packfileResponse(pack []byte) HTTPResponse {
	body := append(packetLine([]byte("packfile\n")), packetLine(append([]byte{1}, pack...))...)
	return HTTPResponse{Status: 200, ContentType: SomeValue(resultContentType), Body: append(body, "0000"...)}
}

func TestRequestsCarryMethodHeadersAndBody(t *testing.T) {
	session := newFixtureSession(t, "sha1")
	want := HTTPRequest{
		Method: HTTPMethodGet,
		URL:    "http://fixtures/sha1.git/info/refs?service=git-upload-pack",
		Headers: []HTTPHeader{
			{Name: "Accept", Value: "application/x-git-upload-pack-advertisement"},
			{Name: "Git-Protocol", Value: "version=2"},
		},
	}
	if got := session.DiscoveryRequest(); !reflect.DeepEqual(got, want) {
		t.Fatalf("discovery = %#v", got)
	}
	request := pendingListRequest(t, discoverFixtureSession(t, "sha1", true), "refs/tags/")
	if request.Method != HTTPMethodPost || request.URL != "http://fixtures/sha1.git/git-upload-pack" || request.Headers[0] != (HTTPHeader{Name: "Content-Type", Value: "application/x-git-upload-pack-request"}) {
		t.Fatalf("listing = %#v", request)
	}
	if !bytes.Contains(request.Body, []byte("ref-prefix refs/tags/\n")) {
		t.Fatalf("body = %q", request.Body)
	}
}

func TestListsRefsOverProtocolV2(t *testing.T) {
	session := discoverFixtureSession(t, "sha1", true)
	refs := listSession(t, session, true)
	if refs.Format != ObjectFormatSHA1 || !refs.IsComplete() || len(refs.Refs) != 11 {
		t.Fatalf("refs = %#v", refs)
	}
	request := pendingListRequest(t, session, "refs/tags/v")
	if advertisement, err := session.Advertisement(); err != nil || advertisement.IsPresent() {
		t.Fatalf("advertisement = %#v, %v", advertisement, err)
	}
	if err := session.AcceptList(exchangeWithGitHTTPBackend(t, request, true)); err != nil {
		t.Fatal(err)
	}
	tags, err := session.Refs()
	if prefixes, _ := tags.Prefixes.Get(); err != nil || !slices.Equal(sortedRefNames(tags), []string{"refs/tags/v2"}) || !slices.Equal(prefixes, []string{"refs/tags/v"}) {
		t.Fatalf("tags = %#v, %v", tags, err)
	}
	unborn := listSession(t, discoverFixtureSession(t, "empty", true), true)
	if len(unborn.Refs) != 0 || !reflect.DeepEqual(unborn.Unborn, map[string]string{"HEAD": "refs/heads/main"}) {
		t.Fatalf("unborn = %#v", unborn)
	}
}

func TestSerializesListingsAcrossDiscoveryAttempts(t *testing.T) {
	for _, tc := range []struct{ first, next string }{{"refs/tags/", "refs/heads/"}, {"refs/heads/", "refs/tags/"}} {
		session := discoverFixtureSession(t, "sha1", true)
		request := pendingListRequest(t, session, tc.first)
		_, err := session.ListRequest([]string{tc.next})
		requireProtocolError(t, err, protocolViolationValue("a ref listing reply is still outstanding"))
		if err := session.AcceptList(exchangeWithGitHTTPBackend(t, request, true)); err != nil {
			t.Fatal(err)
		}
		if refs, _ := session.Refs(); !reflect.DeepEqual(refs.Prefixes, SomeValue([]string{tc.first})) {
			t.Fatalf("prefixes = %#v", refs.Prefixes)
		}
		request = pendingListRequest(t, session, tc.first)
		if err := session.AcceptDiscovery(exchangeWithGitHTTPBackend(t, session.DiscoveryRequest(), true)); err != nil {
			t.Fatal(err)
		}
		_, err = session.ListRequest([]string{tc.next})
		requireErrorCode(t, err, ErrorCodeProtocol)
		requireProtocolError(t, session.AcceptList(exchangeWithGitHTTPBackend(t, request, true)), protocolViolationValue("ref listing predates rediscovery"))
		if _, err := session.Refs(); err == nil {
			t.Fatal("stale listing produced refs")
		}
		if refs := listSession(t, session, true, tc.next); !reflect.DeepEqual(refs.Prefixes, SomeValue([]string{tc.next})) {
			t.Fatalf("prefixes = %#v", refs.Prefixes)
		}
	}
}

func TestFailedDiscoveryInvalidatesTheSession(t *testing.T) {
	for _, status := range []uint16{503, 200} {
		for _, pending := range []bool{false, true} {
			session := discoverFixtureSession(t, "sha1", true)
			listSession(t, session, true)
			var stale OptionalValue[HTTPRequest]
			if pending {
				stale = SomeValue(pendingListRequest(t, session))
			}
			discovery := session.DiscoveryRequest()
			failed := exchangeWithGitHTTPBackend(t, discovery, true)
			failed.Status = status
			if status == 200 {
				failed.Body = []byte{0}
			}
			if err := session.AcceptDiscovery(failed); err == nil {
				t.Fatal("accepted a failed discovery")
			}
			if _, err := session.Refs(); err == nil {
				t.Fatal("Refs after failed discovery")
			}
			if _, err := session.Resolve("main"); err == nil {
				t.Fatal("Resolve after failed discovery")
			}
			if _, err := session.Advertisement(); err == nil {
				t.Fatal("Advertisement after failed discovery")
			}
			if _, err := session.ObjectFormat(); err == nil {
				t.Fatal("ObjectFormat after failed discovery")
			}
			if _, err := session.ListRequest(nil); err == nil {
				t.Fatal("ListRequest after failed discovery")
			}
			_, err := session.FetchRequest([]string{strings.Repeat("1", 40)})
			requireErrorCode(t, err, ErrorCodeProtocol)
			if request, present := stale.Get(); present {
				if err := session.AcceptList(exchangeWithGitHTTPBackend(t, request, true)); err == nil {
					t.Fatal("accepted a stale listing")
				}
			}
			for _, protocolV2 := range []bool{false, true} {
				if err := session.AcceptDiscovery(exchangeWithGitHTTPBackend(t, discovery, protocolV2)); err != nil {
					t.Fatal(err)
				}
				if _, found := listSession(t, session, protocolV2).Get("refs/heads/main"); !found {
					t.Fatal("rediscovered listing lacks refs/heads/main")
				}
			}
		}
	}
}

func TestInvalidatesListingsOnNewRequestsAndRediscovery(t *testing.T) {
	session := discoverFixtureSession(t, "sha1", true)
	if _, found := listSession(t, session, true, "refs/tags/").Get("refs/tags/annotated"); !found {
		t.Fatal("missing refs/tags/annotated")
	}
	requireUnavailable := func() {
		t.Helper()
		_, err := session.Refs()
		requireErrorCode(t, err, ErrorCodeProtocol)
		_, err = session.Resolve("refs/tags/annotated")
		requireErrorCode(t, err, ErrorCodeProtocol)
	}
	branches := []string{"refs/heads/"}
	request := pendingListRequest(t, session, branches...)
	requireUnavailable()
	malformed := exchangeWithGitHTTPBackend(t, request, true)
	malformed.Body = malformed.Body[:len(malformed.Body)-1]
	requireErrorCode(t, session.AcceptList(malformed), ErrorCodeProtocol)
	requireUnavailable()

	request = pendingListRequest(t, session, branches...)
	if format, err := session.ObjectFormat(); err != nil || format != ObjectFormatSHA1 {
		t.Fatalf("format = %v, %v", format, err)
	}
	if err := session.AcceptList(exchangeWithGitHTTPBackend(t, request, true)); err != nil {
		t.Fatal(err)
	}
	heads, err := session.Refs()
	if err != nil || !reflect.DeepEqual(heads.Prefixes, SomeValue(branches)) {
		t.Fatalf("heads = %#v, %v", heads, err)
	}
	if _, found := heads.Get("refs/heads/main"); !found {
		t.Fatal("missing refs/heads/main")
	}
	if _, found := heads.Get("refs/tags/annotated"); found {
		t.Fatal("branch listing contains a tag")
	}

	discovery := session.DiscoveryRequest()
	if err := session.AcceptDiscovery(exchangeWithGitHTTPBackend(t, discovery, true)); err != nil {
		t.Fatal(err)
	}
	requireUnavailable()
	stale := pendingListRequest(t, session, branches...)
	if err := session.AcceptDiscovery(exchangeWithGitHTTPBackend(t, discovery, true)); err != nil {
		t.Fatal(err)
	}
	requireErrorCode(t, session.AcceptList(exchangeWithGitHTTPBackend(t, stale, true)), ErrorCodeProtocol)
	requireUnavailable()
	if all := listSession(t, session, true); !all.IsComplete() {
		t.Fatalf("all = %#v", all.Prefixes)
	}
	if resolution, err := session.Resolve("main"); err != nil {
		t.Fatal(err)
	} else if _, ok := resolution.(ResolvedRef); !ok {
		t.Fatalf("Resolve = %#v", resolution)
	}

	if err := session.AcceptDiscovery(exchangeWithGitHTTPBackend(t, discovery, false)); err != nil {
		t.Fatal(err)
	}
	requireUnavailable()
	if request, err := session.ListRequest(branches); err != nil || request.IsPresent() {
		t.Fatalf("legacy ListRequest = %#v, %v", request, err)
	}
	if legacy, err := session.Refs(); err != nil || !reflect.DeepEqual(legacy, heads) {
		t.Fatalf("legacy = %#v, %v", legacy, err)
	}
}

func TestProtocolV0ListingMatchesV2(t *testing.T) {
	legacy := discoverFixtureSession(t, "sha1", false)
	if request, err := legacy.ListRequest(nil); err != nil || request.IsPresent() {
		t.Fatalf("ListRequest = %#v, %v", request, err)
	}
	current := discoverFixtureSession(t, "sha1", true)
	all := listSession(t, current, true)
	if listed := listSession(t, legacy, false); !reflect.DeepEqual(listed, all) {
		t.Fatalf("v0 = %#v\nv2 = %#v", listed, all)
	}
	heads := listSession(t, legacy, false, "refs/heads/")
	if advertisement, err := legacy.Advertisement(); err != nil || !reflect.DeepEqual(advertisement, SomeValue(all)) {
		t.Fatalf("advertisement = %#v, %v", advertisement, err)
	}
	if refs, err := legacy.Refs(); err != nil || !reflect.DeepEqual(refs, heads) {
		t.Fatalf("refs = %#v, %v", refs, err)
	}
	if names := sortedRefNames(heads); !slices.Equal(names, []string{"refs/heads/heads/x", "refs/heads/main", "refs/heads/v2", "refs/heads/x"}) {
		t.Fatalf("names = %q", names)
	}
	for _, session := range []*RemoteSession{legacy, current} {
		_, err := session.ListRequest([]string{"a b"})
		requireProtocolError(t, err, Error{Code: ErrorCodeInvalidPrefix})
	}
	if refs, err := legacy.Refs(); err != nil || !reflect.DeepEqual(refs, heads) {
		t.Fatalf("failed restriction replaced refs: %#v, %v", refs, err)
	}
}

func TestRemoteSessionResolvesNamesInGitOrder(t *testing.T) {
	session := discoverFixtureSession(t, "sha1", true)
	listSession(t, session, true)
	resolution, err := session.Resolve("v2")
	want := ResolvedRef{Name: "refs/tags/v2", Target: Ref{ID: fixtureRevision(t, "sha1", "refs/tags/v2")}, Others: []string{"refs/heads/v2"}}
	if err != nil || !reflect.DeepEqual(resolution, want) {
		t.Fatalf("v2 = %#v, %v", resolution, err)
	}
	main := fixtureRevision(t, "sha1", "main")
	if resolution, err := session.Resolve(main.String()); err != nil || !reflect.DeepEqual(resolution, ResolvedObjectID{ID: main, Refs: []string{}}) {
		t.Fatalf("main = %#v, %v", resolution, err)
	}
	if resolution, err := session.Resolve("missing"); err != nil || resolution != (ResolutionNotFound{}) {
		t.Fatalf("missing = %#v, %v", resolution, err)
	}
	_, err = session.Resolve("v2^{}")
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidRefName})
	listSession(t, session, true, "refs/heads/")
	resolution, err = session.Resolve("v2")
	if incomplete, ok := resolution.(ResolutionIncomplete); err != nil || !ok || !slices.Contains(incomplete.Missing, "refs/tags/v2") {
		t.Fatalf("partial = %#v, %v", resolution, err)
	}
}

func fetchWithSession(t *testing.T, name string, oids ...string) (Fetched, error) {
	t.Helper()
	session := discoverFixtureSession(t, name, true)
	request, err := session.FetchRequest(oids)
	if err != nil {
		return Fetched{}, err
	}
	return session.AcceptFetch(t.Context(), exchangeWithGitHTTPBackend(t, request, true), oids)
}

func TestRemoteSessionFetchesUppercaseIDs(t *testing.T) {
	main := fixtureRevision(t, "sha1", "main")
	fetched, err := fetchWithSession(t, "sha1", strings.ToUpper(main.String()))
	if err != nil || len(fetched.Wanted) != 1 || fetched.Wanted[0].ID != main || len(fetched.Objects) != 1 {
		t.Fatalf("fetched = %#v, %v", fetched, err)
	}
}

func TestNegotiatedFormatDoesNotRequireListing(t *testing.T) {
	for _, tc := range []struct {
		name string
		want ObjectFormat
	}{{"sha1", ObjectFormatSHA1}, {"sha256", ObjectFormatSHA256}} {
		for _, protocolV2 := range []bool{false, true} {
			session := discoverFixtureSession(t, tc.name, protocolV2)
			if format, err := session.ObjectFormat(); err != nil || format != tc.want {
				t.Fatalf("format = %v, %v", format, err)
			}
			if list := listSession(t, session, protocolV2); list.Format != tc.want {
				t.Fatalf("list format = %v", list.Format)
			}
			if format, err := session.ObjectFormat(); err != nil || format != tc.want {
				t.Fatalf("format after listing = %v, %v", format, err)
			}
		}
	}
}

func TestFormatTracksAcceptedDiscoveryOnTheSameRemote(t *testing.T) {
	session := discoverFixtureSession(t, "sha1", true)
	session.DiscoveryRequest()
	if format, err := session.ObjectFormat(); err != nil || format != ObjectFormatSHA1 {
		t.Fatalf("format = %v, %v", format, err)
	}
	requireProtocolError(t, session.AcceptDiscovery(HTTPResponse{}), Error{Code: ErrorCodeHTTP})
	_, err := session.ObjectFormat()
	requireErrorCode(t, err, ErrorCodeProtocol)

	retry := session.DiscoveryRequest()
	retry.URL = strings.Replace(retry.URL, "sha1.git", "sha256.git", 1)
	if err := session.AcceptDiscovery(exchangeWithGitHTTPBackend(t, retry, true)); err != nil {
		t.Fatal(err)
	}
	if format, err := session.ObjectFormat(); err != nil || format != ObjectFormatSHA256 {
		t.Fatalf("format = %v, %v", format, err)
	}
	prefixes := []string{"refs/heads/main"}
	request := pendingListRequest(t, session, prefixes...)
	if !bytes.Contains(request.Body, []byte("object-format=sha256\n")) || bytes.Contains(request.Body, []byte("object-format=sha1\n")) || !bytes.Contains(request.Body, []byte("ref-prefix refs/heads/main\n")) {
		t.Fatalf("body = %q", request.Body)
	}
	request.URL = strings.Replace(request.URL, "sha1.git", "sha256.git", 1)
	reply := exchangeWithGitHTTPBackend(t, request, true)
	body, found := bytes.CutSuffix(reply.Body, []byte("0000"))
	if !found {
		t.Fatalf("listing does not end with a flush: %q", reply.Body)
	}
	body = append(body, packetLine([]byte(fixtureRevision(t, "sha256", "light").String()+" refs/tags/light\n"))...)
	reply.Body = append(body, "0000"...)
	if err := session.AcceptList(reply); err != nil {
		t.Fatal(err)
	}
	list, err := session.Refs()
	if err != nil || list.Format != ObjectFormatSHA256 || !reflect.DeepEqual(list.Prefixes, SomeValue(prefixes)) || !slices.Equal(sortedRefNames(list), prefixes) {
		t.Fatalf("list = %#v, %v", list, err)
	}
	if main, _ := list.Get("refs/heads/main"); main.ID != fixtureRevision(t, "sha256", "main") {
		t.Fatalf("main = %#v", main)
	}
	if err := session.AcceptDiscovery(exchangeWithGitHTTPBackend(t, session.DiscoveryRequest(), true)); err != nil {
		t.Fatal(err)
	}
	if format, err := session.ObjectFormat(); err != nil || format != ObjectFormatSHA1 {
		t.Fatalf("format = %v, %v", format, err)
	}
}

func TestRejectsAFetchFromAnOldFormatBeforeDecodingThePack(t *testing.T) {
	session := discoverFixtureSession(t, "sha1", true)
	wants := []string{fixtureRevision(t, "sha1", "main").String()}
	request, err := session.FetchRequest(wants)
	if err != nil {
		t.Fatal(err)
	}
	reply := exchangeWithGitHTTPBackend(t, request, true)
	discovery := session.DiscoveryRequest()
	discovery.URL = strings.Replace(discovery.URL, "sha1.git", "sha256.git", 1)
	if err := session.AcceptDiscovery(exchangeWithGitHTTPBackend(t, discovery, true)); err != nil {
		t.Fatal(err)
	}
	_, err = session.AcceptFetch(t.Context(), reply, wants)
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedObjectFormat})
}

func TestRefusesWorkBeforeDiscovery(t *testing.T) {
	session := newFixtureSession(t, "sha1")
	oid := []string{strings.Repeat("1", 40)}
	reply := packfileResponse(nil)
	notReady := protocolViolationValue("discovery has not completed")
	_, err := session.Advertisement()
	requireProtocolError(t, err, notReady)
	_, err = session.ObjectFormat()
	requireProtocolError(t, err, notReady)
	_, err = session.Refs()
	requireProtocolError(t, err, notReady)
	_, err = session.Resolve("main")
	requireProtocolError(t, err, notReady)
	_, err = session.ListRequest(nil)
	requireProtocolError(t, err, notReady)
	requireProtocolError(t, session.AcceptList(reply), notReady)
	_, err = session.FetchRequest(oid)
	requireProtocolError(t, err, notReady)
	_, err = session.AcceptFetch(t.Context(), reply, oid)
	requireProtocolError(t, err, notReady)
	_, err = session.FetchRequest(nil)
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidObjectID})
	_, err = session.AcceptFetch(t.Context(), reply, nil)
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidObjectID})
	_, err = session.FetchRequest([]string{"abc"})
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidObjectID})
}

func TestReportsEveryErrorKind(t *testing.T) {
	_, err := NewRemoteSession("ssh://example.com/repo")
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidURL})
	missing := newFixtureSession(t, "missing")
	requireProtocolError(t, missing.AcceptDiscovery(exchangeWithGitHTTPBackend(t, missing.DiscoveryRequest(), true)), Error{Code: ErrorCodeNotFound, Status: 404})
	requireProtocolError(t, missing.AcceptDiscovery(HTTPResponse{Status: 401}), Error{Code: ErrorCodeAuthRequired, Status: 401})
	requireProtocolError(t, missing.AcceptDiscovery(HTTPResponse{Status: 500}), Error{Code: ErrorCodeHTTP, Status: 500})
	html := HTTPResponse{Status: 200, ContentType: SomeValue("text/html"), Body: []byte("<html>")}
	requireProtocolError(t, missing.AcceptDiscovery(html), Error{Code: ErrorCodeNotSmartHTTP})

	_, err = fetchWithSession(t, "sha1", strings.Repeat("1", 40))
	requireErrorCode(t, err, ErrorCodeRemote)
	_, err = fetchWithSession(t, "sha256", fixtureRevision(t, "sha1", "main").String())
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedObjectFormat})
	_, err = discoverFixtureSession(t, "sha1", false).FetchRequest([]string{fixtureRevision(t, "sha1", "main").String()})
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedFeature, Detail: "Git protocol v2"})

	session := discoverFixtureSession(t, "sha1", true)
	main := []string{fixtureRevision(t, "sha1", "main").String()}
	empty := append([]byte("PACK\x00\x00\x00\x02\x00\x00\x00\x00"), make([]byte, 20)...)
	_, err = session.AcceptFetch(t.Context(), packfileResponse(empty), main)
	requireProtocolError(t, err, Error{Code: ErrorCodeChecksumMismatch})
	huge := append([]byte("PACK\x00\x00\x00\x02\x00\x03\x0d\x40"), make([]byte, 20)...)
	_, err = session.AcceptFetch(t.Context(), packfileResponse(huge), main)
	requireProtocolError(t, err, Error{Code: ErrorCodeLimitExceeded, Detail: "object count"})
	request, err := session.FetchRequest([]string{fixtureRevision(t, "sha1", "main~1").String()})
	if err != nil {
		t.Fatal(err)
	}
	_, err = session.AcceptFetch(t.Context(), exchangeWithGitHTTPBackend(t, request, true), main)
	requireProtocolError(t, err, Error{Code: ErrorCodeMissingObject, Detail: main[0]})
}

func TestSavedAdvertisementsParseWithoutARemote(t *testing.T) {
	session := newFixtureSession(t, "sha1")
	list, err := ParseAdvertisement(exchangeWithGitHTTPBackend(t, session.DiscoveryRequest(), false).Body)
	if err != nil {
		t.Fatal(err)
	}
	if main, _ := list.Get("refs/heads/main"); main.ID != fixtureRevision(t, "sha1", "main") {
		t.Fatalf("main = %#v", main)
	}
	_, err = ParseAdvertisement(exchangeWithGitHTTPBackend(t, session.DiscoveryRequest(), true).Body)
	requireProtocolError(t, err, protocolViolationValue("expected a protocol v0 advertisement"))
}
