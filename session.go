package gitremoterefs

import (
	"context"
	"errors"

	"github.com/kjanat/git-remote-refs/internal/gitprotocol"
	"github.com/kjanat/git-remote-refs/internal/smarthttpsession"
)

// Session holds one repository's capabilities. Only use it sequentially
// inside the WithSession callback.
type Session struct {
	ctx     context.Context
	session *smarthttpsession.Session
}

// WithSession discovers the repository once, calls work, then ends the
// session even if work fails. All operations use ctx. Separate sessions may
// run concurrently. Each v2 listing asks the server again. Legacy servers
// supply a single advertisement during discovery.
func (c *Client) WithSession(ctx context.Context, repository string, work func(*Session) error) error {
	if c.http == nil {
		return errors.New("git-remote-refs: nil HTTP client")
	}
	scope, cancel := context.WithCancel(ctx)
	defer cancel()
	session, err := smarthttpsession.Open(scope, c.http, c.maxResponseBytes, repository)
	if err != nil {
		return publicError(err)
	}
	return work(&Session{ctx: scope, session: session})
}

// ObjectFormat returns the negotiated repository hash format without sending
// a request or changing the active listing.
func (s *Session) ObjectFormat() (ObjectFormat, error) {
	format, err := s.session.ObjectFormat()
	if err != nil {
		return "", publicError(err)
	}
	return publicObjectFormat(format), nil
}

// Advertisement returns the refs supplied during legacy discovery, or nil
// on protocol v2. It never changes the active listing or sends a request.
func (s *Session) Advertisement() (*RefList, error) {
	advertisement, err := s.session.Advertisement()
	if err != nil {
		return nil, publicError(err)
	}
	list, present := advertisement.Get()
	if !present {
		return nil, nil
	}
	return publicRefList(list), nil
}

// Candidates lists the exact ref names Resolve checks for a short name.
// Combine the candidates for several names in a single ListRefs call.
func (s *Session) Candidates(name string) ([]string, error) {
	if err := s.ctx.Err(); err != nil {
		return nil, err
	}
	names, err := gitprotocol.CandidatesForName(name)
	if err != nil {
		return nil, publicError(err)
	}
	return names, nil
}

// ListRefs requests all the supplied prefixes in one listing.
func (s *Session) ListRefs(prefixes ...string) (*RefList, error) {
	list, err := s.session.ListRefs(prefixes)
	if err != nil {
		return nil, publicError(err)
	}
	return publicRefList(list), nil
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
	resolution, err := s.session.Resolve(name)
	if err != nil {
		return nil, publicError(err)
	}
	return publicResolution(resolution), nil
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

// GetObject fetches an exact OID without listing refs or following tags.
func (s *Session) GetObject(oid string) (Object, error) {
	objects, err := s.GetObjects(oid)
	if err != nil {
		return nil, err
	}
	return objects[0], nil
}

// GetObjects batches distinct OIDs and returns objects in input order.
// Duplicate IDs share an object. If a filtered pack omits a requested object,
// the client tries smaller batches up to eight splits per call. Errors fail
// the entire call. Use smaller inputs if a batch exceeds the split limit.
func (s *Session) GetObjects(oids ...string) ([]Object, error) {
	entries, err := s.session.GetObjects(oids)
	if err != nil {
		return nil, publicError(err)
	}
	converted := make(publicObjects, len(entries))
	objects := make([]Object, len(entries))
	for index, entry := range entries {
		objects[index] = converted.convert(entry)
	}
	return objects, nil
}

// Peel follows an OID to its first non-tag object.
func (s *Session) Peel(oid string) (*Peeled, error) {
	chains, err := s.PeelMany(oid)
	if err != nil {
		return nil, err
	}
	return chains[0], nil
}

// PeelMany returns a chain for each input OID in order, or no results on
// error. Each round follows links in all packs verified so far and batches
// missing targets together. Chains share objects and the eight-split budget
// for recovering incomplete packs. No objects persist in the session.
func (s *Session) PeelMany(oids ...string) ([]*Peeled, error) {
	chains, err := s.session.PeelMany(oids)
	if err != nil {
		return nil, publicError(err)
	}
	converted := make(publicObjects)
	peeled := make([]*Peeled, len(chains))
	for index, chain := range chains {
		result := &Peeled{Chain: make([]Object, len(chain.Chain)), Target: converted.convert(chain.Target)}
		for link, entry := range chain.Chain {
			result.Chain[link] = converted.convert(entry)
		}
		peeled[index] = result
	}
	return peeled, nil
}
