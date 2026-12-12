package gitremoterefs

import (
	"fmt"
	"strings"

	"github.com/kjanat/git-remote-refs/go/internal/kjanat/git-remote-refs/git"
)

const maxTagChain = 16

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
// smaller batches recover it. Errors fail the entire call.
func (s *Session) GetObjects(oids ...string) ([]Object, error) {
	pack, err := s.fetch(oids)
	if err != nil {
		return nil, err
	}
	result := make([]Object, len(oids))
	for i, oid := range oids {
		result[i] = pack[strings.ToLower(oid)]
	}
	return result, nil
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
// error. It follows links already in the pack and batches any missing
// targets into one fetch per round. Chains may share underlying objects.
func (s *Session) PeelMany(oids ...string) ([]*Peeled, error) {
	if len(oids) == 0 {
		return nil, &Error{Code: CodeInvalidObjectID}
	}
	chains := make([]*Peeled, len(oids))
	next := make([]string, len(oids))
	for i, oid := range oids {
		chains[i] = &Peeled{}
		next[i] = strings.ToLower(oid)
	}
	pending := oids
	for len(pending) > 0 {
		pack, err := s.fetch(pending)
		if err != nil {
			return nil, err
		}
		pending = nil
		for i, id := range next {
			if id == "" {
				continue
			}
			next[i], err = advanceChain(chains[i], id, pack)
			if err != nil {
				return nil, err
			}
			if next[i] != "" {
				pending = append(pending, next[i])
			}
		}
	}
	return chains, nil
}

// advanceChain returns the next OID needed from the server, or "" when done.
func advanceChain(chain *Peeled, id string, pack map[string]Object) (string, error) {
	for {
		obj := pack[id]
		if obj == nil {
			return id, nil
		}
		chain.Chain = append(chain.Chain, obj)
		tag, ok := obj.(*Tag)
		if !ok {
			chain.Target = obj
			return "", nil
		}
		if len(chain.Chain) >= maxTagChain {
			return "", &Error{Code: CodeLimitExceeded, Detail: fmt.Sprintf("tag chain longer than %d objects", maxTagChain)}
		}
		id = tag.Target
	}
}

func (s *Session) fetch(ids []string) (map[string]Object, error) {
	if len(ids) == 0 {
		return nil, &Error{Code: CodeInvalidObjectID}
	}
	objects := make(map[string]Object, len(ids))
	oids := make([]string, 0, len(ids))
	for _, id := range ids {
		oid := strings.ToLower(id)
		if _, ok := objects[oid]; !ok {
			objects[oid] = nil
			oids = append(oids, oid)
		}
	}
	if err := s.fetchInto(oids, objects); err != nil {
		return nil, err
	}
	return objects, nil
}

func (s *Session) fetchInto(oids []string, objects map[string]Object) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	result, err := s.remote.FetchRequest(s.ctx, oids)
	if err != nil {
		return err
	}
	var request git.Request
	switch r := result.(type) {
	case git.ResultRequestErrorOk:
		request = r.Value
	case git.ResultRequestErrorErr:
		return failure(r.Value)
	default:
		return unexpected(result)
	}
	response, err := s.exchange(request)
	if err != nil {
		return err
	}
	accepted, err := s.remote.AcceptFetch(s.ctx, response, oids)
	if err != nil {
		return err
	}
	var fetched git.Fetched
	switch r := accepted.(type) {
	case git.ResultFetchedErrorOk:
		fetched = r.Value
	case git.ResultFetchedErrorErr:
		// Git's tree:0 filter can omit an explicit tree want when its
		// commit is also wanted. Split only incomplete, verified packs.
		// A rejected want, malformed pack or missing singleton is final.
		if _, missing := r.Value.(git.ErrorMissingObject); missing && len(oids) > 1 {
			mid := len(oids) / 2
			if err := s.fetchInto(oids[:mid], objects); err != nil {
				return err
			}
			return s.fetchInto(oids[mid:], objects)
		}
		return failure(r.Value)
	default:
		return unexpected(accepted)
	}
	if len(fetched.Wanted) != len(oids) {
		return unexpected(fetched)
	}
	for i, want := range fetched.Wanted {
		obj, err := object(want)
		if err != nil {
			return err
		}
		if obj.ObjectID() != oids[i] {
			return unexpected(want)
		}
		objects[oids[i]] = obj
	}
	for _, entry := range fetched.Objects {
		if objects[entry.F0] != nil {
			continue
		}
		if objects[entry.F0], err = object(entry.F1); err != nil {
			return err
		}
	}
	return nil
}
