package gitprotocol

import (
	"bytes"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	treeObjectID   = "2bfbd6378b73ff610bb4593cab58d200fd0ee64f"
	parentObjectID = "28c677f5df3d8f072e45566ed931347ae6325d53"
)

func TestParsesSignedCommitAndSkipsContinuationLines(t *testing.T) {
	data := "tree " + treeObjectID + "\nparent " + parentObjectID + "\nauthor Leo K <leo@example.com> 1783070851 +0200\ncommitter GitHub <noreply@github.com> 1783070851 -0130\ngpgsig -----BEGIN PGP SIGNATURE-----\n \n abc\n -----END PGP SIGNATURE-----\n\nRelease v2.0.5\n\nBody\n"
	parsed, err := ParseObject(ObjectFormatSHA1, KindCommit, []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	commit, ok := parsed.(*Commit)
	if !ok {
		t.Fatalf("expected commit, got %#v", parsed)
	}
	if commit.Tree.String() != treeObjectID || !slices.Equal(commit.Parents, []ObjectID{mustParseObjectID(t, parentObjectID)}) {
		t.Fatalf("commit = %#v", commit)
	}
	if string(commit.Author.Name) != "Leo K" || string(commit.Author.Email) != "leo@example.com" || commit.Author.Time != 1_783_070_851 {
		t.Fatalf("author = %#v", commit.Author)
	}
	if commit.Author.OffsetMinutes != 120 || commit.Committer.OffsetMinutes != -90 || commit.Encoding.IsPresent() {
		t.Fatalf("commit = %#v", commit)
	}
	if string(commit.Message) != "Release v2.0.5\n\nBody\n" {
		t.Fatalf("message = %q", commit.Message)
	}
}

func TestParsesTagAndTree(t *testing.T) {
	data := "object " + treeObjectID + "\ntype tree\ntag snapshot\ntagger A <a@b> 0 +0000\n\nmsg\n"
	parsed, err := ParseObject(ObjectFormatSHA1, KindTag, []byte(data))
	if err != nil {
		t.Fatal(err)
	}
	tag, ok := parsed.(*Tag)
	if !ok || tag.Target.String() != treeObjectID || tag.TargetKind != KindTree || string(tag.Name) != "snapshot" || string(tag.Message) != "msg\n" {
		t.Fatalf("tag = %#v", parsed)
	}
	if tagger, present := tag.Tagger.Get(); !present || tagger.Time != 0 {
		t.Fatalf("tagger = %#v", tag.Tagger)
	}
	treeID := mustParseObjectID(t, treeObjectID)
	raw := append([]byte("100644 file\x00"), treeID.Bytes()...)
	raw = append(raw, "40000 dir\x00"...)
	raw = append(raw, treeID.Bytes()...)
	parsed, err = ParseObject(ObjectFormatSHA1, KindTree, raw)
	if err != nil {
		t.Fatal(err)
	}
	tree, ok := parsed.(*Tree)
	if !ok || tree.Entries[0].Mode != 0o100644 || string(tree.Entries[1].Name) != "dir" || tree.Entries[1].ID != treeID {
		t.Fatalf("tree = %#v", parsed)
	}
}

func TestHashesLikeGit(t *testing.T) {
	if got := ComputeObjectID(ObjectFormatSHA1, KindBlob, nil).String(); got != "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391" {
		t.Fatalf("SHA-1 empty blob = %s", got)
	}
	if got := ComputeObjectID(ObjectFormatSHA256, KindBlob, nil).String(); got != "473a0f4c3be8a93681a267e3b1e9a7dcda1185436fe141f7749120a303721813" {
		t.Fatalf("SHA-256 empty blob = %s", got)
	}
}

func TestRejectsIncompleteObjects(t *testing.T) {
	for _, tc := range []struct {
		kind Kind
		data string
	}{
		{KindCommit, "author A <a> 0 +0000\n"},
		{KindCommit, "tree " + treeObjectID + "\nauthor A <a> 0 0200\ncommitter A <a> 0 +0000\n"},
		{KindCommit, "tree " + treeObjectID + "\nauthor A <a> 0  +0000\ncommitter A <a> 0 +0000\n"},
		{KindCommit, "tree " + treeObjectID + "\nauthor A <a> 0 +02x0\ncommitter A <a> 0 +0000\n"},
		{KindCommit, "tree " + treeObjectID + "\nauthor A a> 0 +0000\ncommitter A <a> 0 +0000\n"},
		{KindCommit, "tree " + treeObjectID + "\nauthor A <a> 0 +0000\n"},
		{KindCommit, "tree " + treeObjectID[:39] + "\nauthor A <a> 0 +0000\ncommitter A <a> 0 +0000\n"},
		{KindTag, "type commit\ntag x\n"},
		{KindTag, "object " + treeObjectID + "\ntype other\ntag x\n"},
		{KindTree, "100644 file\x00short"},
		{KindTree, "1006a4 file\x00" + string(make([]byte, 20))},
		{KindTree, "-100644 file\x00" + string(make([]byte, 20))},
	} {
		if _, err := ParseObject(ObjectFormatSHA1, tc.kind, []byte(tc.data)); err == nil {
			t.Errorf("ParseObject(%s, %q) succeeded", tc.kind.Name(), tc.data)
		}
	}
}

func TestSignaturesMatchRustNumberParsing(t *testing.T) {
	commit := func(author string) []byte {
		return []byte("tree " + treeObjectID + "\nauthor " + author + "\ncommitter A <a> 0 +0000\n")
	}
	parsed, err := ParseObject(ObjectFormatSHA1, KindCommit, commit("A <a> \t+42 -9999 \f"))
	if err != nil {
		t.Fatal(err)
	}
	author := parsed.(*Commit).Author
	if author.Time != 42 || author.OffsetMinutes != -(99*60+99) {
		t.Fatalf("author = %#v", author)
	}
	if _, err := ParseObject(ObjectFormatSHA1, KindCommit, commit("A <a> 1 +0000\v")); err == nil {
		t.Fatal("trimmed a vertical tab, which Rust keeps")
	}
	tree := append([]byte("+644 file\x00"), make([]byte, 20)...)
	parsed, err = ParseObject(ObjectFormatSHA1, KindTree, tree)
	if err != nil || parsed.(*Tree).Entries[0].Mode != 0o644 {
		t.Fatalf("tree = %#v, %v", parsed, err)
	}
	if _, err := ParseObject(ObjectFormatSHA1, KindTree, append([]byte("+ file\x00"), make([]byte, 20)...)); err == nil {
		t.Fatal("accepted a bare plus sign as a mode")
	}
	if blob, err := ParseObject(ObjectFormatSHA1, KindBlob, []byte("x")); err != nil || !bytes.Equal(blob.(*Blob).Data, []byte("x")) {
		t.Fatalf("blob = %#v, %v", blob, err)
	}
}

func TestParsedObjectsKeepNoReferenceToTheInflatedBuffer(t *testing.T) {
	overwrite := func(data []byte) {
		for index := range data {
			data[index] = 'x'
		}
	}
	commitData := []byte("tree " + treeObjectID + "\nauthor Leo K <leo@example.com> 1 +0000\ncommitter GitHub <noreply@github.com> 1 +0000\nencoding ISO-8859-1\ngpgsig " + strings.Repeat("s", 4096) + "\n\nmessage\n")
	parsed, err := ParseObject(ObjectFormatSHA1, KindCommit, commitData)
	if err != nil {
		t.Fatal(err)
	}
	overwrite(commitData)
	commit := parsed.(*Commit)
	encoding, _ := commit.Encoding.Get()
	if string(commit.Author.Name) != "Leo K" || string(commit.Author.Email) != "leo@example.com" ||
		string(commit.Committer.Name) != "GitHub" || string(commit.Committer.Email) != "noreply@github.com" ||
		string(encoding) != "ISO-8859-1" || string(commit.Message) != "message\n" {
		t.Fatalf("commit shares the parsed buffer: %#v", commit)
	}

	tagData := []byte("object " + treeObjectID + "\ntype tree\ntag snapshot\nx-ignored " + strings.Repeat("h", 4096) + "\ntagger A <a@b> 0 +0000\n\nmsg\n")
	parsed, err = ParseObject(ObjectFormatSHA1, KindTag, tagData)
	if err != nil {
		t.Fatal(err)
	}
	overwrite(tagData)
	tag := parsed.(*Tag)
	tagger, _ := tag.Tagger.Get()
	if string(tag.Name) != "snapshot" || string(tag.Message) != "msg\n" || string(tagger.Name) != "A" || string(tagger.Email) != "a@b" {
		t.Fatalf("tag shares the parsed buffer: %#v", tag)
	}

	treeData := append([]byte("100644 file\x00"), mustParseObjectID(t, treeObjectID).Bytes()...)
	parsed, err = ParseObject(ObjectFormatSHA1, KindTree, treeData)
	if err != nil {
		t.Fatal(err)
	}
	overwrite(treeData)
	if tree := parsed.(*Tree); string(tree.Entries[0].Name) != "file" {
		t.Fatalf("tree shares the parsed buffer: %#v", tree)
	}
}

func bytesAllocatedBy(run func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

func TestRejectingASignatureWithManySpacesAllocatesLessThanTheObject(t *testing.T) {
	data := []byte("tree " + treeObjectID + "\nauthor A <a@b> 0 " + strings.Repeat(" ", 1_000_000) + "+0000\ncommitter A <a@b> 0 +0000\n\nmessage\n")
	var err error
	allocated := bytesAllocatedBy(func() { _, err = ParseObject(ObjectFormatSHA1, KindCommit, data) })
	requireProtocolError(t, err, protocolViolationValue("invalid signature"))
	if allocated > uint64(len(data)) {
		t.Errorf("rejecting a %d-byte commit allocated %d bytes", len(data), allocated)
	}
}

func TestParsingObjectHeadersAllocatesLessThanTheObject(t *testing.T) {
	ignored := strings.Repeat("x\n", 1_000_000)
	for _, tc := range []struct {
		kind Kind
		data []byte
	}{
		{KindCommit, []byte("tree " + treeObjectID + "\nauthor A <a@b> 0 +0000\ncommitter A <a@b> 0 +0000\n" + ignored + "\nmessage\n")},
		{KindTag, []byte("object " + treeObjectID + "\ntype tree\ntag snapshot\n" + ignored + "\nmessage\n")},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		if _, err := ParseObject(ObjectFormatSHA1, tc.kind, tc.data); err != nil {
			t.Fatal(err)
		}
		runtime.ReadMemStats(&after)
		if allocated := after.TotalAlloc - before.TotalAlloc; allocated > uint64(len(tc.data)) {
			t.Errorf("parsing a %d-byte %s allocated %d bytes", len(tc.data), tc.kind.Name(), allocated)
		}
	}
}
