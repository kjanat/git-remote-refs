package smarthttpsession

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type failedClose struct {
	io.Reader
	err error
}

func (b failedClose) Close() error { return b.err }

func TestListingPublishedOnlyAfterSuccessfulClose(t *testing.T) {
	closeErr := errors.New("closing listing")
	attempt := 0
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		contentType := "application/x-git-upload-pack-advertisement"
		body := io.NopCloser(strings.NewReader("000eversion 2\n000cls-refs\n0000"))
		if r.Method == http.MethodPost {
			attempt++
			contentType = "application/x-git-upload-pack-result"
			body = io.NopCloser(strings.NewReader("0000"))
			if attempt == 1 {
				body = failedClose{strings.NewReader("003d" + strings.Repeat("a", 40) + " refs/heads/main\n0000"), closeErr}
			}
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {contentType}}, Body: body, Request: r}, nil
	})
	s, err := Open(t.Context(), &http.Client{Transport: transport}, 1024, "https://example.com/repo")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListRefs(nil); !errors.Is(err, closeErr) {
		t.Fatalf("first list: %v", err)
	}
	if _, err := s.remote.Refs(); err == nil {
		t.Fatal("published listing after close failed")
	}
	if _, err := s.ListRefs(nil); err != nil {
		t.Fatalf("retry: %v", err)
	}
}
