package gitremoterefs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) (code int) {
	dir, err := os.MkdirTemp("", "git-remote-refs-go-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() {
		if err := os.RemoveAll(dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			code = 1
		}
	}()
	root = filepath.Join(dir, "fixtures")
	script := exec.Command("bash", "tests/fixture.sh", root)
	script.Stdout, script.Stderr = os.Stderr, os.Stderr
	if err := script.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	path, err := exec.LookPath("git")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	backend = &cgi.Handler{
		Path: path,
		Args: []string{"http-backend"},
		Env:  append([]string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}, gitEnv...),
	}
	v2 = httptest.NewServer(backend)
	defer v2.Close()
	v0 = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Del("Git-Protocol")
		backend.ServeHTTP(w, r)
	}))
	defer v0.Close()
	shared = New(http.DefaultClient)
	return m.Run()
}

func TestResponseLimit(t *testing.T) {
	const contentType = "application/x-git-upload-pack-advertisement"
	advertisement := append(pkt([]byte("version 2\n")), "0000"...)
	ctx := context.Background()
	client, err := NewWithOptions(http.DefaultClient, ClientOptions{MaxResponseBytes: int64(len(advertisement))})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status int
		body   []byte
		code   Code
		detail string
	}{
		{"exact", http.StatusOK, advertisement, CodeUnsupportedFeature, "ls-refs"},
		{"oversized", http.StatusOK, append(bytes.Clone(advertisement), 'x'), CodeLimitExceeded, fmt.Sprintf("HTTP response exceeds %d bytes", len(advertisement))},
		{"http error", http.StatusNotFound, append(bytes.Clone(advertisement), 'x'), CodeNotFound, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := serve(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", contentType)
				w.WriteHeader(tc.status)
				w.(http.Flusher).Flush()
				if _, err := w.Write(tc.body); err != nil {
					t.Error(err)
				}
			})
			_, err := client.ListRefs(ctx, repo(server, "sha1"))
			status := 0
			if tc.status != http.StatusOK {
				status = tc.status
			}
			wantCode(t, err, tc.code, status, tc.detail)
		})
	}
}

func TestResponseLimitWithBodyErrors(t *testing.T) {
	readErr := errors.New("read failed after delivering bytes")
	closeErr := errors.New("close failed")
	body := &responseLimitBody{readErr: readErr, closeErr: closeErr}
	client, err := NewWithOptions(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: body, ContentLength: -1}, nil
	})}, ClientOptions{MaxResponseBytes: 5})
	if err != nil {
		t.Fatal(err)
	}
	_, err = client.ListRefs(t.Context(), "https://example.com/repo")
	wantCode(t, err, CodeLimitExceeded, 0, "HTTP response exceeds 5 bytes")
	if !errors.Is(err, readErr) || !errors.Is(err, closeErr) {
		t.Fatalf("expected read and close errors, got %v", err)
	}
	if body.bytes != 6 || !body.closed {
		t.Fatalf("read %d bytes, closed = %t", body.bytes, body.closed)
	}
}

func TestResponseLimitOptions(t *testing.T) {
	if shared.maxResponseBytes != defaultMaxResponseBytes {
		t.Fatalf("default limit = %d, want %d", shared.maxResponseBytes, defaultMaxResponseBytes)
	}
	for _, limit := range []int64{-1, math.MaxInt64} {
		client, err := NewWithOptions(http.DefaultClient, ClientOptions{MaxResponseBytes: limit})
		want := fmt.Sprintf("git-remote-refs: invalid MaxResponseBytes: %d", limit)
		if client != nil || err == nil || err.Error() != want {
			t.Fatalf("NewWithOptions(%d) = %v, %v, want nil, %q", limit, client, err, want)
		}
	}
}

func TestClientsKeepTheirOwnTransportsAndResponseLimits(t *testing.T) {
	ctx := t.Context()
	var calls [2]atomic.Int32
	client := func(i int, limit int64) *Client {
		transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
			calls[i].Add(1)
			return http.DefaultTransport.RoundTrip(r)
		})
		c, err := NewWithOptions(&http.Client{Transport: transport}, ClientOptions{MaxResponseBytes: limit})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	small, normal := client(0, 1), client(1, 0)
	url := repo(v2, "sha1")
	var wg sync.WaitGroup
	wg.Go(func() {
		_, err := small.ListRefs(ctx, url)
		var failure *Error
		if !errors.As(err, &failure) || failure.Code != CodeLimitExceeded {
			t.Errorf("small client: %v", err)
		}
	})
	wg.Go(func() {
		if _, err := normal.ListRefs(ctx, url); err != nil {
			t.Error(err)
		}
	})
	wg.Wait()
	if calls[0].Load() != 1 || calls[1].Load() != 2 {
		t.Fatalf("transport calls: %d, %d", calls[0].Load(), calls[1].Load())
	}
}

func TestListingFailure(t *testing.T) {
	checkListingFailure(t, NewWithOptions, nil)
}
