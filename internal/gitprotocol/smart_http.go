package gitprotocol

import "strings"

const (
	advertisementContentType = "application/x-git-upload-pack-advertisement"
	requestContentType       = "application/x-git-upload-pack-request"
	resultContentType        = "application/x-git-upload-pack-result"
)

type HTTPMethod uint8

const (
	HTTPMethodGet HTTPMethod = iota
	HTTPMethodPost
)

func (method HTTPMethod) String() string {
	if method == HTTPMethodPost {
		return "POST"
	}
	return "GET"
}

type HTTPHeader struct {
	Name  string
	Value string
}

type HTTPRequest struct {
	Method  HTTPMethod
	URL     string
	Headers []HTTPHeader
	Body    []byte
}

type HTTPResponse struct {
	Status      uint16
	ContentType OptionalValue[string]
	Body        []byte
}

type Remote struct {
	url string
}

func NewRemote(url string) (*Remote, error) {
	rest, ok := stripSchemeIgnoringASCIICase(url, "https://")
	if !ok {
		rest, ok = stripSchemeIgnoringASCIICase(url, "http://")
	}
	if !ok || rest == "" || strings.HasPrefix(rest, "/") {
		return nil, errorWithCode(ErrorCodeInvalidURL)
	}
	for index := range len(url) {
		if isForbiddenURLByte(url[index]) {
			return nil, errorWithCode(ErrorCodeInvalidURL)
		}
	}
	return &Remote{url: strings.TrimRight(url, "/")}, nil
}

func isForbiddenURLByte(character byte) bool {
	return character <= ' ' || character == 0x7f || character == '?' || character == '#'
}

func stripSchemeIgnoringASCIICase(url, scheme string) (string, bool) {
	if len(url) < len(scheme) || !equalIgnoringASCIICase(url[:len(scheme)], scheme) {
		return "", false
	}
	return url[len(scheme):], true
}

func equalIgnoringASCIICase(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range len(left) {
		if lowerASCII(left[index]) != lowerASCII(right[index]) {
			return false
		}
	}
	return true
}

func lowerASCII(character byte) byte {
	if character >= 'A' && character <= 'Z' {
		return character + 'a' - 'A'
	}
	return character
}

func (remote *Remote) URL() string { return remote.url }

func (remote *Remote) DiscoveryRequest() HTTPRequest {
	return HTTPRequest{
		Method: HTTPMethodGet,
		URL:    remote.url + "/info/refs?service=git-upload-pack",
		Headers: []HTTPHeader{
			{Name: "Accept", Value: advertisementContentType},
			{Name: "Git-Protocol", Value: "version=2"},
		},
	}
}

func (remote *Remote) post(body []byte) HTTPRequest {
	return HTTPRequest{
		Method: HTTPMethodPost,
		URL:    remote.url + "/git-upload-pack",
		Headers: []HTTPHeader{
			{Name: "Content-Type", Value: requestContentType},
			{Name: "Accept", Value: resultContentType},
			{Name: "Git-Protocol", Value: "version=2"},
		},
		Body: body,
	}
}

func successfulResponseBody(response HTTPResponse, expectedContentType string) ([]byte, error) {
	if response.Status < 200 || response.Status > 299 {
		return nil, httpStatusFailure(response.Status)
	}
	contentType, present := response.ContentType.Get()
	if !present {
		return nil, errorWithCode(ErrorCodeNotSmartHTTP)
	}
	mediaType, _, _ := strings.Cut(contentType, ";")
	if !equalIgnoringASCIICase(strings.TrimSpace(mediaType), expectedContentType) {
		return nil, errorWithCode(ErrorCodeNotSmartHTTP)
	}
	return response.Body, nil
}
