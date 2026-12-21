package gitprotocol

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestV2ListingReportsPeeledTagsAndSymrefs(t *testing.T) {
	refs := listFixture(t, "sha1")
	if !refs.IsComplete() || refs.Format != ObjectFormatSHA1 || len(refs.Refs) != 11 {
		t.Fatalf("refs = %#v", refs)
	}
	main := fixtureRevision(t, "sha1", "main")
	head, _ := refs.Get("HEAD")
	if head.ID != main || head.SymrefTarget != SomeValue("refs/heads/main") {
		t.Fatalf("HEAD = %#v", head)
	}
	for name, peeled := range map[string]ObjectID{
		"refs/tags/annotated": main,
		"refs/tags/nested":    main,
		"refs/tags/tree-tag":  fixtureRevision(t, "sha1", "main^{tree}"),
	} {
		if ref, _ := refs.Get(name); ref.Peeled != SomeValue(peeled) {
			t.Errorf("%s = %#v", name, ref)
		}
	}
	if annotated, _ := refs.Get("refs/tags/annotated"); annotated.ID != fixtureRevision(t, "sha1", "annotated") {
		t.Fatalf("annotated = %#v", annotated)
	}
	if light, _ := refs.Get("refs/tags/light"); light.Peeled.IsPresent() {
		t.Fatalf("light = %#v", light)
	}
}

func TestV0AdvertisementMatchesV2Listing(t *testing.T) {
	for _, name := range []string{"sha1", "sha256"} {
		discovery, err := discoverFixture(t, name, false)
		if err != nil {
			t.Fatal(err)
		}
		legacy, ok := discovery.(LegacyDiscovery)
		if !ok {
			t.Fatalf("expected protocol v0, got %#v", discovery)
		}
		if listed := listFixture(t, name); !reflect.DeepEqual(legacy.Advertisement, listed) {
			t.Fatalf("%s: v0 = %#v\nv2 = %#v", name, legacy.Advertisement, listed)
		}
	}
}

func TestPrefixesNarrowListingAndCoverage(t *testing.T) {
	refs := listFixture(t, "sha1", "refs/tags/v2", "refs/heads/v2")
	if !slices.Equal(sortedRefNames(refs), []string{"refs/heads/v2", "refs/tags/v2"}) {
		t.Fatalf("refs = %q", sortedRefNames(refs))
	}
	if !refs.Covers("refs/tags/v2.1") || refs.Covers("refs/heads/main") {
		t.Fatal("wrong coverage")
	}
	_, err := fixtureRemote(t, "sha1").LsRefsRequest(fixtureCapabilities(t, "sha1"), []string{"refs/tags/\nx"})
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidPrefix})
}

