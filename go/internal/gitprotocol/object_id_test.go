package gitprotocol

import (
	"strings"
	"testing"
)

func TestHexRoundTripsInBothFormats(t *testing.T) {
	const sha1Hex = "22d081ff2d3a40755e97629de92e3bcbfa7cf2ed"
	id := mustParseObjectID(t, sha1Hex)
	if id.Format() != ObjectFormatSHA1 || id.String() != sha1Hex {
		t.Fatalf("id = %v %v", id.Format(), id)
	}
	if upper := mustParseObjectID(t, strings.ToUpper(sha1Hex)); upper != id {
		t.Fatalf("uppercase = %v, want %v", upper, id)
	}
	if sha256 := mustParseObjectID(t, strings.Repeat("a", 64)); sha256.Format() != ObjectFormatSHA256 {
		t.Fatalf("format = %v", sha256.Format())
	}
}

func TestRejectsAbbreviatedAndNonHexIDs(t *testing.T) {
	for _, text := range []string{"22d081f", strings.Repeat("g", 40)} {
		if _, ok := ParseObjectID(text); ok {
			t.Errorf("ParseObjectID(%q) succeeded", text)
		}
	}
	if _, ok := parseObjectIDInFormat(ObjectFormatSHA256, []byte(strings.Repeat("0", 40))); ok {
		t.Error("parsed 40 digits as SHA-256")
	}
	if _, ok := ObjectIDFromRaw(ObjectFormatSHA1, make([]byte, 32)); ok {
		t.Error("accepted 32 raw bytes as SHA-1")
	}
	if _, ok := ParseObjectID(strings.Repeat("\xe9", 40)); ok {
		t.Error("accepted non-ASCII digits")
	}
}
