package gitremoterefs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/kjanat/git-remote-refs/go/internal/kjanat/git-remote-refs/git"
)

func candidates(ctx context.Context, g git.Git, name string) ([]string, error) {
	result, err := g.Candidates(ctx, name)
	if err != nil {
		return nil, err
	}
	switch r := result.(type) {
	case git.ResultListStringErrorOk:
		return r.Value, nil
	case git.ResultListStringErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(result)
}

// Session holds one repository's capabilities and one private component
// instance. Only use it sequentially inside the WithSession callback.
type Session struct {
	maxResponseBytes int64
	ctx              context.Context
	http             *http.Client
	git              git.Git
	remote           *git.RemoteHandle
}

// WithSession discovers the repository once, calls work, then releases the
// remote and component even if work fails. All operations use ctx. Separate
// sessions may run concurrently. Each v2 listing asks the server again.
// Legacy servers supply a single advertisement during discovery.
func (c *Client) WithSession(ctx context.Context, repository string, work func(*Session) error) error {
	if c.http == nil {
		return errors.New("git-remote-refs: nil HTTP client")
	}
	return c.with(ctx, func(g git.Git) (err error) {
		remote, err := newRemote(ctx, g, repository)
		if err != nil {
			return err
		}
		defer func() { err = errors.Join(err, remote.Drop(context.WithoutCancel(ctx))) }()
		scope, cancel := context.WithCancel(ctx)
		defer cancel()
		s := &Session{ctx: scope, http: c.http, git: g, remote: remote, maxResponseBytes: c.maxResponseBytes}
		if err := s.discover(); err != nil {
			return err
		}
		return work(s)
	})
}

func newRemote(ctx context.Context, g git.Git, repository string) (*git.RemoteHandle, error) {
	result, err := g.NewRemote(ctx, repository)
	if err != nil {
		return nil, err
	}
	switch r := result.(type) {
	case git.ResultRemoteErrorOk:
		return r.Value, nil
	case git.ResultRemoteErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(result)
}

func (s *Session) discover() error {
	request, err := s.remote.DiscoveryRequest(s.ctx)
	if err != nil {
		return err
	}
	response, err := s.exchange(request)
	if err != nil {
		return err
	}
	result, err := s.remote.AcceptDiscovery(s.ctx, response)
	if err != nil {
		return err
	}
	return unit(result)
}

// ObjectFormat returns the negotiated repository hash format without sending
// a request or changing the active listing.
func (s *Session) ObjectFormat() (ObjectFormat, error) {
	if err := s.ctx.Err(); err != nil {
		return "", err
	}
	result, err := s.remote.ObjectFormat(s.ctx)
	if err != nil {
		return "", err
	}
	switch r := result.(type) {
	case git.ResultObjectFormatErrorOk:
		switch r.Value {
		case git.ObjectFormatSha1:
			return SHA1, nil
		case git.ObjectFormatSha256:
			return SHA256, nil
		default:
			return "", &Error{Code: CodeUnsupportedObjectFormat, Detail: fmt.Sprintf("invalid object-format discriminant %d", r.Value)}
		}
	case git.ResultObjectFormatErrorErr:
		return "", failure(r.Value)
	}
	return "", unexpected(result)
}

// Advertisement returns the refs supplied during legacy discovery, or nil
// on protocol v2. It never changes the active listing or sends a request.
func (s *Session) Advertisement() (*RefList, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	result, err := s.remote.Advertisement(s.ctx)
	if err != nil {
		return nil, err
	}
	switch r := result.(type) {
	case git.ResultOptionRefListErrorOk:
		if !r.Value.IsSome {
			return nil, nil
		}
		return refList(r.Value.Value), nil
	case git.ResultOptionRefListErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(result)
}

// Candidates lists the exact ref names Resolve checks for a short name.
// Combine the candidates for several names in a single ListRefs call.
func (s *Session) Candidates(name string) ([]string, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	return candidates(s.ctx, s.git, name)
}

// ListRefs requests all the supplied prefixes in one listing.
func (s *Session) ListRefs(prefixes ...string) (*RefList, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	result, err := s.remote.ListRequest(s.ctx, prefixes)
	if err != nil {
		return nil, err
	}
	var request git.OptionRequest
	switch r := result.(type) {
	case git.ResultOptionRequestErrorOk:
		request = r.Value
	case git.ResultOptionRequestErrorErr:
		return nil, failure(r.Value)
	default:
		return nil, unexpected(result)
	}
	if request.IsSome {
		response, err := s.exchange(request.Value)
		if err != nil {
			// A transport failure completes the pending listing without an HTTP reply.
			_, finishErr := s.remote.AcceptList(context.WithoutCancel(s.ctx), git.Response{})
			return nil, errors.Join(err, finishErr)
		}
		accepted, err := s.remote.AcceptList(s.ctx, response)
		if err != nil {
			return nil, err
		}
		if err := unit(accepted); err != nil {
			return nil, err
		}
	}
	refs, err := s.remote.Refs(s.ctx)
	if err != nil {
		return nil, err
	}
	switch r := refs.(type) {
	case git.ResultRefListErrorOk:
		return refList(r.Value), nil
	case git.ResultRefListErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(refs)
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
	result, err := s.remote.Resolve(s.ctx, name)
	if err != nil {
		return nil, err
	}
	switch r := result.(type) {
	case git.ResultResolutionErrorOk:
		return resolve(r.Value)
	case git.ResultResolutionErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(result)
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

func (s *Session) exchange(request git.Request) (git.Response, error) {
	method := http.MethodGet
	if request.Method == git.MethodPost {
		method = http.MethodPost
	}
	var body io.Reader
	if len(request.Body) > 0 {
		body = bytes.NewReader(request.Body)
	}
	req, err := http.NewRequestWithContext(s.ctx, method, request.URL, body)
	if err != nil {
		return git.Response{}, err
	}
	for _, header := range request.Headers {
		req.Header.Set(header.F0, header.F1)
	}
	resp, err := s.http.Do(req)
	if err != nil {
		return git.Response{}, err
	}
	response := git.Response{Status: uint16(resp.StatusCode)}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		return response, nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, s.maxResponseBytes+1))
	closeErr := resp.Body.Close()
	if int64(len(data)) > s.maxResponseBytes {
		return git.Response{}, errors.Join(&Error{
			Code:   CodeLimitExceeded,
			Detail: fmt.Sprintf("HTTP response exceeds %d bytes", s.maxResponseBytes),
		}, err, closeErr)
	}
	if err := errors.Join(err, closeErr); err != nil {
		return git.Response{}, err
	}
	response.Body = data
	if contentType := resp.Header.Get("Content-Type"); contentType != "" {
		response.ContentType = git.SomeString(contentType)
	}
	return response, nil
}
