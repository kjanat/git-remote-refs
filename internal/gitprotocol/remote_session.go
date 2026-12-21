package gitprotocol

import (
	"context"
	"slices"
)

type listingSlot interface{ sealedListingSlot() }

type listingIdle struct{}

type listingPending struct {
	prefixes []string
}

type listingStale struct{}

func (listingIdle) sealedListingSlot()    {}
func (listingPending) sealedListingSlot() {}
func (listingStale) sealedListingSlot()   {}

type RemoteSession struct {
	remote    *Remote
	discovery Discovery
	list      OptionalValue[RefList]
	listing   listingSlot
}

func NewRemoteSession(url string) (*RemoteSession, error) {
	remote, err := NewRemote(url)
	if err != nil {
		return nil, err
	}
	return &RemoteSession{remote: remote, listing: listingIdle{}}, nil
}

func discoveryNotCompleted() *Error { return protocolViolation("discovery has not completed") }

func (session *RemoteSession) DiscoveryRequest() HTTPRequest {
	return session.remote.DiscoveryRequest()
}

func (session *RemoteSession) AcceptDiscovery(response HTTPResponse) error {
	session.list = OptionalValue[RefList]{}
	if _, pending := session.listing.(listingPending); pending {
		session.listing = listingStale{}
	}
	session.discovery = nil
	discovery, err := ParseDiscovery(response)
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
		session.list = SomeValue(restricted)
		return OptionalValue[HTTPRequest]{}, nil
	case ProtocolV2Discovery:
		if _, idle := session.listing.(listingIdle); !idle {
			return OptionalValue[HTTPRequest]{}, protocolViolation("a ref listing reply is still outstanding")
		}
		request, err := session.remote.LsRefsRequest(discovered.Capabilities, prefixes)
		if err != nil {
			return OptionalValue[HTTPRequest]{}, err
		}
		session.list = OptionalValue[RefList]{}
		session.listing = listingPending{prefixes: slices.Clone(prefixes)}
		return SomeValue(request), nil
	default:
		return OptionalValue[HTTPRequest]{}, discoveryNotCompleted()
	}
}

func (session *RemoteSession) AcceptList(response HTTPResponse) error {
	slot := session.listing
	session.listing = listingIdle{}
	capabilities, err := session.protocolV2Capabilities()
	if err != nil {
		return err
	}
	var prefixes []string
	switch current := slot.(type) {
	case listingPending:
		prefixes = current.prefixes
	case listingStale:
		return protocolViolation("ref listing predates rediscovery")
	default:
		return protocolViolation("no ref listing request is pending")
	}
	list, err := ParseLsRefs(capabilities, response, prefixes)
	if err != nil {
		return err
	}
	session.list = SomeValue(list)
	return nil
}

func (session *RemoteSession) Refs() (RefList, error) {
	list, completed := session.list.Get()
	if !completed {
		return RefList{}, discoveryNotCompleted()
	}
	return list, nil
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

func (session *RemoteSession) AcceptFetch(ctx context.Context, response HTTPResponse, oids []string) (Fetched, error) {
	wants, err := parseWantedObjectIDs(oids)
	if err != nil {
		return Fetched{}, err
	}
	capabilities, err := session.protocolV2Capabilities()
	if err != nil {
		return Fetched{}, err
	}
	return ParseFetch(ctx, capabilities, response, wants, DefaultLimits())
}

func CandidatesForName(name string) ([]string, error) {
	if _, isObjectID := ParseObjectID(name); !isObjectID {
		if err := CheckRefName(name); err != nil {
			return nil, err
		}
	}
	return Candidates(name), nil
}
