// Code generated from ../session_test.go by sync-shared.sh; DO NOT EDIT.

package gitremoterefs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

func checkDiscoveredFormats(t *testing.T, client *Client) {
	t.Helper()
	for _, tc := range []struct {
		name, body string
		want       ObjectFormat
	}{
		{"v2 default SHA-1", "000eversion 2\n0000", SHA1},
		{"v2 explicit SHA-1", "000eversion 2\n0017object-format=sha1\n0000", SHA1},
		{"v2 explicit SHA-256", "000eversion 2\n0019object-format=sha256\n0000", SHA256},
		{"SHA-1 first", "000eversion 2\n0017object-format=sha1\n0019object-format=sha256\n0000", SHA1},
		{"SHA-256 first", "000eversion 2\n0019object-format=sha256\n0017object-format=sha1\n0000", SHA256},
		{"unsupported first", "000eversion 2\n0016object-format=md5\n0017object-format=sha1\n0000", ""},
		{"unsupported format", "000eversion 2\n0016object-format=md5\n0000", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := serve(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != http.MethodGet {
					t.Errorf("unexpected request %s", r.Method)
				}
				respond(t, w, http.StatusOK, "application/x-git-upload-pack-advertisement", []byte(tc.body))
			})
			called := false
			err := client.WithSession(t.Context(), repo(server, "sha1"), func(s *Session) error {
				called = true
				got, err := s.ObjectFormat()
				if got != tc.want || err != nil {
					t.Fatalf("format = %q, %v, want %q", got, err, tc.want)
				}
				return nil
			})
			if tc.want == "" {
				wantCode(t, err, CodeUnsupportedObjectFormat, 0, "")
				if called {
					t.Fatal("callback ran after failed discovery")
				}
			} else if err != nil || !called {
				t.Fatalf("callback = %t, error = %v", called, err)
			}
			if requests.Load() != 1 {
				t.Fatalf("requests = %d, want one discovery", requests.Load())
			}
		})
	}
}

func TestSessionObjectFormat(t *testing.T) {
	checkDiscoveredFormats(t, shared)

	for _, tc := range []struct {
		name string
		want ObjectFormat
	}{
		{"sha1", SHA1},
		{"sha256", SHA256},
	} {
		t.Run("legacy "+tc.name, func(t *testing.T) {
			var requests atomic.Int32
			server := serve(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				r.Header.Del("Git-Protocol")
				backend.ServeHTTP(w, r)
			})
			var saved *Session
			err := shared.WithSession(t.Context(), repo(server, tc.name), func(s *Session) error {
				saved = s
				got, err := s.ObjectFormat()
				if got != tc.want || err != nil {
					t.Fatalf("format = %q, %v, want %q", got, err, tc.want)
				}
				return nil
			})
			if err != nil || requests.Load() != 1 {
				t.Fatalf("requests = %d, error = %v", requests.Load(), err)
			}
			if got, err := saved.ObjectFormat(); got != "" || !errors.Is(err, context.Canceled) {
				t.Fatalf("expired session = %q, %v", got, err)
			}
		})
	}
}

