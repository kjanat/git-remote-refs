package gitremoterefs

import (
	"errors"
	"io"
)

type batchObject = Object

func batchLimit(detail string) error { return &Error{Code: CodeLimitExceeded, Detail: detail} }

func invalidBatchID() error { return &Error{Code: CodeInvalidObjectID} }

func tagTarget(obj Object) (string, bool) {
	tag, ok := obj.(*Tag)
	if !ok {
		return "", false
	}
	return tag.Target, true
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
	return s.getObjects(oids)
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
	chains, err := s.peelMany(oids)
	if err != nil {
		return nil, err
	}
	result := make([]*Peeled, len(chains))
	for i, chain := range chains {
		result[i] = &Peeled{Chain: chain.Chain, Target: chain.Target}
	}
	return result, nil
}

// Only a decoder error can signal a verified incomplete pack.
func (b *objectBatch) fetchPack(s *Session, oids []string) (bool, error) {
	request, err := s.remote.fetchRequest(s.ctx, oids)
	if err != nil {
		return false, err
	}
	resp, err := s.send(request)
	if err != nil {
		return false, err
	}
	var fetched fetchedObjects
	var decodeErr error
	err = consumeResponse(s.ctx, resp, s.maxResponseBytes, func(body io.Reader) error {
		fetched, decodeErr = s.remote.acceptFetch(s.ctx, responseMetadata(resp), oids, body)
		return decodeErr
	})
	if err != nil {
		var failure *Error
		return errors.As(decodeErr, &failure) && failure.Code == CodeMissingObject && err == failure, err
	}
	for _, oid := range oids {
		if fetched[oid] == nil {
			return false, unexpected(fetched)
		}
	}
	for oid, obj := range fetched {
		if err := b.put(oid, obj); err != nil {
			return false, err
		}
	}
	return false, nil
}
