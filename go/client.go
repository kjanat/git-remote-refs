package gitremoterefs

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/kjanat/git-remote-refs/go/internal/kjanat/git-remote-refs/git"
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
	runtime          *Runtime
	ownsRuntime      bool
	closed           atomic.Bool
}

// New creates a client with its own runtime and the default response limit.
func New(ctx context.Context, httpClient *http.Client) (*Client, error) {
	return NewWithOptions(ctx, httpClient, ClientOptions{})
}

// NewWithOptions creates a client with its own runtime.
func NewWithOptions(ctx context.Context, httpClient *http.Client, options ClientOptions) (*Client, error) {
	c, err := newClient(httpClient, options)
	if err != nil {
		return nil, err
	}
	c.runtime, err = NewRuntime(ctx)
	if err != nil {
		return nil, err
	}
	c.ownsRuntime = true
	return c, nil
}

func newClient(httpClient *http.Client, options ClientOptions) (*Client, error) {
	maxResponseBytes := options.MaxResponseBytes
	if maxResponseBytes == 0 {
		maxResponseBytes = defaultMaxResponseBytes
	}
	if maxResponseBytes < 0 || maxResponseBytes == math.MaxInt64 {
		return nil, fmt.Errorf("git-remote-refs: invalid MaxResponseBytes: %d", options.MaxResponseBytes)
	}
	return &Client{http: httpClient, maxResponseBytes: maxResponseBytes}, nil
}

// Close releases a private runtime. Clients made by Runtime.NewClient
// only stop accepting new calls. Finish outstanding operations first.
func (c *Client) Close(ctx context.Context) error {
	if c.closed.Swap(true) || !c.ownsRuntime {
		return nil
	}
	return c.runtime.Close(ctx)
}

func (c *Client) with(ctx context.Context, work func(git.Git) error) error {
	if c.closed.Load() {
		return errClosed
	}
	return c.runtime.with(ctx, work)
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
	var list *RefList
	err := c.with(ctx, func(g git.Git) error {
		result, err := g.ParseAdvertisement(ctx, body)
		if err != nil {
			return err
		}
		switch r := result.(type) {
		case git.ResultRefListErrorOk:
			list = refList(r.Value)
			return nil
		case git.ResultRefListErrorErr:
			return failure(r.Value)
		}
		return unexpected(result)
	})
	return list, err
}

func unit(result git.Result_Error) error {
	switch r := result.(type) {
	case git.Result_ErrorOk:
		return nil
	case git.Result_ErrorErr:
		return failure(r.Value)
	}
	return unexpected(result)
}

func unexpected(value any) error {
	return fmt.Errorf("git-remote-refs: unexpected component value %T", value)
}

func failure(value git.Error) error {
	switch e := value.(type) {
	case git.ErrorInvalidURL:
		return &Error{Code: CodeInvalidURL}
	case git.ErrorInvalidRefName:
		return &Error{Code: CodeInvalidRefName}
	case git.ErrorInvalidPrefix:
		return &Error{Code: CodeInvalidPrefix}
	case git.ErrorInvalidObjectID:
		return &Error{Code: CodeInvalidObjectID}
	case git.ErrorAuthRequired:
		return &Error{Code: CodeAuthRequired, Status: int(e.Value)}
	case git.ErrorNotFound:
		return &Error{Code: CodeNotFound, Status: http.StatusNotFound}
	case git.ErrorHTTP:
		return &Error{Code: CodeHTTP, Status: int(e.Value)}
	case git.ErrorNotSmartHTTP:
		return &Error{Code: CodeNotSmartHTTP}
	case git.ErrorProtocol:
		return &Error{Code: CodeProtocol, Detail: e.Value}
	case git.ErrorRemote:
		return &Error{Code: CodeRemote, Detail: e.Value}
	case git.ErrorUnsupportedObjectFormat:
		return &Error{Code: CodeUnsupportedObjectFormat}
	case git.ErrorUnsupportedFeature:
		return &Error{Code: CodeUnsupportedFeature, Detail: e.Value}
	case git.ErrorChecksumMismatch:
		return &Error{Code: CodeChecksumMismatch}
	case git.ErrorLimitExceeded:
		return &Error{Code: CodeLimitExceeded, Detail: e.Value}
	case git.ErrorMissingObject:
		return &Error{Code: CodeMissingObject, Detail: e.Value}
	}
	return unexpected(value)
}