func TestSessionRetriesListingAfterTransportFailure(t *testing.T) {
	var failed atomic.Bool
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && !failed.Swap(true) {
			w.Header().Set("Content-Length", "100")
			_, _ = w.Write([]byte("000"))
			return
		}
		backend.ServeHTTP(w, r)
	})
	err := shared.WithSession(t.Context(), repo(server, "sha1"), func(s *Session) error {
		if _, err := s.ListRefs(); !errors.Is(err, io.ErrUnexpectedEOF) {
			t.Fatalf("first listing returned %v", err)
		}
		_, found, err := s.GetRef("refs/heads/main")
		if err == nil && !found {
			t.Fatal("retry lost the branch")
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSessionBatchesAdvertisedObjects(t *testing.T) {
	var requests, wants atomic.Int32
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if isFetch(r) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				return
			}
			wants.Add(int32(bytes.Count(body, []byte("want "))))
			r.Body = io.NopCloser(bytes.NewReader(body))
		}
		backend.ServeHTTP(w, r)
	})
	err := shared.WithSession(t.Context(), repo(server, "sha1"), func(s *Session) error {
		if ad, err := s.Advertisement(); err != nil || ad != nil {
			t.Fatalf("v2 advertisement = %v, %v", ad, err)
		}
		names, err := s.Candidates("nested")
		if err != nil {
			return err
		}
		list, err := s.ListRefs(append(names, "refs/heads/main", "refs/tags/light")...)
		if err != nil {
			return err
		}
		main, tag, light := list.Refs["refs/heads/main"].OID, list.Refs["refs/tags/nested"].OID, list.Refs["refs/tags/light"].OID
		chains, err := s.PeelMany(tag, light, main, strings.ToUpper(tag))
		if err != nil {
			return err
		}
		if len(chains) != 4 || len(chains[0].Chain) != 3 || chains[0].Target.ObjectID() != main ||
			chains[1].Target.ObjectID() != light || len(chains[2].Chain) != 1 || chains[3].Chain[0].ObjectID() != tag {
			t.Fatalf("unexpected chains: %+v", chains)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 3 || wants.Load() != 3 {
		t.Fatalf("got %d requests and %d wants, expected one discovery, one listing and one fetch with three wants", requests.Load(), wants.Load())
	}
}

func TestGetObjects(t *testing.T) {
	for _, name := range []string{"sha1", "sha256"} {
		commit, blob, tree := rev(t, name, "main"), rev(t, name, "main:file"), rev(t, name, "main^{tree}")
		objects, err := shared.GetObjects(t.Context(), repo(v2, name), blob, commit, tree, strings.ToUpper(blob))
		if err != nil {
			t.Fatal(err)
		}
		if len(objects) != 4 || objects[0].ObjectID() != blob || objects[1].ObjectID() != commit || objects[2].ObjectID() != tree || objects[3] != objects[0] {
			t.Fatalf("%s: wrong object order or duplicate: %v", name, objects)
		}
	}
	for _, ids := range [][]string{nil, {rev(t, "sha1", "main"), "invalid"}, {rev(t, "sha1", "main"), strings.Repeat("1", 40)}} {
		if objects, err := shared.GetObjects(t.Context(), repo(v2, "sha1"), ids...); err == nil || objects != nil {
			t.Fatalf("GetObjects(%v) = %v, %v", ids, objects, err)
		}
	}
}

func TestPeelManyBatchesMissingTargets(t *testing.T) {
	tags := packfile(sha1Pack(packedTag(t, catTag(t, "annotated")), packedTag(t, catTag(t, "tree-tag"))))
	var fetches atomic.Int32
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if isFetch(r) && fetches.Add(1) == 1 {
			respond(t, w, http.StatusOK, resultT, tags)
			return
		}
		backend.ServeHTTP(w, r)
	})
	chains, err := shared.PeelMany(t.Context(), repo(server, "nofilter"), rev(t, "sha1", "annotated"), rev(t, "sha1", "tree-tag"))
	if err != nil {
		t.Fatal(err)
	}
	if fetches.Load() != 2 || len(chains) != 2 || chains[0].Target.Kind() != KindCommit || chains[1].Target.Kind() != KindTree {
		t.Fatalf("%d fetches, chains %v", fetches.Load(), chains)
	}
}

func TestAdvertisementWithoutListRefs(t *testing.T) {
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected %s after discovery", r.Method)
		}
		respond(t, w, http.StatusOK, "application/x-git-upload-pack-advertisement", []byte("000eversion 2\n0000"))
	})
	err := shared.WithSession(t.Context(), repo(server, "sha1"), func(s *Session) error {
		if ad, err := s.Advertisement(); ad != nil || err != nil {
			t.Fatalf("v2 advertisement = %v, %v", ad, err)
		}
		_, err := s.ListRefs()
		wantCode(t, err, CodeUnsupportedFeature, 0, "ls-refs")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestLegacySessionReusesAdvertisement(t *testing.T) {
	var requests atomic.Int32
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		r.Header.Del("Git-Protocol")
		backend.ServeHTTP(w, r)
	})
	err := shared.WithSession(t.Context(), repo(server, "sha1"), func(s *Session) error {
		ad, err := s.Advertisement()
		if err != nil {
			return err
		}
		for _, name := range []string{"refs/heads/main", "refs/tags/light"} {
			ref, ok, err := s.GetRef(name)
			if err != nil {
				return err
			}
			if !ok || ref.OID != rev(t, "sha1", name) || ad == nil || ad.Refs[name] != ref {
				t.Fatalf("GetRef(%s) = %+v, %t", name, ref, ok)
			}
		}
		return nil
	})
	if err != nil || requests.Load() != 1 {
		t.Fatalf("%d requests, error %v", requests.Load(), err)
	}
}

func TestSessionRelistsAfterFailure(t *testing.T) {
	first, last := strings.Repeat("a", 40), strings.Repeat("b", 40)
	var listings atomic.Int32
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			backend.ServeHTTP(w, r)
			return
		}
		oid := first
		switch listings.Add(1) {
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		case 3:
			oid = last
		}
		respond(t, w, http.StatusOK, resultT, append(pkt([]byte(oid+" refs/heads/main\n")), "0000"...))
	})
	err := shared.WithSession(t.Context(), repo(server, "sha1"), func(s *Session) error {
		for _, want := range []string{first, "", last} {
			got, err := s.Resolve("main")
			if want == "" {
				wantCode(t, err, CodeHTTP, http.StatusServiceUnavailable, "")
				if got != nil {
					t.Fatalf("failed listing returned stale result %v", got)
				}
				continue
			}
			if match, ok := got.(*RefMatch); err != nil || !ok || match.Ref.OID != want {
				t.Fatalf("Resolve = %v, %v, want %s", got, err, want)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestSessionCancellationInFlight(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var interrupted atomic.Bool
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && !interrupted.Swap(true) {
			// Drain the request so net/http can observe the client disconnect.
			if _, err := io.Copy(io.Discard, r.Body); err != nil {
				t.Error(err)
				return
			}
			cancel()
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
				t.Error("listing was still in flight after cancellation")
			}
			return
		}
		backend.ServeHTTP(w, r)
	})
	url := repo(server, "sha1")
	if _, err := shared.ListRefs(ctx, url); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupted listing = %v", err)
	}
	ref, ok, err := shared.GetRef(t.Context(), url, "refs/heads/main")
	if err != nil || !ok || ref.OID != rev(t, "sha1", "main") {
		t.Fatalf("fresh session = %v, %t, %v", ref, ok, err)
	}
}

