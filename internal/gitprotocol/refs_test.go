package gitprotocol

import (
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	objectA = "1111111111111111111111111111111111111111"
	objectB = "2222222222222222222222222222222222222222"
)

func legacyAdvertisement(lines ...string) (RefList, error) {
	var input []byte
	for _, line := range lines {
		input = append(input, packetLine([]byte(line))...)
	}
	input = append(input, "0000"...)
	return parseLegacyAdvertisement(newPacketReader(input))
}

func lsRefsResponse(t *testing.T, body []byte, prefixes []string) (RefList, error) {
	t.Helper()
	return ParseLsRefs(protocolV2Capabilities(t), HTTPResponse{Status: 200, ContentType: SomeValue(resultContentType), Body: body}, prefixes)
}

func sortedRefNames(list RefList) []string { return slices.Sorted(maps.Keys(list.Refs)) }

func TestV0AttachesPeeledEntriesAndSymrefs(t *testing.T) {
	list, err := legacyAdvertisement(
		objectA+" HEAD\x00symref=HEAD:refs/heads/main agent=git/x\n",
		objectA+" refs/heads/main\n",
		objectB+" refs/tags/v1\n",
		objectA+" refs/tags/v1^{}\n",
	)
	if err != nil {
		t.Fatal(err)
	}
	head, _ := list.Get("HEAD")
	if target, _ := head.SymrefTarget.Get(); target != "refs/heads/main" {
		t.Fatalf("HEAD = %#v", head)
	}
	tag, _ := list.Get("refs/tags/v1")
	if tag.Peeled != SomeValue(mustParseObjectID(t, objectA)) {
		t.Fatalf("tag = %#v", tag)
	}
	if len(list.Refs) != 3 || !list.IsComplete() {
		t.Fatalf("list = %#v", list)
	}
}

func TestV0EmptyRepositoryReportsUnbornHead(t *testing.T) {
	list, err := legacyAdvertisement(strings.Repeat("0", 40) + " capabilities^{}\x00symref=HEAD:refs/heads/main object-format=sha1\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Refs) != 0 || list.Unborn["HEAD"] != "refs/heads/main" {
		t.Fatalf("list = %#v", list)
	}
}

func TestV0ReadsSHA256IDsAfterObjectFormat(t *testing.T) {
	oid := strings.Repeat("ab", 32)
	list, err := legacyAdvertisement(oid + " refs/heads/main\x00object-format=sha256\n")
	if err != nil {
		t.Fatal(err)
	}
	main, _ := list.Get("refs/heads/main")
	if list.Format != ObjectFormatSHA256 || main.ID.String() != oid {
		t.Fatalf("list = %#v", list)
	}
}

func TestRejectAmbiguousAdvertisementsBeforeCollectingRefs(t *testing.T) {
	tag := objectA + " refs/tags/v1"
	peeled := objectB + " refs/tags/v1^{}"
	_, err := legacyAdvertisement()
	requireProtocolError(t, err, protocolViolationValue("empty ref advertisement"))
	_, err = legacyAdvertisement(tag, tag)
	requireProtocolError(t, err, protocolViolationValue("duplicate ref name"))
	if _, err := legacyAdvertisement(tag, peeled, peeled); err == nil {
		t.Fatal("accepted a duplicate peeled entry")
	}

	parse := func(lines ...string) (RefList, error) { return lsRefsResponse(t, packetLines(lines...), nil) }
	if list, err := parse(); err != nil || len(list.Refs) != 0 {
		t.Fatalf("empty listing = %#v, %v", list, err)
	}
	_, err = parse(tag, objectB+" refs/tags/v1")
	requireProtocolError(t, err, protocolViolationValue("duplicate ref name"))
	unborn := "unborn HEAD symref-target:refs/heads/main"
	head := objectA + " HEAD"
	legacy := head + "\x00symref=HEAD:refs/heads/main symref=HEAD:"
	conflict := protocolViolationValue("conflicting symref targets")
	_, err = legacyAdvertisement(legacy + "refs/heads/other")
	requireProtocolError(t, err, conflict)
	if _, err := legacyAdvertisement(legacy + "refs/heads/main"); err != nil {
		t.Fatal(err)
	}
	for _, oid := range []string{objectA, "unborn"} {
		record := oid + " HEAD symref-target:refs/heads/main symref-target:"
		_, err := parse(record + "refs/heads/other")
		requireProtocolError(t, err, conflict)
		if _, err := parse(record + "refs/heads/main"); err != nil {
			t.Fatal(err)
		}
	}
	for _, lines := range [][]string{{unborn, head}, {head, unborn}, {unborn, unborn}, {tag + " peeled:" + objectB + " peeled:" + objectA}} {
		if _, err := parse(lines...); err == nil {
			t.Errorf("accepted %q", lines)
		}
	}
}

