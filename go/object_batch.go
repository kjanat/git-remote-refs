// Code generated from ../internal/smarthttpsession/object_batch.go by sync-shared.sh; DO NOT EDIT.

package gitremoterefs

import (
	"fmt"
	"strings"
)

const (
	maxTagChain = 16
	// The batch limits apply the pack decoder's count and size limits across all packs of one call.
	maxBatchObjects = 100_000
	maxBatchBytes   = 256 << 20
	// Each split adds two fetches, and all peel rounds of one call share the budget.
	maxBatchSplits = 8
)

type batchChain struct {
	Chain  []batchObject
	Target batchObject
}

type objectBatch struct {
	objects       map[string]batchObject
	retainedBytes int64
	splits        int
}

func newObjectBatch() *objectBatch {
	return &objectBatch{objects: make(map[string]batchObject)}
}

func (batch *objectBatch) put(oid string, object batchObject) error {
	existing, known := batch.objects[oid]
	if existing != nil {
		return nil
	}
	if !known && len(batch.objects) >= maxBatchObjects {
		return batchLimit("batch object count")
	}
	if object != nil {
		size := payloadBytes(object)
		if size > maxBatchBytes-batch.retainedBytes {
			return batchLimit("batch object bytes")
		}
		batch.retainedBytes += size
	}
	batch.objects[oid] = object
	return nil
}

func (session *Session) getObjects(oids []string) ([]batchObject, error) {
	batch := newObjectBatch()
	if err := batch.fetch(session, oids); err != nil {
		return nil, err
	}
	objects := make([]batchObject, len(oids))
	for index, oid := range oids {
		objects[index] = batch.objects[strings.ToLower(oid)]
	}
	return objects, nil
}

func (session *Session) peelMany(oids []string) ([]batchChain, error) {
	if len(oids) == 0 {
		return nil, invalidBatchID()
	}
	chains := make([]batchChain, len(oids))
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

func advanceChain(chain *batchChain, oid string, objects map[string]batchObject) (string, error) {
	for {
		entry := objects[oid]
		if entry == nil {
			return oid, nil
		}
		chain.Chain = append(chain.Chain, entry)
		target, isTag := tagTarget(entry)
		if !isTag {
			chain.Target = entry
			return "", nil
		}
		if len(chain.Chain) >= maxTagChain {
			return "", batchLimit(fmt.Sprintf("tag chain longer than %d objects", maxTagChain))
		}
		oid = target
	}
}

func (batch *objectBatch) fetch(session *Session, requested []string) error {
	if len(requested) == 0 {
		return invalidBatchID()
	}
	oids := make([]string, 0, min(len(requested), maxBatchObjects))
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
	incomplete, err := batch.fetchPack(session, oids)
	if incomplete && len(oids) > 1 {
		// Git's tree:0 filter can omit an explicit tree want when its commit is also wanted.
		if batch.splits >= maxBatchSplits {
			return batchLimit("batch split limit")
		}
		batch.splits++
		middle := len(oids) / 2
		if err := batch.fetchInto(session, oids[:middle]); err != nil {
			return err
		}
		return batch.fetchInto(session, oids[middle:])
	}
	return err
}
