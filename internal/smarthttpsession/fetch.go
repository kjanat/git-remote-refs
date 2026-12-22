package smarthttpsession

import (
	"errors"
	"fmt"
	"io"

	"github.com/kjanat/git-remote-refs/internal/gitprotocol"
)

type batchObject = *gitprotocol.IdentifiedObject

func batchLimit(detail string) error {
	return &gitprotocol.Error{Code: gitprotocol.ErrorCodeLimitExceeded, Detail: detail}
}

func invalidBatchID() error { return &gitprotocol.Error{Code: gitprotocol.ErrorCodeInvalidObjectID} }

func tagTarget(entry batchObject) (string, bool) {
	tag, ok := entry.Object.(*gitprotocol.Tag)
	if !ok {
		return "", false
	}
	return tag.Target.String(), true
}

// The object count bounds fixed-size metadata and lookup keys, so only variable-length data counts here.
func payloadBytes(entry *gitprotocol.IdentifiedObject) int64 {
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

func (batch *objectBatch) fetchPack(session *Session, oids []string) (bool, error) {
	request, err := session.remote.FetchRequest(oids)
	if err != nil {
		return false, err
	}
	resp, err := session.send(request)
	if err != nil {
		return false, err
	}
	var fetched gitprotocol.Fetched
	var decodeErr error
	err = consumeResponse(session.ctx, resp, session.maximumResponseBytes, func(body io.Reader) error {
		fetched, decodeErr = session.remote.ReadFetch(session.ctx, responseMetadata(resp), oids, body)
		return decodeErr
	})
	if err != nil {
		var failure *gitprotocol.Error
		return errors.As(decodeErr, &failure) && failure.Code == gitprotocol.ErrorCodeMissingObject && err == failure, err
	}
	if len(fetched.Wanted) != len(oids) {
		return false, fmt.Errorf("git-remote-refs: fetch returned %d wanted objects for %d wants", len(fetched.Wanted), len(oids))
	}
	// Each kept entry is a copy, so the fetched slices and the skipped duplicates in them become garbage.
	for index, wanted := range fetched.Wanted {
		if wanted.ID.String() != oids[index] {
			return false, fmt.Errorf("git-remote-refs: fetch returned %s for want %s", wanted.ID, oids[index])
		}
		if err := batch.put(oids[index], &wanted); err != nil {
			return false, err
		}
	}
	for _, extra := range fetched.Objects {
		oid := extra.ID.String()
		if batch.objects[oid] != nil {
			continue
		}
		if err := batch.put(oid, &extra); err != nil {
			return false, err
		}
	}
	return false, nil
}