func TestV2FiltersRefsAndUnbornEntriesByRequestedPrefixes(t *testing.T) {
	body := packetLines(objectA+" refs/heads/main", objectB+" refs/tags/v1", "unborn HEAD symref-target:refs/heads/main")
	all, err := lsRefsResponse(t, body, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !all.IsComplete() || len(all.Refs) != 2 || len(all.Unborn) != 1 {
		t.Fatalf("all = %#v", all)
	}

	tags, err := lsRefsResponse(t, body, []string{"refs/tags/v"})
	if err != nil {
		t.Fatal(err)
	}
	prefixes, _ := tags.Prefixes.Get()
	if !slices.Equal(sortedRefNames(tags), []string{"refs/tags/v1"}) || len(tags.Unborn) != 0 || !slices.Equal(prefixes, []string{"refs/tags/v"}) {
		t.Fatalf("tags = %#v", tags)
	}
	if !tags.Covers("refs/tags/v2") || tags.Covers("refs/heads/main") {
		t.Fatal("wrong coverage for refs/tags/v")
	}

	multiple, err := lsRefsResponse(t, body, []string{"HEAD", "refs/heads/ma", "missing"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sortedRefNames(multiple), []string{"refs/heads/main"}) || !reflect.DeepEqual(multiple.Unborn, all.Unborn) {
		t.Fatalf("multiple = %#v", multiple)
	}
	if !multiple.Covers("missing") || multiple.Covers("refs/tags/v1") {
		t.Fatal("wrong coverage for several prefixes")
	}

	unmatched, err := lsRefsResponse(t, body, []string{"missing"})
	if err != nil {
		t.Fatal(err)
	}
	if len(unmatched.Refs) != 0 || len(unmatched.Unborn) != 0 || unmatched.IsComplete() || !unmatched.Covers("missing") {
		t.Fatalf("unmatched = %#v", unmatched)
	}
}

func TestV2ChecksUnrequestedRecordsAndFramingBeforeFiltering(t *testing.T) {
	for _, prefixes := range [][]string{nil, {"refs/tags/"}} {
		for _, record := range []string{objectA + " ", "unborn  symref-target:refs/heads/master"} {
			_, err := lsRefsResponse(t, packetLines(record), prefixes)
			requireProtocolError(t, err, protocolViolationValue("empty ref name"))
		}
	}
	main := objectA + " refs/heads/main"
	tag := objectB + " refs/tags/v1"
	prefixes := []string{"refs/tags/"}
	_, err := lsRefsResponse(t, packetLines(tag, main, main), prefixes)
	requireProtocolError(t, err, protocolViolationValue("duplicate ref name"))
	_, err = lsRefsResponse(t, packetLines(tag, "invalid-id refs/heads/main"), prefixes)
	requireProtocolError(t, err, protocolViolationValue("invalid object ID"))
	_, err = lsRefsResponse(t, append(packetLines(tag, main), "0000"...), prefixes)
	requireProtocolError(t, err, protocolViolationValue("unexpected data after flush"))
	_, err = lsRefsResponse(t, packetLines("nospace"), nil)
	requireProtocolError(t, err, protocolViolationValue("short ref record"))
	_, err = lsRefsResponse(t, packetLines(objectA+" refs/heads/\xff"), nil)
	requireProtocolError(t, err, protocolViolationValue("ref name is not UTF-8"))
	_, err = lsRefsResponse(t, packetLines("unborn HEAD"), nil)
	requireProtocolError(t, err, protocolViolationValue("unborn ref without symref target"))
}

func TestV0RejectsMalformedRecords(t *testing.T) {
	for _, lines := range [][]string{
		{objectA + " refs/heads/a\n", objectA + " refs/heads/b\x00agent=x\n"},
		{objectA + " refs/tags/x^{}\n"},
		{objectA + " capabilities^{}\n"},
		{"1234 refs/heads/a\n"},
		{objectA + "refs/heads/a\n"},
		{objectA + " \n"},
		{objectA + " HEAD\x00symref=HEAD\n"},
	} {
		if _, err := legacyAdvertisement(lines...); err == nil {
			t.Errorf("accepted %q", lines)
		}
	}
	_, err := legacyAdvertisement(objectA + " HEAD\x00object-format=md5\n")
	requireProtocolError(t, err, Error{Code: ErrorCodeUnsupportedObjectFormat})
	trailing := append(packetLine([]byte(objectA+" HEAD\n")), "00000000"...)
	if _, err := parseLegacyAdvertisement(newPacketReader(trailing)); err == nil {
		t.Fatal("accepted data after flush")
	}
}

func TestRefNamesFollowCheckRefFormat(t *testing.T) {
	for _, name := range []string{"HEAD", "refs/heads/main", "refs/tags/v1.0", "heads/x", "a@b", "unicodé"} {
		if err := CheckRefName(name); err != nil {
			t.Errorf("CheckRefName(%q) = %v", name, err)
		}
	}
	for _, name := range []string{
		"", "@", "/a", "a/", "a.", "a..b", "a//b", "a@{1}", "a b", "a~1", "a^", "a:b", "a?", "a*", "a[b", "a\\b",
		"a/.b", "a.lock", "a/b.lock/c", "a\x7f", "a\nb",
	} {
		requireProtocolError(t, CheckRefName(name), Error{Code: ErrorCodeInvalidRefName})
	}
}

func TestRestrictFiltersAndRecordsCoverage(t *testing.T) {
	list, err := legacyAdvertisement(objectA+" refs/heads/main\n", objectB+" refs/tags/v1\n")
	if err != nil {
		t.Fatal(err)
	}
	tags, err := list.Restrict([]string{"refs/tags/"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(sortedRefNames(tags), []string{"refs/tags/v1"}) || !tags.Covers("refs/tags/missing") || tags.Covers("refs/heads/main") {
		t.Fatalf("tags = %#v", tags)
	}
	narrower, err := tags.Restrict([]string{"refs/tags/v", "refs/heads/"})
	if err != nil {
		t.Fatal(err)
	}
	if prefixes, _ := narrower.Prefixes.Get(); !slices.Equal(prefixes, []string{"refs/tags/v"}) {
		t.Fatalf("narrower = %#v", prefixes)
	}
	if unchanged, err := list.Restrict(nil); err != nil || !reflect.DeepEqual(unchanged, list) {
		t.Fatalf("Restrict(nil) = %#v, %v", unchanged, err)
	}
	_, err = list.Restrict([]string{"bad prefix"})
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidPrefix})
	if len(list.Refs) != 2 {
		t.Fatal("Restrict changed its receiver")
	}
}

func TestRestrictIntersectsPreviousAndRequestedCoverage(t *testing.T) {
	list, err := legacyAdvertisement(objectB + " refs/tags/v1\n")
	if err != nil {
		t.Fatal(err)
	}
	covered, err := list.Restrict([]string{"refs/tags/v", "refs/heads/"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ requested, expected []string }{
		{[]string{"refs/tags/"}, []string{"refs/tags/v"}},
		{[]string{"refs/tags/v1"}, []string{"refs/tags/v1"}},
		{[]string{"refs/tags/v"}, []string{"refs/tags/v"}},
		{[]string{"refs/tags/", "refs/heads/main", "refs/remotes/"}, []string{"refs/tags/v", "refs/heads/main"}},
		{[]string{"refs/remotes/"}, []string{}},
	} {
		result, err := covered.Restrict(tc.requested)
		if err != nil {
			t.Fatal(err)
		}
		actual, restricted := result.Prefixes.Get()
		if !restricted || !slices.Equal(actual, tc.expected) || result.IsComplete() {
			t.Fatalf("Restrict(%q) prefixes = %q, want %q", tc.requested, actual, tc.expected)
		}
		for _, name := range []string{"refs/tags/v1", "refs/tags/v2", "refs/tags/other", "refs/heads/main", "refs/remotes/origin/main"} {
			want := slices.ContainsFunc(tc.expected, func(prefix string) bool { return strings.HasPrefix(name, prefix) })
			if result.Covers(name) != want {
				t.Errorf("Covers(%q) with %q = %t", name, tc.requested, !want)
			}
		}
		if _, found := result.Get("refs/tags/v1"); found != (len(tc.expected) != 0) {
			t.Errorf("refs/tags/v1 found = %t with %q", found, tc.requested)
		}
	}
	if unchanged, err := covered.Restrict(nil); err != nil || !reflect.DeepEqual(unchanged, covered) {
		t.Fatalf("Restrict(nil) = %#v, %v", unchanged, err)
	}
}

func TestParsingAV2RefWithManySpacesAllocatesLessThanTheRecord(t *testing.T) {
	record := objectA + " refs/tags/v1" + strings.Repeat(" ", 60_000) + "peeled:" + objectB
	body := packetLines(record)
	var list RefList
	var err error
	allocated := bytesAllocatedBy(func() { list, err = lsRefsResponse(t, body, nil) })
	if err != nil {
		t.Fatal(err)
	}
	if tag, _ := list.Get("refs/tags/v1"); tag.Peeled != SomeValue(mustParseObjectID(t, objectB)) {
		t.Fatalf("tag = %#v", tag)
	}
	if allocated > uint64(len(record)) {
		t.Errorf("parsing a %d-byte ref record allocated %d bytes", len(record), allocated)
	}
}