func TestQuickstartResolvesWithCandidatePrefixes(t *testing.T) {
	remote := fixtureRemote(t, "sha1")
	capabilities := fixtureCapabilities(t, "sha1")
	listCandidates := func(name string) RefList {
		prefixes := Candidates(name)
		request, err := remote.LsRefsRequest(capabilities, prefixes)
		if err != nil {
			t.Fatal(err)
		}
		var sent []string
		for line := range strings.Lines(string(request.Body)) {
			if len(line) > 4 {
				if prefix, ok := strings.CutPrefix(line[4:], "ref-prefix "); ok {
					sent = append(sent, strings.TrimSuffix(prefix, "\n"))
				}
			}
		}
		if !slices.Equal(sent, prefixes) {
			t.Fatalf("sent %q, want %q", sent, prefixes)
		}
		list, err := ParseLsRefs(capabilities, exchangeWithGitHTTPBackend(t, request, true), prefixes)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	refs := listCandidates("v2")
	if branch, _ := refs.Get("refs/heads/v2"); branch.ID != fixtureRevision(t, "sha1", "refs/heads/v2") {
		t.Fatalf("branch = %#v", branch)
	}
	resolution, err := Resolve(refs, "v2")
	match, ok := resolution.(ResolvedRef)
	if err != nil || !ok || match.Name != "refs/tags/v2" || match.Target.ID != fixtureRevision(t, "sha1", "refs/tags/v2") || !slices.Equal(match.Others, []string{"refs/heads/v2"}) {
		t.Fatalf("Resolve = %#v, %v", resolution, err)
	}
	if resolution, err := Resolve(listCandidates("missing"), "missing"); err != nil || resolution != (ResolutionNotFound{}) {
		t.Fatalf("missing = %#v, %v", resolution, err)
	}
}

func TestEmptyRepositoryListsUnbornHead(t *testing.T) {
	refs := listFixture(t, "empty")
	if len(refs.Refs) != 0 || refs.Unborn["HEAD"] != "refs/heads/main" {
		t.Fatalf("refs = %#v", refs)
	}
	discovery, err := discoverFixture(t, "empty", false)
	if err != nil {
		t.Fatal(err)
	}
	if legacy, ok := discovery.(LegacyDiscovery); !ok || len(legacy.Advertisement.Refs) != 0 {
		t.Fatalf("discovery = %#v", discovery)
	}
}

func TestFetchesASingleVerifiedCommit(t *testing.T) {
	main := fixtureRevision(t, "sha1", "main")
	fetched, err := fetchFixture(t, "sha1", main)
	if err != nil {
		t.Fatal(err)
	}
	commit, ok := fetchedObjectByID(t, fetched, main).(*Commit)
	if len(fetched.Objects) != 1 || !ok {
		t.Fatalf("fetched = %#v", fetched)
	}
	if commit.Tree != fixtureRevision(t, "sha1", "main^{tree}") || !slices.Equal(commit.Parents, []ObjectID{fixtureRevision(t, "sha1", "main~1")}) {
		t.Fatalf("commit = %#v", commit)
	}
	if string(commit.Author.Name) != "Ada Lovelace" || string(commit.Committer.Email) != "ada@example.com" || commit.Committer.Time != 1_767_315_845 || commit.Committer.OffsetMinutes != 120 {
		t.Fatalf("commit = %#v", commit)
	}
	if string(commit.Message) != "second\n\nwith a body\n" {
		t.Fatalf("message = %q", commit.Message)
	}
}

func TestFetchesTagsTreesAndBlobs(t *testing.T) {
	main := fixtureRevision(t, "sha1", "main")
	annotated := fixtureRevision(t, "sha1", "annotated")
	fetched, err := fetchFixture(t, "sha1", annotated)
	if err != nil {
		t.Fatal(err)
	}
	tag, ok := fetchedObjectByID(t, fetched, annotated).(*Tag)
	if !ok || tag.Target != main || tag.TargetKind != KindCommit || string(tag.Name) != "annotated" {
		t.Fatalf("tag = %#v", tag)
	}
	if tagger, _ := tag.Tagger.Get(); string(tagger.Name) != "Ada Lovelace" {
		t.Fatalf("tagger = %#v", tagger)
	}
	if _, ok := fetchedObjectByID(t, fetched, main).(*Commit); !ok {
		t.Fatal("pack lacks the tagged commit")
	}

	nested := fixtureRevision(t, "sha1", "nested")
	fetched, err = fetchFixture(t, "sha1", nested)
	if err != nil {
		t.Fatal(err)
	}
	if outer, ok := fetchedObjectByID(t, fetched, nested).(*Tag); !ok || outer.Target != annotated || outer.TargetKind != KindTag {
		t.Fatalf("nested = %#v", outer)
	}

	treeID := fixtureRevision(t, "sha1", "main^{tree}")
	fetched, err = fetchFixture(t, "sha1", treeID)
	if err != nil {
		t.Fatal(err)
	}
	tree, ok := fetchedObjectByID(t, fetched, treeID).(*Tree)
	if !ok {
		t.Fatal("expected tree")
	}
	var names []string
	for _, entry := range tree.Entries {
		names = append(names, string(entry.Name))
	}
	if !slices.Equal(names, []string{"empty", "file", "numbers", "numbers-changed"}) {
		t.Fatalf("names = %q", names)
	}

	file, empty := fixtureRevision(t, "sha1", "main:file"), fixtureRevision(t, "sha1", "main:empty")
	blobs, err := fetchFixture(t, "sha1", empty, file)
	if err != nil {
		t.Fatal(err)
	}
	want := []IdentifiedObject{{ID: empty, Object: &Blob{Data: []byte{}}}, {ID: file, Object: &Blob{Data: []byte("one\n")}}}
	if !reflect.DeepEqual(blobs.Wanted, want) || len(blobs.Objects) != 2 {
		t.Fatalf("blobs = %#v", blobs)
	}
}

func TestFetchesFromSHA256Repositories(t *testing.T) {
	capabilities := fixtureCapabilities(t, "sha256")
	if capabilities.ObjectFormat() != ObjectFormatSHA256 {
		t.Fatalf("format = %v", capabilities.ObjectFormat())
	}
	main := fixtureRevision(t, "sha256", "main")
	fetched, err := fetchFixture(t, "sha256", main)
	if err != nil {
		t.Fatal(err)
	}
	if commit, ok := fetchedObjectByID(t, fetched, main).(*Commit); !ok || commit.Tree != fixtureRevision(t, "sha256", "main^{tree}") {
		t.Fatalf("commit = %#v", commit)
	}
	_, err = fixtureRemote(t, "sha256").FetchRequest(capabilities, []ObjectID{fixtureRevision(t, "sha1", "main")})
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedObjectFormat})
}

