package gitprotocol

import "testing"

func TestAcceptsHTTPURLsAndTrimsTrailingSlashes(t *testing.T) {
	remote, err := NewRemote("HTTPS://github.com/denoland/setup-deno.git/")
	if err != nil {
		t.Fatal(err)
	}
	if remote.URL() != "HTTPS://github.com/denoland/setup-deno.git" {
		t.Fatalf("url = %q", remote.URL())
	}
	if got := remote.DiscoveryRequest().URL; got != "HTTPS://github.com/denoland/setup-deno.git/info/refs?service=git-upload-pack" {
		t.Fatalf("discovery url = %q", got)
	}
	local, err := NewRemote("http://localhost:8080/repo")
	if err != nil {
		t.Fatal(err)
	}
	if got := local.post(nil).URL; got != "http://localhost:8080/repo/git-upload-pack" {
		t.Fatalf("post url = %q", got)
	}
}

func TestRejectsOtherSchemesQueriesFragmentsAndWhitespace(t *testing.T) {
	for _, url := range []string{
		"ssh://github.com/a/b",
		"https://",
		"https:///path",
		"https://host/a?b",
		"https://host/a#b",
		"https://host/a b",
		"github.com/a/b",
		"httpſ://host/a",
	} {
		_, err := NewRemote(url)
		requireProtocolError(t, err, Error{Code: ErrorCodeInvalidURL})
	}
}

func TestMapsStatusAndContentType(t *testing.T) {
	response := func(status uint16, contentType OptionalValue[string]) HTTPResponse {
		return HTTPResponse{Status: status, ContentType: contentType, Body: []byte("x")}
	}
	body, err := successfulResponseBody(response(200, SomeValue("application/x-git-upload-pack-result; charset=x")), resultContentType)
	if err != nil || string(body) != "x" {
		t.Fatalf("body = %q, %v", body, err)
	}
	for _, tc := range []struct {
		response HTTPResponse
		want     Error
	}{
		{response(401, OptionalValue[string]{}), Error{Code: ErrorCodeAuthRequired, Status: 401}},
		{response(403, OptionalValue[string]{}), Error{Code: ErrorCodeAuthRequired, Status: 403}},
		{response(404, OptionalValue[string]{}), Error{Code: ErrorCodeNotFound, Status: 404}},
		{response(500, OptionalValue[string]{}), Error{Code: ErrorCodeHTTP, Status: 500}},
		{response(200, SomeValue("text/plain")), Error{Code: ErrorCodeNotSmartHTTP}},
		{response(200, OptionalValue[string]{}), Error{Code: ErrorCodeNotSmartHTTP}},
	} {
		_, err := successfulResponseBody(tc.response, resultContentType)
		requireProtocolError(t, err, tc.want)
	}
}
