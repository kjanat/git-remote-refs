package smarthttpsession

import (
	"errors"
	"fmt"
	"strings"

	"github.com/kjanat/git-remote-refs/internal/gitprotocol"
)

const (
	MaximumTagChainLength = 16
	// The batch limits apply the pack decoder's count and size limits across all packs of one call.
	MaximumBatchObjectCount   = 100_000
	MaximumBatchRetainedBytes = 256 << 20
	// Each split adds two fetches, and all peel rounds of one call share the budget.
	MaximumBatchSplitCount = 8
)

type PeeledChain struct {
	Chain  []*gitprotocol.IdentifiedObject
	Target *gitprotocol.IdentifiedObject
}

type objectBatch struct {
	objects       map[string]*gitprotocol.IdentifiedObject
	retainedBytes int64
	splits        int
}

func newObjectBatch() *objectBatch {
	return &objectBatch{objects: make(map[string]*gitprotocol.IdentifiedObject)}
}

func (batch *objectBatch) put(oid string, object *gitprotocol.IdentifiedObject) error {
	existing, known := batch.objects[oid]
	if existing != nil {
		return nil
	}
	if !known && len(batch.objects) >= MaximumBatchObjectCount {
		return &gitprotocol.Error{Code: gitprotocol.ErrorCodeLimitExceeded, Detail: "batch object count"}
	}
	if object != nil {
		size := retainedPayloadBytes(object)
		if size > MaximumBatchRetainedBytes-batch.retainedBytes {
			return &gitprotocol.Error{Code: gitprotocol.ErrorCodeLimitExceeded, Detail: "batch object bytes"}
		}
		batch.retainedBytes += size
	}
	batch.objects[oid] = object
	return nil
}

// The object count bounds fixed-size metadata and lookup keys, so only variable-length data counts here.
func retainedPayloadBytes(entry *gitprotocol.IdentifiedObject) int64 {
	hexLength := int64(entry.ID.Format().HexLength())
	var size int64
	switch object := entry.Object.(type) {
	case *gitprotocol.Blob:
		size = int64(len(object.Data))
	case *gitprotocol.Tree:
		for _, treeEntry := range object.Entries {
			size += int64(len(treeEntry.Name)) + hexLength
		}
	case *gitprotocol.Commit:
		size = hexLength + int64(len(object.Message)+
			len(object.Author.Name)+len(object.Author.Email)+len(object.Committer.Name)+len(object.Committer.Email))
		if encoding, present := object.Encoding.Get(); present {
			size += int64(len(encoding))
		}
		size += hexLength * int64(len(object.Parents))
	case *gitprotocol.Tag:
		size = hexLength + int64(len(object.Name)+len(object.Message))
		if tagger, present := object.Tagger.Get(); present {
			size += int64(len(tagger.Name) + len(tagger.Email))
		}
	}
	return size
}

func (session *Session) GetObjects(oids []string) ([]*gitprotocol.IdentifiedObject, error) {
	batch := newObjectBatch()
	if err := batch.fetch(session, oids); err != nil {
		return nil, err
	}
	objects := make([]*gitprotocol.IdentifiedObject, len(oids))
	for index, oid := range oids {
		objects[index] = batch.objects[strings.ToLower(oid)]
	}
	return objects, nil
}

func (session *Session) PeelMany(oids []string) ([]PeeledChain, error) {
	if len(oids) == 0 {
		return nil, &gitprotocol.Error{Code: gitprotocol.ErrorCodeInvalidObjectID}
	}
	chains := make([]PeeledChain, len(oids))
	next := make([]string, len(oids))
	for index, oid := range oids {
		next[index] = strings.ToLower(oid)
	}
	batch := newObjectBatch()
	pending := oids
	for len(pending) > 0 {
		if err := batch.fetch(session, pending); err != nil {
			return nil, err
		}
		pending = nil
		for index, oid := range next {
			if oid == "" {
				continue
			}
			target, err := advanceChain(&chains[index], oid, batch.objects)
			if err != nil {
				return nil, err
			}
			next[index] = target
			if target != "" {
				pending = append(pending, target)
			}
		}
	}
	return chains, nil
}

func advanceChain(chain *PeeledChain, oid string, objects map[string]*gitprotocol.IdentifiedObject) (string, error) {
	for {
		entry := objects[oid]
		if entry == nil {
			return oid, nil
		}
		chain.Chain = append(chain.Chain, entry)
		tag, isTag := entry.Object.(*gitprotocol.Tag)
		if !isTag {
			chain.Target = entry
			return "", nil
		}
		if len(chain.Chain) >= MaximumTagChainLength {
			return "", &gitprotocol.Error{
				Code:   gitprotocol.ErrorCodeLimitExceeded,
				Detail: fmt.Sprintf("tag chain longer than %d objects", MaximumTagChainLength),
			}
		}
		oid = tag.Target.String()
	}
}

func (batch *objectBatch) fetch(session *Session, requested []string) error {
	if len(requested) == 0 {
		return &gitprotocol.Error{Code: gitprotocol.ErrorCodeInvalidObjectID}
	}
	oids := make([]string, 0, min(len(requested), MaximumBatchObjectCount))
	for _, text := range requested {
		oid := strings.ToLower(text)
		if _, reserved := batch.objects[oid]; reserved {
			continue
		}
		if err := batch.put(oid, nil); err != nil {
			return err
		}
		oids = append(oids, oid)
	}
	return batch.fetchInto(session, oids)
}

func (batch *objectBatch) fetchInto(session *Session, oids []string) error {
	if err := session.ctx.Err(); err != nil {
		return err
	}
	request, err := session.remote.FetchRequest(oids)
	if err != nil {
		return err
	}
	response, err := session.exchange(request)
	if err != nil {
		return err
	}
	fetched, err := session.remote.AcceptFetch(session.ctx, response, oids)
	var failure *gitprotocol.Error
	if errors.As(err, &failure) && failure.Code == gitprotocol.ErrorCodeMissingObject && len(oids) > 1 {
		// Git's tree:0 filter can omit an explicit tree want when its commit is also wanted.
		if batch.splits >= MaximumBatchSplitCount {
			return &gitprotocol.Error{Code: gitprotocol.ErrorCodeLimitExceeded, Detail: "batch split limit"}
		}
		batch.splits++
		middle := len(oids) / 2
		if err := batch.fetchInto(session, oids[:middle]); err != nil {
			return err
		}
		return batch.fetchInto(session, oids[middle:])
	}
	if err != nil {
		return err
	}
	if len(fetched.Wanted) != len(oids) {
		return fmt.Errorf("git-remote-refs: fetch returned %d wanted objects for %d wants", len(fetched.Wanted), len(oids))
	}
	// Each kept entry is a copy, so the fetched slices and the skipped duplicates in them become garbage.
	for index, wanted := range fetched.Wanted {
		if wanted.ID.String() != oids[index] {
			return fmt.Errorf("git-remote-refs: fetch returned %s for want %s", wanted.ID, oids[index])
		}
		if err := batch.put(oids[index], &wanted); err != nil {
			return err
		}
	}
	for _, extra := range fetched.Objects {
		oid := extra.ID.String()
		if batch.objects[oid] != nil {
			continue
		}
		if err := batch.put(oid, &extra); err != nil {
			return err
		}
	}
	return nil
}
