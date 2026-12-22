package smarthttpsession

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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

func (session *Session) exchange(request gitprotocol.HTTPRequest) (gitprotocol.HTTPResponse, error) {
	var body io.Reader
	if len(request.Body) > 0 {
		body = bytes.NewReader(request.Body)
	}
	httpRequest, err := http.NewRequestWithContext(session.ctx, request.Method.String(), request.URL, body)
	if err != nil {
		return gitprotocol.HTTPResponse{}, err
	}
	for _, header := range request.Headers {
		httpRequest.Header.Set(header.Name, header.Value)
	}
	httpResponse, err := session.httpClient.Do(httpRequest)
	if err != nil {
		return gitprotocol.HTTPResponse{}, err
	}
	response := gitprotocol.HTTPResponse{Status: uint16(httpResponse.StatusCode)}
	if httpResponse.StatusCode < 200 || httpResponse.StatusCode >= 300 {
		_ = httpResponse.Body.Close()
		return response, nil
	}
	data, err := io.ReadAll(io.LimitReader(httpResponse.Body, session.maximumResponseBytes+1))
	closeErr := httpResponse.Body.Close()
	if int64(len(data)) > session.maximumResponseBytes {
		return gitprotocol.HTTPResponse{}, errors.Join(&gitprotocol.Error{
			Code:   gitprotocol.ErrorCodeLimitExceeded,
			Detail: fmt.Sprintf("HTTP response exceeds %d bytes", session.maximumResponseBytes),
		}, err, closeErr)
	}
	if err := errors.Join(err, closeErr); err != nil {
		return gitprotocol.HTTPResponse{}, err
	}
	response.Body = data
	if contentType := httpResponse.Header.Get("Content-Type"); contentType != "" {
		response.ContentType = gitprotocol.SomeValue(contentType)
	}
	return response, nil
}

func (session *Session) GetObjects(ids []string) ([]*gitprotocol.IdentifiedObject, error) {
	return session.getObjects(ids)
}

func (session *Session) PeelMany(ids []string) ([]batchChain, error) { return session.peelMany(ids) }
