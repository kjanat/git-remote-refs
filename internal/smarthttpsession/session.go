package smarthttpsession

import (
	"bytes"
	"context"
	"io"
	"net/http"

	"github.com/kjanat/git-remote-refs/internal/gitprotocol"
)

type Session struct {
	ctx                  context.Context
	httpClient           *http.Client
	maximumResponseBytes int64
	remote               *gitprotocol.RemoteSession
}

func Open(ctx context.Context, httpClient *http.Client, maximumResponseBytes int64, repositoryURL string) (*Session, error) {
	remote, err := gitprotocol.NewRemoteSession(repositoryURL)
	if err != nil {
		return nil, err
	}
	session := &Session{ctx: ctx, httpClient: httpClient, maximumResponseBytes: maximumResponseBytes, remote: remote}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	response, err := session.exchange(remote.DiscoveryRequest())
	if err != nil {
		return nil, err
	}
	if err := remote.AcceptDiscovery(response); err != nil {
		return nil, err
	}
	return session, nil
}

func (session *Session) ObjectFormat() (gitprotocol.ObjectFormat, error) {
	if err := session.ctx.Err(); err != nil {
		return 0, err
	}
	return session.remote.ObjectFormat()
}

func (session *Session) Advertisement() (gitprotocol.OptionalValue[gitprotocol.RefList], error) {
	if err := session.ctx.Err(); err != nil {
		return gitprotocol.OptionalValue[gitprotocol.RefList]{}, err
	}
	return session.remote.Advertisement()
}

func (session *Session) ListRefs(prefixes []string) (gitprotocol.RefList, error) {
	if err := session.ctx.Err(); err != nil {
		return gitprotocol.RefList{}, err
	}
	request, err := session.remote.ListRequest(prefixes)
	if err != nil {
		return gitprotocol.RefList{}, err
	}
	if pending, send := request.Get(); send {
		response, err := session.exchange(pending)
		if err != nil {
			// A transport failure completes the pending listing without an HTTP reply.
			_ = session.remote.AcceptList(gitprotocol.HTTPResponse{})
			return gitprotocol.RefList{}, err
		}
		if err := session.remote.AcceptList(response); err != nil {
			return gitprotocol.RefList{}, err
		}
	}
	return session.remote.Refs()
}

func (session *Session) Resolve(name string) (gitprotocol.Resolution, error) {
	if err := session.ctx.Err(); err != nil {
		return nil, err
	}
	candidates, err := gitprotocol.CandidatesForName(name)
	if err != nil {
		return nil, err
	}
	if _, err := session.ListRefs(candidates); err != nil {
		return nil, err
	}
	return session.remote.Resolve(name)
}

func (session *Session) send(request gitprotocol.HTTPRequest) (*http.Response, error) {
	var body io.Reader
	if len(request.Body) > 0 {
		body = bytes.NewReader(request.Body)
	}
	httpRequest, err := http.NewRequestWithContext(session.ctx, request.Method.String(), request.URL, body)
	if err != nil {
		return nil, err
	}
	for _, header := range request.Headers {
		httpRequest.Header.Set(header.Name, header.Value)
	}
	return session.httpClient.Do(httpRequest)
}

func responseMetadata(resp *http.Response) gitprotocol.HTTPResponse {
	response := gitprotocol.HTTPResponse{Status: uint16(resp.StatusCode)}
	if t := resp.Header.Get("Content-Type"); t != "" {
		response.ContentType = gitprotocol.SomeValue(t)
	}
	return response
}

func (session *Session) exchange(request gitprotocol.HTTPRequest) (gitprotocol.HTTPResponse, error) {
	resp, err := session.send(request)
	if err != nil {
		return gitprotocol.HTTPResponse{}, err
	}
	response := responseMetadata(resp)
	err = consumeResponse(session.ctx, resp, session.maximumResponseBytes, func(body io.Reader) error {
		var readErr error
		response.Body, readErr = io.ReadAll(body)
		return readErr
	})
	return response, err
}

func (session *Session) GetObjects(ids []string) ([]*gitprotocol.IdentifiedObject, error) {
	return session.getObjects(ids)
}

func (session *Session) PeelMany(ids []string) ([]batchChain, error) { return session.peelMany(ids) }
