package gitremoterefs

import (
	"context"
	"fmt"
	"math"
	"net/http"

	"github.com/kjanat/git-remote-refs/internal/gitprotocol"
)

const defaultMaxResponseBytes = 264 << 20

// ClientOptions configures a Client.
type ClientOptions struct {
	// MaxResponseBytes limits the body size of each successful HTTP response. Zero selects 264 MiB.
	MaxResponseBytes int64
}

// Client runs independent Git operations concurrently. Use WithSession
// to share discovery across several operations on one repository.
type Client struct {
	maxResponseBytes int64
	http             *http.Client
}

// New creates a client with the default response limit. The caller retains ownership of httpClient.
func New(httpClient *http.Client) *Client {
	return &Client{http: httpClient, maxResponseBytes: defaultMaxResponseBytes}
}

// NewWithOptions creates a client. The caller retains ownership of httpClient.
func NewWithOptions(httpClient *http.Client, options ClientOptions) (*Client, error) {
	maxResponseBytes := options.MaxResponseBytes
	if maxResponseBytes == 0 {
		maxResponseBytes = defaultMaxResponseBytes
	}
	if maxResponseBytes < 0 || maxResponseBytes == math.MaxInt64 {
		return nil, fmt.Errorf("git-remote-refs: invalid MaxResponseBytes: %d", options.MaxResponseBytes)
	}
	return &Client{http: httpClient, maxResponseBytes: maxResponseBytes}, nil
}

func withRepository[T any](ctx context.Context, c *Client, repository string, work func(*Session) (T, error)) (T, error) {
	var result T
	err := c.WithSession(ctx, repository, func(s *Session) (err error) {
		result, err = work(s)
		return err
	})
	if err != nil {
		var zero T
		return zero, err
	}
	return result, nil
}

// ListRefs returns refs and unborn names matching any prefix. Omit prefixes to list all names.
func (c *Client) ListRefs(ctx context.Context, repository string, prefixes ...string) (*RefList, error) {
	return withRepository(ctx, c, repository, func(s *Session) (*RefList, error) { return s.ListRefs(prefixes...) })
}

// GetRef looks up an exact name such as HEAD or refs/heads/master. The boolean is false for missing or unborn refs.
func (c *Client) GetRef(ctx context.Context, repository, name string) (Ref, bool, error) {
	list, err := c.ListRefs(ctx, repository, name)
	if err != nil {
		return Ref{}, false, err
	}
	ref, ok := list.Refs[name]
	return ref, ok, nil
}

// Resolve checks a full object ID or applies Git’s candidate order. Use GetRef for exact lookup.
func (c *Client) Resolve(ctx context.Context, repository, name string) (Resolution, error) {
	return withRepository(ctx, c, repository, func(s *Session) (Resolution, error) { return s.Resolve(name) })
}

// ResolveObject resolves a name and fetches its exact object in one discovery session.
func (c *Client) ResolveObject(ctx context.Context, repository, name string) (*ResolvedObject, error) {
	return withRepository(ctx, c, repository, func(s *Session) (*ResolvedObject, error) { return s.ResolveObject(name) })
}

// GetObject fetches and verifies one full object ID. An annotated tag returns the tag object itself.
func (c *Client) GetObject(ctx context.Context, repository, oid string) (Object, error) {
	return withRepository(ctx, c, repository, func(s *Session) (Object, error) { return s.GetObject(oid) })
}

// GetObjects batches object requests after a single discovery.
// See Session.GetObjects for ordering and error semantics.
func (c *Client) GetObjects(ctx context.Context, repository string, oids ...string) ([]Object, error) {
	if len(oids) == 0 {
		return nil, &Error{Code: CodeInvalidObjectID}
	}
	return withRepository(ctx, c, repository, func(s *Session) ([]Object, error) { return s.GetObjects(oids...) })
}

// Peel follows annotated tags from a full object ID and returns the chain including its final target.
func (c *Client) Peel(ctx context.Context, repository, oid string) (*Peeled, error) {
	return withRepository(ctx, c, repository, func(s *Session) (*Peeled, error) { return s.Peel(oid) })
}

// PeelMany follows multiple tag chains together. See Session.PeelMany.
func (c *Client) PeelMany(ctx context.Context, repository string, oids ...string) ([]*Peeled, error) {
	if len(oids) == 0 {
		return nil, &Error{Code: CodeInvalidObjectID}
	}
	return withRepository(ctx, c, repository, func(s *Session) ([]*Peeled, error) { return s.PeelMany(oids...) })
}

// ParseAdvertisement reads a saved legacy discovery response body without sending an HTTP request.
func (c *Client) ParseAdvertisement(ctx context.Context, body []byte) (*RefList, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	list, err := gitprotocol.ParseAdvertisement(body)
	if err != nil {
		return nil, publicError(err)
	}
	return publicRefList(list), nil
}
