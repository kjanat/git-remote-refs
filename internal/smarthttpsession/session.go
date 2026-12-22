package smarthttpsession

import (
	"bufio"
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
	if err := session.exchange(remote.DiscoveryRequest(), remote.ReadDiscovery); err != nil {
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
		// Publish the listing only once the transport has also closed successfully.
		candidate := *session.remote
		if err := session.exchange(pending, candidate.ReadList); err != nil {
			// A transport failure completes the pending listing without an HTTP reply.
			_ = session.remote.AcceptList(gitprotocol.HTTPResponse{})
			return gitprotocol.RefList{}, err
		}
		session.remote = &candidate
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

func (session *Session) exchange(request gitprotocol.HTTPRequest, decode func(gitprotocol.HTTPResponse, io.Reader) error) error {
	resp, err := session.send(request)
	if err != nil {
		return err
	}
	return consumeResponse(session.ctx, resp, session.maximumResponseBytes, func(body io.Reader) error {
		reader := bufio.NewReader(body)
		err := decode(responseMetadata(resp), reader)
		// Preserve transport and size-limit errors even if a malformed listing
		// failed before EOF. consumeResponse bounds this drain and records errors.
		if err != nil {
			if _, readErr := io.Copy(io.Discard, reader); readErr != nil {
				return readErr
			}
		}
		return err
	})
}

func (session *Session) GetObjects(ids []string) ([]*gitprotocol.IdentifiedObject, error) {
	return session.getObjects(ids)
}

func (session *Session) PeelMany(ids []string) ([]batchChain, error) { return session.peelMany(ids) }