func TestSessionLifetime(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var saved *Session
	err := shared.WithSession(ctx, repo(v2, "sha1"), func(s *Session) error {
		saved = s
		return errInjected
	})
	if !errors.Is(err, errInjected) {
		t.Fatalf("callback error: %v", err)
	}
	if _, err = saved.ListRefs(); !errors.Is(err, context.Canceled) {
		t.Fatalf("expired session: %v", err)
	}
	err = shared.WithSession(ctx, repo(v2, "sha1"), func(s *Session) error {
		cancel()
		_, err := s.GetObject(rev(t, "sha1", "main"))
		return err
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled session: %v", err)
	}
}

func TestListingRejectsIncompleteAndTrailingPacketsBeforeRetry(t *testing.T) {
	oid := strings.Repeat("a", 40)
	record := pkt([]byte(oid + " refs/heads/main\n"))
	// Span several host transfers, including records outside the requested prefix.
	var body bytes.Buffer
	body.Write(record)
	for i := range 1600 {
		body.Write(pkt([]byte(oid + " refs/tags/" + strings.Repeat("v", i%10) + strconv.Itoa(i) + "\n")))
	}
	var attempts atomic.Int32
	server := serve(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			backend.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", resultT)
		_, _ = w.Write(body.Bytes())
		w.(http.Flusher).Flush()
		switch attempts.Add(1) {
		case 1:
			_, _ = io.WriteString(w, "000")
		case 2:
			_, _ = io.WriteString(w, "0000x")
		case 3:
			_, _ = w.Write(append(record, "0000"...))
		default:
			_, _ = io.WriteString(w, "0000")
		}
	})
	err := shared.WithSession(t.Context(), repo(server, "sha1"), func(s *Session) error {
		for _, detail := range []string{"truncated packet header", "unexpected data after flush", "duplicate ref name"} {
			refs, err := s.ListRefs("refs/heads/")
			wantCode(t, err, CodeProtocol, 0, detail)
			if refs != nil {
				t.Fatal("failed listing published refs")
			}
		}
		refs, err := s.ListRefs("refs/heads/")
		if err != nil {
			return err
		}
		if len(refs.Refs) != 1 || refs.Refs["refs/heads/main"].OID != oid {
			t.Fatalf("retry: %v", refs)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

type listingBody struct {
	io.Reader
	closeErr error
}

func (b listingBody) Close() error { return b.closeErr }

func checkListingFailure(t *testing.T, newClient func(*http.Client, ClientOptions) (*Client, error), unpublished func(*Session) bool) {
	t.Helper()
	failure := errors.New("late transport failure")
	record := func(name string) string {
		return string(pkt([]byte(strings.Repeat("a", 40) + " refs/heads/" + name + "\n")))
	}
	bad := record("old") + string(pkt([]byte("invalid refs/tags/outside\n")))
	for _, mode := range []string{"close", "read", "limit"} {
		t.Run(mode, func(t *testing.T) {
			attempt := 0
			transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				typ := "application/x-git-upload-pack-advertisement"
				var body io.ReadCloser = io.NopCloser(strings.NewReader("000eversion 2\n000cls-refs\n0000"))
				if r.Method == http.MethodPost {
					typ = resultT
					attempt++
					body = io.NopCloser(strings.NewReader(record("retry") + "0000"))
					if attempt == 1 {
						switch mode {
						case "close":
							body = listingBody{strings.NewReader(record("old") + "0000"), failure}
						case "read":
							body = io.NopCloser(io.MultiReader(strings.NewReader(bad), iotest.ErrReader(failure)))
						case "limit":
							body = io.NopCloser(strings.NewReader(bad + strings.Repeat("x", 128)))
						}
					}
				}
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {typ}}, Body: body, ContentLength: -1, Request: r}, nil
			})
			c, err := newClient(&http.Client{Transport: transport}, ClientOptions{MaxResponseBytes: 128})
			if err != nil {
				t.Fatal(err)
			}
			err = c.WithSession(t.Context(), "https://example.com/repo", func(s *Session) error {
				refs, err := s.ListRefs("refs/heads/")
				if mode == "limit" {
					wantCode(t, err, CodeLimitExceeded, 0, "HTTP response exceeds 128 bytes")
				} else if !errors.Is(err, failure) {
					t.Fatalf("expected transport error, got %v", err)
				}
				if refs != nil || (unpublished != nil && !unpublished(s)) {
					t.Fatal("failed listing published refs")
				}
				refs, err = s.ListRefs("refs/heads/")
				if err != nil {
					return err
				}
				if len(refs.Refs) != 1 || refs.Refs["refs/heads/retry"].OID != strings.Repeat("a", 40) {
					t.Fatalf("retry: %v", refs)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