func TestServersWithoutFilterSendTheWholeSnapshot(t *testing.T) {
	if fixtureCapabilities(t, "nofilter").Supports("fetch", "filter") {
		t.Fatal("nofilter advertises filter")
	}
	main := fixtureRevision(t, "nofilter", "main")
	fetched, err := fetchFixture(t, "nofilter", main)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := fetchedObjectByID(t, fetched, main).(*Commit); !ok || len(fetched.Objects) != 6 {
		t.Fatalf("fetched = %#v", fetched)
	}
	if blob := fetchedObjectByID(t, fetched, fixtureRevision(t, "nofilter", "main:numbers-changed")); blob.Kind() != KindBlob {
		t.Fatalf("numbers-changed = %#v", blob)
	}
}

func TestUnknownObjectsAndRepositoriesFailWithTypedErrors(t *testing.T) {
	_, err := fetchFixture(t, "sha1", mustParseObjectID(t, "1234567890123456789012345678901234567890"))
	requireProtocolError(t, err, Error{Code: ErrorCodeRemote, Detail: "upload-pack: not our ref 1234567890123456789012345678901234567890"})
	_, err = discoverFixture(t, "missing", true)
	requireProtocolError(t, err, Error{Code: ErrorCodeNotFound, Status: 404})
	if discovery, err := discoverFixture(t, "sha1", false); err != nil {
		t.Fatal(err)
	} else if _, ok := discovery.(LegacyDiscovery); !ok {
		t.Fatalf("expected protocol v0, got %#v", discovery)
	}
}

