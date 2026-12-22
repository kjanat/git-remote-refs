// Code generated from ../fetch_test.go by sync-shared.sh; DO NOT EDIT.

package gitremoterefs

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// Have Git pack exactly the specified objects, without their tag targets.
func exactPack(t *testing.T, name string, ids ...string) []byte {
	t.Helper()
	return packfile(rawPack(t, name, ids...))
}

func rawPack(t *testing.T, name string, ids ...string) []byte {
	t.Helper()
	cmd := exec.Command("git", "-C", filepath.Join(root, name+".git"), "pack-objects", "--stdout")
	cmd.Env = append(os.Environ(), gitEnv...)
	cmd.Stdin = strings.NewReader(strings.Join(ids, "\n") + "\n")
	data, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return data
}

type fetchStep struct {
	wants []string
	reply []byte // nil lets git http-backend handle this request
}

func expectFetches(t *testing.T, steps ...fetchStep) *httptest.Server {
	t.Helper()
	var count atomic.Int32
	t.Cleanup(func() {
		if got := int(count.Load()); got != len(steps) {
			t.Errorf("got %d fetches, want %d", got, len(steps))
		}
	})
	return serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			var wants []string
			for line := range strings.Lines(string(body)) {
				if _, id, ok := strings.Cut(line, "want "); ok {
					wants = append(wants, strings.TrimSpace(id))
				}
			}
			i := int(count.Add(1)) - 1
			if i >= len(steps) {
				t.Errorf("unexpected fetch for %v", wants)
				http.Error(w, "unexpected fetch", http.StatusBadRequest)
				return
			}
			if !slices.Equal(wants, steps[i].wants) {
				t.Errorf("fetch %d wants %v, expected %v", i+1, wants, steps[i].wants)
			}
			if steps[i].reply != nil {
				respond(t, w, http.StatusOK, resultT, steps[i].reply)
				return
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		backend.ServeHTTP(w, r)
	})
}

