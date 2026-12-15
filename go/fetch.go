package gitremoterefs

import (
	"fmt"
	"strings"

	"github.com/kjanat/git-remote-refs/go/internal/kjanat/git-remote-refs/git"
)

const (
	maxTagChain = 16
	// Apply the decoder's count and size limits across all packs in a call.
	maxBatchObjects = 100_000
	maxBatchBytes   = 256 << 20
	// Each split adds two fetches. Share the budget across all peel rounds.
	maxBatchSplits = 8
)

type objectBatch struct {
	objects       map[string]Object
	retainedBytes int64
	splits        int
}

func (b *objectBatch) put(oid string, obj Object) error {
	existing, known := b.objects[oid]
	if existing != nil {
		return nil // An earlier pack already supplied this object.
	}
	if !known && len(b.objects) >= maxBatchObjects {
		return &Error{Code: CodeLimitExceeded, Detail: "batch object count"}
	}
	if obj != nil { // Pending wants reserve only an object slot.
		size := payloadBytes(obj)
		if size > maxBatchBytes-b.retainedBytes {
			return &Error{Code: CodeLimitExceeded, Detail: "batch object bytes"}
		}
		b.retainedBytes += size
	}
	b.objects[oid] = obj
	return nil
}

// Count variable-length data in the decoded object. The object count bounds
// fixed-size metadata and lookup keys independently.
func payloadBytes(obj Object) int64 {
	var size int64
	switch o := obj.(type) {
	case *Blob:
		size = int64(len(o.Data))
	case *Tree:
		for _, entry := range o.Entries {
			size += int64(len(entry.Name) + len(entry.OID))
		}
	case *Commit:
		size = int64(len(o.Tree) + len(o.Encoding) + len(o.Message) +
			len(o.Author.Name) + len(o.Author.Email) + len(o.Committer.Name) + len(o.Committer.Email))
		for _, parent := range o.Parents {
			size += int64(len(parent))
		}
	case *Tag:
		size = int64(len(o.Target) + len(o.Name) + len(o.Message))
		if o.Tagger != nil {
			size += int64(len(o.Tagger.Name) + len(o.Tagger.Email))
		}
	}
	return size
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
	batch := objectBatch{objects: make(map[string]Object)}
	if err := batch.fetch(s, oids); err != nil {
		return nil, err
	}
	result := make([]Object, len(oids))
	for i, oid := range oids {
		result[i] = batch.objects[strings.ToLower(oid)]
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
// error. Each round follows links in all packs verified so far and batches
// missing targets together. Chains share objects and the eight-split budget
// for recovering incomplete packs. No objects persist in the session.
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
	batch := objectBatch{objects: make(map[string]Object)}
	pending := oids
	for len(pending) > 0 {
		if err := batch.fetch(s, pending); err != nil {
			return nil, err
		}
		pending = nil
		for i, id := range next {
			if id == "" {
				continue
			}
			target, err := advanceChain(chains[i], id, batch.objects)
			if err != nil {
				return nil, err
			}
			next[i] = target
			if target != "" {
				pending = append(pending, target)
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

func (b *objectBatch) fetch(s *Session, ids []string) error {
	if len(ids) == 0 {
		return &Error{Code: CodeInvalidObjectID}
	}
	oids := make([]string, 0, min(len(ids), maxBatchObjects))
	for _, id := range ids {
		oid := strings.ToLower(id)
		if _, ok := b.objects[oid]; ok {
			continue
		}
		if err := b.put(oid, nil); err != nil {
			return err
		}
		oids = append(oids, oid)
	}
	return b.fetchInto(s, oids)
}

func (b *objectBatch) fetchInto(s *Session, oids []string) error {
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
			if b.splits >= maxBatchSplits {
				return &Error{Code: CodeLimitExceeded, Detail: "batch split limit"}
			}
			b.splits++
			mid := len(oids) / 2
			if err := b.fetchInto(s, oids[:mid]); err != nil {
				return err
			}
			return b.fetchInto(s, oids[mid:])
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
		if err := b.put(oids[i], obj); err != nil {
			return err
		}
	}
	for _, entry := range fetched.Objects {
		if b.objects[entry.F0] != nil {
			continue
		}
		obj, err := object(entry.F1)
		if err != nil {
			return err
		}
		if err := b.put(entry.F0, obj); err != nil {
			return err
		}
	}
	return nil
}