func TestResolvesNamesInGitOrderAgainstGit(t *testing.T) {
	refs := listFixture(t, "sha1")
	resolution, err := Resolve(refs, "v2")
	match, ok := resolution.(ResolvedRef)
	if err != nil || !ok || match.Name != "refs/tags/v2" || match.Target.ID != fixtureRevision(t, "sha1", "refs/tags/v2") || !slices.Equal(match.Others, []string{"refs/heads/v2"}) {
		t.Fatalf("v2 = %#v, %v", resolution, err)
	}
	resolution, err = Resolve(refs, "heads/x")
	if match, ok := resolution.(ResolvedRef); err != nil || !ok || match.Name != "refs/heads/x" || !slices.Equal(match.Others, []string{"refs/heads/heads/x"}) {
		t.Fatalf("heads/x = %#v, %v", resolution, err)
	}
	resolution, err = Resolve(refs, "refs/heads/heads/x")
	if match, ok := resolution.(ResolvedRef); err != nil || !ok || match.Name != "refs/heads/heads/x" {
		t.Fatalf("refs/heads/heads/x = %#v, %v", resolution, err)
	}
	main := fixtureRevision(t, "sha1", "main")
	if resolution, err := Resolve(refs, main.String()); err != nil || !reflect.DeepEqual(resolution, ResolvedObjectID{ID: main, Refs: []string{}}) {
		t.Fatalf("main = %#v, %v", resolution, err)
	}
	if resolution, err := Resolve(refs, "missing"); err != nil || resolution != (ResolutionNotFound{}) {
		t.Fatalf("missing = %#v, %v", resolution, err)
	}
	if resolution, err := Resolve(listFixture(t, "sha1", "refs/heads/"), "v2"); err != nil {
		t.Fatal(err)
	} else if _, ok := resolution.(ResolutionIncomplete); !ok {
		t.Fatalf("partial = %#v", resolution)
	}
}

func TestKeepsNonUTF8BytesAndCommitEncoding(t *testing.T) {
	main := fixtureRevision(t, "latin1", "main")
	fetched, err := fetchFixture(t, "latin1", main)
	if err != nil {
		t.Fatal(err)
	}
	commit, ok := fetchedObjectByID(t, fetched, main).(*Commit)
	if !ok {
		t.Fatal("expected commit")
	}
	if encoding, _ := commit.Encoding.Get(); string(encoding) != "ISO-8859-1" || string(commit.Message) != "Caf\xe9\n" || string(commit.Author.Name) != "\xc9mile" {
		t.Fatalf("commit = %#v", commit)
	}
	fetched, err = fetchFixture(t, "latin1", commit.Tree)
	if err != nil {
		t.Fatal(err)
	}
	if tree, ok := fetchedObjectByID(t, fetched, commit.Tree).(*Tree); !ok || !bytes.Equal(tree.Entries[0].Name, []byte("caf\xe9")) {
		t.Fatalf("tree = %#v", tree)
	}
}

func TestPacksWithoutTheWantedObjectAreRejected(t *testing.T) {
	capabilities := fixtureCapabilities(t, "sha1")
	main, parent := fixtureRevision(t, "sha1", "main"), fixtureRevision(t, "sha1", "main~1")
	request, err := fixtureRemote(t, "sha1").FetchRequest(capabilities, []ObjectID{parent})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ParseFetch(t.Context(), capabilities, exchangeWithGitHTTPBackend(t, request, true), []ObjectID{main}, DefaultLimits())
	requireProtocolError(t, err, Error{Code: ErrorCodeMissingObject, Detail: main.String()})
}

func TestFetchesEveryObjectOfAFullHistoryPack(t *testing.T) {
	capabilities := fixtureCapabilities(t, "nofilter")
	main := fixtureRevision(t, "nofilter", "main")
	var writer packetWriter
	for _, line := range []string{"command=fetch", "", "ofs-delta", "no-progress", "want " + main.String(), "done"} {
		if line == "" {
			writer.delimiter()
			continue
		}
		if err := writer.line(line); err != nil {
			t.Fatal(err)
		}
	}
	writer.flush()
	request := fixtureRemote(t, "nofilter").post(writer.finish())
	fetched, err := ParseFetch(t.Context(), capabilities, exchangeWithGitHTTPBackend(t, request, true), []ObjectID{main}, DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	for _, revision := range []string{"main~1", "main~1:numbers", "main:numbers-changed"} {
		fetchedObjectByID(t, fetched, fixtureRevision(t, "nofilter", revision))
	}
	if len(fetched.Objects) != 8 {
		t.Fatalf("got %d objects, want two commits, two trees and four blobs", len(fetched.Objects))
	}
}