func TestPeelManyReusesObjectsAcrossRounds(t *testing.T) {
	t0, t1, t2 := rev(t, "deep", "t0"), rev(t, "deep", "t1"), rev(t, "deep", "t2")
	main := rev(t, "deep", "main")
	server := expectFetches(t,
		fetchStep{[]string{t0, t2}, exactPack(t, "deep", t0, t2)},
		fetchStep{[]string{main, t1}, exactPack(t, "deep", main, t1)},
		fetchStep{[]string{main}, nil},
	)
	err := shared.WithSession(t.Context(), repo(server, "deep"), func(s *Session) error {
		chains, err := s.PeelMany(t0, t2)
		if err != nil {
			return err
		}
		if len(chains) != 2 || len(chains[0].Chain) != 2 || len(chains[1].Chain) != 4 ||
			chains[0].Target.ObjectID() != main || chains[1].Target != chains[0].Target ||
			chains[1].Chain[2] != chains[0].Chain[0] {
			t.Fatalf("expected shared tag and commit, got %+v", chains)
		}
		_, err = s.GetObject(main) // A separate call must fetch again.
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGetObjectsRecoversOnlyIncompletePacks(t *testing.T) {
	main, tree := rev(t, "sha1", "main"), rev(t, "sha1", "tree")
	both := []string{main, tree}
	t.Run("split", func(t *testing.T) {
		server := expectFetches(t,
			fetchStep{both, exactPack(t, "sha1", main)},
			fetchStep{[]string{main}, nil},
			fetchStep{[]string{tree}, nil},
		)
		objects, err := shared.GetObjects(t.Context(), repo(server, "sha1"), main, tree, main)
		if err != nil || len(objects) != 3 || objects[0].ObjectID() != main ||
			objects[1].ObjectID() != tree || objects[2] != objects[0] {
			t.Fatalf("GetObjects = %v, %v", objects, err)
		}
	})
	bad := sha1Pack()
	bad[len(bad)-1] ^= 1
	for _, tc := range []struct {
		name   string
		reply  []byte
		code   Code
		detail string
	}{
		{"rejected", pkt([]byte("ERR rejected\n")), CodeRemote, "rejected"},
		{"bad checksum", packfile(bad), CodeChecksumMismatch, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := expectFetches(t, fetchStep{both, tc.reply})
			objects, err := shared.GetObjects(t.Context(), repo(server, "sha1"), both...)
			wantCode(t, err, tc.code, 0, tc.detail)
			if objects != nil {
				t.Fatalf("partial results: %v", objects)
			}
		})
	}
}

func TestPeelManySharesSplitBudgetAcrossRounds(t *testing.T) {
	// Four chains remain disjoint for three rounds. Each round needs three
	// splits if the server only returns complete packs for singletons.
	var ids []string
	for i := range 12 {
		ids = append(ids, rev(t, "deep", fmt.Sprintf("t%d", i)))
	}
	incomplete := packfile(sha1Pack())
	var steps []fetchStep
	for i := 2; i >= 0; i-- {
		wants := []string{ids[i], ids[i+3], ids[i+6], ids[i+9]}
		steps = append(steps, fetchStep{wants, incomplete})
		for _, pair := range [][]string{wants[:2], wants[2:]} {
			steps = append(steps, fetchStep{pair, incomplete})
			for _, id := range pair {
				steps = append(steps, fetchStep{[]string{id}, exactPack(t, "deep", id)})
			}
		}
	}
	// Three rounds plus eight splits, with no fetches for the ninth split.
	server := expectFetches(t, steps[:3+2*8]...)
	chains, err := shared.PeelMany(t.Context(), repo(server, "deep"), steps[0].wants...)
	wantCode(t, err, CodeLimitExceeded, 0, "batch split limit")
	if chains != nil {
		t.Fatalf("partial results: %v", chains)
	}
}

func TestGetObjectsLimitsDistinctWantsBeforeFetch(t *testing.T) {
	ids := make([]string, 100_000+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("%040x", i+1)
	}
	objects, err := shared.GetObjects(t.Context(), repo(expectFetches(t), "sha1"), ids...)
	wantCode(t, err, CodeLimitExceeded, 0, "batch object count")
	if objects != nil {
		t.Fatalf("partial results: %v", objects)
	}
}

func TestSharedTagChains(t *testing.T) {
	cases, err := os.ReadFile(filepath.Join(root, "chains"))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.Lines(string(cases)) {
		fields := strings.Fields(line)
		name, revisions := fields[0], fields[1:]
		result, err := shared.Peel(t.Context(), repo(v2, name), rev(t, name, revisions[0]))
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Chain) != len(revisions) {
			t.Fatalf("%s: got %d links", line, len(result.Chain))
		}
		for i, revision := range revisions {
			if result.Chain[i].ObjectID() != rev(t, name, revision) {
				t.Fatalf("%s: wrong object at %d", line, i)
			}
		}
	}
}

func TestFetchRejectsObjectCountBeforeHTTPDone(t *testing.T) {
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			backend.ServeHTTP(w, r)
			return
		}
		if _, err := io.Copy(io.Discard, r.Body); err != nil {
			t.Error(err)
			return
		}
		framed := packfile([]byte("PACK\x00\x00\x00\x02\x00\x01\x86\xa1"))
		respond(t, w, http.StatusOK, resultT, framed[:len(framed)-4])
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
			t.Error("client did not close the rejected pack")
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	_, err := shared.GetObject(ctx, repo(server, "sha1"), rev(t, "sha1", "main"))
	wantCode(t, err, CodeLimitExceeded, 0, "object count")
}

func TestStreamedFetchRequiresFinalFlushAndEOF(t *testing.T) {
	oid := rev(t, "sha1", "main:file")
	pack := rawPack(t, "sha1", oid)
	// Reframe each pack byte separately, including the zlib and Git trailers.
	body := pkt([]byte("packfile\n"))
	for _, b := range pack {
		body = append(body, pkt([]byte{1, b})...)
	}
	complete := append(slices.Clone(body), "0000"...)
	server := expectFetches(t,
		fetchStep{[]string{oid}, body},
		fetchStep{[]string{oid}, append(slices.Clone(complete), 'x')},
		fetchStep{[]string{oid}, complete},
	)
	err := shared.WithSession(t.Context(), repo(server, "sha1"), func(s *Session) error {
		for _, detail := range []string{"truncated packet header", "unexpected data after packfile"} {
			objects, err := s.GetObjects(oid)
			wantCode(t, err, CodeProtocol, 0, detail)
			if len(objects) != 0 {
				t.Fatal("unverified object escaped")
			}
		}
		objects, err := s.GetObjects(oid)
		if err != nil {
			return err
		}
		if len(objects) != 1 || objects[0].ObjectID() != oid {
			t.Fatalf("objects = %v", objects)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