func optional(value git.OptionString) string {
	if value.IsSome {
		return value.Value
	}
	return ""
}

func text(value string, raw git.OptionListU8) string {
	if raw.IsSome {
		return string(raw.Value)
	}
	return value
}

func ref(value git.GitRef) Ref {
	return Ref{OID: value.Oid, Peeled: optional(value.Peeled), SymrefTarget: optional(value.SymrefTarget)}
}

func refList(value git.RefList) *RefList {
	list := &RefList{
		ObjectFormat: ObjectFormat(value.ObjectFormat.String()),
		Refs:         make(map[string]Ref, len(value.Refs)),
		Unborn:       make(map[string]string, len(value.Unborn)),
	}
	for _, entry := range value.Refs {
		list.Refs[entry.F0] = ref(entry.F1)
	}
	for _, entry := range value.Unborn {
		list.Unborn[entry.F0] = entry.F1
	}
	if value.Prefixes.IsSome {
		list.Prefixes = value.Prefixes.Value
	}
	return list
}

func resolve(value git.Resolution) (Resolution, error) {
	switch r := value.(type) {
	case git.ResolutionFoundRef:
		return &RefMatch{Name: r.Value.Name, Ref: ref(r.Value.Target), Others: r.Value.Others}, nil
	case git.ResolutionFoundObject:
		return &ObjectMatch{OID: r.Value.Oid, Refs: r.Value.Refs}, nil
	case git.ResolutionNotFound:
		return &NotFound{}, nil
	case git.ResolutionIncomplete:
		return &Incomplete{Missing: r.Value}, nil
	}
	return nil, unexpected(value)
}

func signature(value git.Signature) Signature {
	zone := time.FixedZone("", int(value.OffsetMinutes)*60)
	return Signature{
		Name:  text(value.Name, value.NameBytes),
		Email: text(value.Email, value.EmailBytes),
		When:  time.Unix(value.Time, 0).In(zone),
	}
}

func kind(value git.ObjectKind) Kind {
	return Kind(value.String())
}

func object(value git.GitObject) (Object, error) {
	switch o := value.(type) {
	case git.GitObjectCommit:
		return &Commit{
			OID:       o.Value.Oid,
			Tree:      o.Value.Tree,
			Parents:   o.Value.Parents,
			Author:    signature(o.Value.Author),
			Committer: signature(o.Value.Committer),
			Encoding:  optional(o.Value.Encoding),
			Message:   text(o.Value.Message, o.Value.MessageBytes),
		}, nil
	case git.GitObjectTag:
		tag := &Tag{
			OID:        o.Value.Oid,
			Target:     o.Value.Target,
			TargetKind: kind(o.Value.TargetKind),
			Name:       text(o.Value.Name, o.Value.NameBytes),
			Message:    text(o.Value.Message, o.Value.MessageBytes),
		}
		if o.Value.Tagger.IsSome {
			tagger := signature(o.Value.Tagger.Value)
			tag.Tagger = &tagger
		}
		return tag, nil
	case git.GitObjectTree:
		entries := make([]TreeEntry, len(o.Value.Entries))
		for i, entry := range o.Value.Entries {
			entries[i] = TreeEntry{Mode: entry.Mode, Name: text(entry.Name, entry.NameBytes), OID: entry.Oid}
		}
		return &Tree{OID: o.Value.Oid, Entries: entries}, nil
	case git.GitObjectBlob:
		return &Blob{OID: o.Value.Oid, Data: o.Value.Data}, nil
	}
	return nil, unexpected(value)
}
