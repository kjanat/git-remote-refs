package gitprotocol

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func refListWithNames(t *testing.T, names ...string) RefList {
	t.Helper()
	list := newRefList(ObjectFormatSHA1)
	for _, name := range names {
		list.Refs[name] = Ref{ID: mustParseObjectID(t, objectA)}
	}
	return list
}

func TestFollowsGitOrderAndReportsAmbiguity(t *testing.T) {
	refs := refListWithNames(t, "refs/heads/v2", "refs/tags/v2", "refs/heads/heads/x", "refs/heads/x")
	for _, tc := range []struct {
		name, want string
		others     []string
	}{
		{"v2", "refs/tags/v2", []string{"refs/heads/v2"}},
		{"heads/x", "refs/heads/x", []string{"refs/heads/heads/x"}},
	} {
		resolution, err := Resolve(refs, tc.name)
		match, ok := resolution.(ResolvedRef)
		if err != nil || !ok || match.Name != tc.want || !slices.Equal(match.Others, tc.others) {
			t.Fatalf("Resolve(%q) = %#v, %v", tc.name, resolution, err)
		}
	}
	if resolution, err := Resolve(refs, "nope"); err != nil || resolution != (ResolutionNotFound{}) {
		t.Fatalf("Resolve(nope) = %#v, %v", resolution, err)
	}
	_, err := Resolve(refs, "a..b")
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidRefName})
}

func TestExactLookupChecksOnlyTheRequestedName(t *testing.T) {
	const name, tag = "refs/heads/main", "refs/tags/refs/heads/main"
	refs := refListWithNames(t, tag)
	if _, found := refs.Get(name); found {
		t.Fatal("exact lookup matched a candidate")
	}
	resolution, err := Resolve(refs, name)
	want := ResolvedRef{Name: tag, Target: refs.Refs[tag], Others: []string{}}
	if err != nil || !reflect.DeepEqual(resolution, want) {
		t.Fatalf("Resolve = %#v, %v", resolution, err)
	}
}

func TestFullObjectIDsWinOverRefs(t *testing.T) {
	refs := refListWithNames(t, "refs/tags/"+objectB)
	resolution, err := Resolve(refs, objectB)
	want := ResolvedObjectID{ID: mustParseObjectID(t, objectB), Refs: []string{"refs/tags/" + objectB}}
	if err != nil || !reflect.DeepEqual(resolution, want) {
		t.Fatalf("Resolve = %#v, %v", resolution, err)
	}
	if resolution, err := Resolve(refs, strings.Repeat("a", 64)); err != nil || resolution != (ResolutionNotFound{}) {
		t.Fatalf("SHA-256 name = %#v, %v", resolution, err)
	}
}

func TestPartialListingReportsUnlistedCandidates(t *testing.T) {
	refs, err := refListWithNames(t, "refs/heads/v2").Restrict([]string{"refs/heads/"})
	if err != nil {
		t.Fatal(err)
	}
	resolution, err := Resolve(refs, "v2")
	incomplete, ok := resolution.(ResolutionIncomplete)
	if err != nil || !ok || len(incomplete.Missing) != 5 || !slices.Contains(incomplete.Missing, "refs/tags/v2") {
		t.Fatalf("Resolve = %#v, %v", resolution, err)
	}
	covered, err := refListWithNames(t, "refs/heads/v2").Restrict(Candidates("v2"))
	if err != nil {
		t.Fatal(err)
	}
	if resolution, err := Resolve(covered, "v2"); err != nil {
		t.Fatal(err)
	} else if _, ok := resolution.(ResolvedRef); !ok {
		t.Fatalf("Resolve = %#v", resolution)
	}
}

func TestCandidatesForNameValidatesRefNames(t *testing.T) {
	names, err := CandidatesForName("v2")
	want := []string{"v2", "refs/v2", "refs/tags/v2", "refs/heads/v2", "refs/remotes/v2", "refs/remotes/v2/HEAD"}
	if err != nil || !slices.Equal(names, want) {
		t.Fatalf("CandidatesForName = %q, %v", names, err)
	}
	oid := strings.Repeat("a", 40)
	if names, err := CandidatesForName(oid); err != nil || names[0] != oid {
		t.Fatalf("CandidatesForName(oid) = %q, %v", names, err)
	}
	_, err = CandidatesForName("a..b")
	requireProtocolError(t, err, Error{Code: ErrorCodeInvalidRefName})
}
