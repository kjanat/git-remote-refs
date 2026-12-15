package gitremoterefs

import (
	"bytes"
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
)

// Have Git pack exactly the specified objects, without their tag targets.
func exactPack(t *testing.T, name string, ids ...string) []byte {
	t.Helper()
	cmd := exec.Command("git", "-C", filepath.Join(root, name+".git"), "pack-objects", "--stdout")
	cmd.Env = append(os.Environ(), gitEnv...)
	cmd.Stdin = strings.NewReader(strings.Join(ids, "\n") + "\n")
	data, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	return packfile(data)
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

func TestBatchRetainedBytesAcrossPacks(t *testing.T) {
	file := rev(t, "sha1", "main:file") // "one\n"
	empty := rev(t, "sha1", "main:empty")
	more := rev(t, "sha1", "main:numbers")
	withExtra := fetchStep{[]string{empty}, exactPack(t, "sha1", empty, file)}
	server := expectFetches(t,
		fetchStep{[]string{file}, exactPack(t, "sha1", file)},
		withExtra,
		fetchStep{[]string{more}, exactPack(t, "sha1", more)},
		withExtra,
	)
	err := shared.WithSession(t.Context(), repo(server, "sha1"), func(s *Session) error {
		// Start close to the limit so the test only needs small, real packs.
		b := objectBatch{objects: make(map[string]Object), retainedBytes: maxBatchBytes - 4}
		if err := b.fetch(s, []string{file}); err != nil {
			return err
		}
		original := b.objects[file]
		if err := b.fetch(s, []string{empty}); err != nil {
			return err
		}
		if b.retainedBytes != maxBatchBytes || b.objects[file] != original {
			t.Fatal("duplicate blob was charged or replaced")
		}
		wantCode(t, b.fetch(s, []string{more}), CodeLimitExceeded, 0, "batch object bytes")
		if b.objects[more] != nil || b.retainedBytes != maxBatchBytes {
			t.Fatal("retained an over-budget wanted blob")
		}

		b = objectBatch{objects: make(map[string]Object), retainedBytes: maxBatchBytes - 3}
		wantCode(t, b.fetch(s, []string{empty}), CodeLimitExceeded, 0, "batch object bytes")
		if b.objects[file] != nil || b.retainedBytes != maxBatchBytes-3 {
			t.Fatal("retained an over-budget extra blob")
		}
		return nil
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
	for i := 0; i < 12; i++ {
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
	ids := make([]string, maxBatchObjects+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("%040x", i+1)
	}
	objects, err := shared.GetObjects(t.Context(), repo(expectFetches(t), "sha1"), ids...)
	wantCode(t, err, CodeLimitExceeded, 0, "batch object count")
	if objects != nil {
		t.Fatalf("partial results: %v", objects)
	}
}
