package gitprotocol

import (
	"bytes"
	"context"
	"io"
	"slices"
)

type listingState uint8

const (
	listingIdle listingState = iota
	listingPending
	listingStale
)

type RemoteSession struct {
	remote    *Remote
	discovery Discovery
	list      *RefList
	listing   listingState
	prefixes  []string
}

func NewRemoteSession(url string) (*RemoteSession, error) {
	remote, err := NewRemote(url)
	if err != nil {
		return nil, err
	}
	return &RemoteSession{remote: remote}, nil
}

func discoveryNotCompleted() *Error { return protocolViolation("discovery has not completed") }

func (session *RemoteSession) DiscoveryRequest() HTTPRequest {
	return session.remote.DiscoveryRequest()
}

func (session *RemoteSession) AcceptDiscovery(response HTTPResponse) error {
	return session.ReadDiscovery(response, bytes.NewReader(response.Body))
}

func (session *RemoteSession) ReadDiscovery(response HTTPResponse, body io.Reader) error {
	session.list = nil
	if session.listing == listingPending {
		session.listing = listingStale
		session.prefixes = nil
	}
	session.discovery = nil
	if _, err := successfulResponseBody(response, advertisementContentType); err != nil {
		return err
	}
	discovery, err := parseDiscovery(&packetReader{src: body})
	if err != nil {
		return err
	}
	session.discovery = discovery
	return nil
}

func (session *RemoteSession) currentDiscovery() (Discovery, error) {
	if session.discovery == nil {
		return nil, discoveryNotCompleted()
	}
	return session.discovery, nil
}

func (session *RemoteSession) protocolV2Capabilities() (Capabilities, error) {
	discovery, err := session.currentDiscovery()
	if err != nil {
		return Capabilities{}, err
	}
	v2, ok := discovery.(ProtocolV2Discovery)
	if !ok {
		return Capabilities{}, unsupportedFeature("Git protocol v2")
	}
	return v2.Capabilities, nil
}

func (session *RemoteSession) ObjectFormat() (ObjectFormat, error) {
	discovery, err := session.currentDiscovery()
	if err != nil {
		return 0, err
	}
	return discovery.ObjectFormat(), nil
}

func (session *RemoteSession) Advertisement() (OptionalValue[RefList], error) {
	discovery, err := session.currentDiscovery()
	if err != nil {
		return OptionalValue[RefList]{}, err
	}
	if legacy, ok := discovery.(LegacyDiscovery); ok {
		return SomeValue(legacy.Advertisement), nil
	}
	return OptionalValue[RefList]{}, nil
}

func (session *RemoteSession) ListRequest(prefixes []string) (OptionalValue[HTTPRequest], error) {
	discovery, err := session.currentDiscovery()
	if err != nil {
		return OptionalValue[HTTPRequest]{}, err
	}
	switch discovered := discovery.(type) {
	case LegacyDiscovery:
		restricted, err := discovered.Advertisement.Restrict(prefixes)
		if err != nil {
			return OptionalValue[HTTPRequest]{}, err
		}
		session.list = &restricted
		return OptionalValue[HTTPRequest]{}, nil
	case ProtocolV2Discovery:
		if session.listing != listingIdle {
			return OptionalValue[HTTPRequest]{}, protocolViolation("a ref listing reply is still outstanding")
		}
		request, err := session.remote.LsRefsRequest(discovered.Capabilities, prefixes)
		if err != nil {
			return OptionalValue[HTTPRequest]{}, err
		}
		session.list = nil
		session.listing = listingPending
		session.prefixes = slices.Clone(prefixes)
		return SomeValue(request), nil
	default:
		return OptionalValue[HTTPRequest]{}, discoveryNotCompleted()
	}
}

func (session *RemoteSession) AcceptList(response HTTPResponse) error {
	return session.ReadList(response, bytes.NewReader(response.Body))
}

func (session *RemoteSession) ReadList(response HTTPResponse, body io.Reader) error {
	slot, prefixes := session.listing, session.prefixes
	session.listing, session.prefixes = listingIdle, nil
	capabilities, err := session.protocolV2Capabilities()
	if err != nil {
		return err
	}
	switch slot {
	case listingStale:
		return protocolViolation("ref listing predates rediscovery")
	case listingIdle:
		return protocolViolation("no ref listing request is pending")
	}
	if _, err := successfulResponseBody(response, resultContentType); err != nil {
		return err
	}
	list, err := parseRefs(capabilities.ObjectFormat(), &packetReader{src: body}, prefixes)
	if err != nil {
		return err
	}
	session.list = &list
	return nil
}

func (session *RemoteSession) Refs() (RefList, error) {
	if session.list == nil {
		return RefList{}, discoveryNotCompleted()
	}
	return *session.list, nil
}

func (session *RemoteSession) Resolve(name string) (Resolution, error) {
	list, err := session.Refs()
	if err != nil {
		return nil, err
	}
	return Resolve(list, name)
}

func parseWantedObjectIDs(oids []string) ([]ObjectID, error) {
	if len(oids) == 0 {
		return nil, errorWithCode(ErrorCodeInvalidObjectID)
	}
	wants := make([]ObjectID, len(oids))
	for index, text := range oids {
		id, ok := ParseObjectID(text)
		if !ok {
			return nil, errorWithCode(ErrorCodeInvalidObjectID)
		}
		wants[index] = id
	}
	return wants, nil
}

func (session *RemoteSession) FetchRequest(oids []string) (HTTPRequest, error) {
	wants, err := parseWantedObjectIDs(oids)
	if err != nil {
		return HTTPRequest{}, err
	}
	capabilities, err := session.protocolV2Capabilities()
	if err != nil {
		return HTTPRequest{}, err
	}
	return session.remote.FetchRequest(capabilities, wants)
}

// AcceptFetch consumes the response body. Sideband payloads compact into
// already-read bytes, so the write cursor never overtakes the packet reader.
func (session *RemoteSession) AcceptFetch(ctx context.Context, response HTTPResponse, oids []string) (Fetched, error) {
	wants, err := parseWantedObjectIDs(oids)
	if err != nil {
		return Fetched{}, err
	}
	capabilities, err := session.protocolV2Capabilities()
	if err != nil {
		return Fetched{}, err
	}
	return parseFetch(ctx, capabilities, response, wants, DefaultLimits(), response.Body[:0])
}

func CandidatesForName(name string) ([]string, error) {
	if _, isObjectID := ParseObjectID(name); !isObjectID {
		if err := CheckRefName(name); err != nil {
			return nil, err
		}
	}
	return Candidates(name), nil
}
