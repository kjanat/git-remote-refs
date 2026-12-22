package gitremoterefs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
)

// Session holds one repository's capabilities and one private component
// instance. Only use it sequentially inside the WithSession callback.
type Session struct {
	maxResponseBytes int64
	ctx              context.Context
	http             *http.Client
	backend          protocolBackend
	remote           protocolRemote
}

// WithSession discovers the repository once, calls work, then releases the
// remote and component even if work fails. All operations use ctx. Separate
// sessions may run concurrently. Each v2 listing asks the server again.
// Legacy servers supply a single advertisement during discovery.
func (c *Client) WithSession(ctx context.Context, repository string, work func(*Session) error) error {
	if c.http == nil {
		return errors.New("git-remote-refs: nil HTTP client")
	}
	return c.with(ctx, func(backend protocolBackend) (err error) {
		remote, err := backend.newRemote(ctx, repository)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, remote.drop(context.WithoutCancel(ctx))) }()
		scope, cancel := context.WithCancel(ctx)
		defer cancel()
		s := &Session{ctx: scope, http: c.http, backend: backend, remote: remote, maxResponseBytes: c.maxResponseBytes}
		if err := s.discover(); err != nil {
			return err
		}
		return work(s)
	})
}

func (s *Session) discover() error {
	request, err := s.remote.discoveryRequest(s.ctx)
	if err != nil {
		return err
	}
	response, err := s.exchange(request, s.remote.pushDiscovery)
	if err != nil {
		return err
	}
	return s.remote.acceptDiscovery(s.ctx, response)
}

// ObjectFormat returns the negotiated repository hash format without sending
// a request or changing the active listing.
func (s *Session) ObjectFormat() (ObjectFormat, error) {
	if err := s.ctx.Err(); err != nil {
		return "", err
	}
	return s.remote.objectFormat(s.ctx)
}

// Advertisement returns the refs supplied during legacy discovery, or nil
// on protocol v2. It never changes the active listing or sends a request.
func (s *Session) Advertisement() (*RefList, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	return s.remote.advertisement(s.ctx)
}

// Candidates lists the exact ref names Resolve checks for a short name.
// Combine the candidates for several names in a single ListRefs call.
func (s *Session) Candidates(name string) ([]string, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	return s.backend.candidates(s.ctx, name)
}

// ListRefs requests all the supplied prefixes in one listing.
func (s *Session) ListRefs(prefixes ...string) (*RefList, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	request, send, err := s.remote.listRequest(s.ctx, prefixes)
	if err != nil {
		return nil, err
	}
	if send {
		response, err := s.exchange(request, s.remote.pushList)
		if err != nil {
			// A transport failure completes the pending listing without an HTTP reply.
			finishErr := s.remote.completeListingAfterTransportFailure(context.WithoutCancel(s.ctx))
			return nil, errors.Join(err, finishErr)
		}
		if err := s.remote.acceptList(s.ctx, response); err != nil {
			return nil, err
		}
	}
	return s.remote.refs(s.ctx)
}

// GetRef lists the supplied prefix and selects the exact name.
func (s *Session) GetRef(name string) (Ref, bool, error) {
	list, err := s.ListRefs(name)
	if err != nil {
		return Ref{}, false, err
	}
	ref, ok := list.Refs[name]
	return ref, ok, nil
}

// Resolve lists candidates for name and applies Git's ref selection order.
func (s *Session) Resolve(name string) (Resolution, error) {
	names, err := s.Candidates(name)
	if err != nil {
		return nil, err
	}
	if _, err := s.ListRefs(names...); err != nil {
		return nil, err
	}
	return s.remote.resolve(s.ctx, name)
}

// ResolveObject reads the exact object advertised by the selected ref.
func (s *Session) ResolveObject(name string) (*ResolvedObject, error) {
	resolution, err := s.Resolve(name)
	if err != nil {
		return nil, err
	}
	resolved := &ResolvedObject{Resolution: resolution}
	var oid string
	switch match := resolution.(type) {
	case *RefMatch:
		oid = match.Ref.OID
	case *ObjectMatch:
		oid = match.OID
	default:
		return resolved, nil
	}
	resolved.Object, err = s.GetObject(oid)
	if err != nil {
		return nil, err
	}
	return resolved, nil
}

func (s *Session) send(request protocolRequest) (*http.Response, error) {
	var body io.Reader
	if len(request.body) > 0 {
		body = bytes.NewReader(request.body)
	}
	req, err := http.NewRequestWithContext(s.ctx, request.method, request.url, body)
	if err != nil {
		return nil, err
	}
	for _, header := range request.headers {
		req.Header.Set(header.name, header.value)
	}
	return s.http.Do(req)
}

func responseMetadata(resp *http.Response) protocolResponse {
	return protocolResponse{status: uint16(resp.StatusCode), contentType: resp.Header.Get("Content-Type")}
}

type componentWriter struct {
	ctx  context.Context
	push func(context.Context, []byte) error
}

func (w componentWriter) Write(chunk []byte) (int, error) {
	if err := w.push(w.ctx, chunk); err != nil {
		return 0, err
	}
	return len(chunk), nil
}

// Only commit the streamed response after the HTTP limit, EOF and close checks.
func (s *Session) exchange(request protocolRequest, push func(context.Context, []byte) error) (protocolResponse, error) {
	resp, err := s.send(request)
	if err != nil {
		return protocolResponse{}, err
	}
	err = consumeResponse(s.ctx, resp, s.maxResponseBytes, func(body io.Reader) error {
		_, err := io.CopyBuffer(componentWriter{s.ctx, push}, body, make([]byte, 64<<10))
		return err
	})
	return responseMetadata(resp), err
}
