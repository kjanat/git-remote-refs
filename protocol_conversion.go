package gitremoterefs

import (
	"errors"
	"time"

	"github.com/kjanat/git-remote-refs/internal/gitprotocol"
)

func publicError(err error) error {
	var protocolError *gitprotocol.Error
	if errors.As(err, &protocolError) {
		converted := &Error{Code: Code(protocolError.Code), Status: int(protocolError.Status), Detail: protocolError.Detail}
		if protocolError == err {
			return converted
		}
		return errors.Join(append([]error{converted}, nonProtocolErrors(err)...)...)
	}
	return err
}

func nonProtocolErrors(err error) []error {
	joined, isJoined := err.(interface{ Unwrap() []error })
	if !isJoined {
		return nil
	}
	var others []error
	for _, member := range joined.Unwrap() {
		var protocolError *gitprotocol.Error
		if !errors.As(member, &protocolError) {
			others = append(others, member)
		}
	}
	return others
}

func publicObjectFormat(format gitprotocol.ObjectFormat) ObjectFormat {
	if format == gitprotocol.ObjectFormatSHA256 {
		return SHA256
	}
	return SHA1
}

func clonedStrings(values []string) []string {
	return append(make([]string, 0, len(values)), values...)
}

func publicRef(ref gitprotocol.Ref) Ref {
	converted := Ref{OID: ref.ID.String()}
	if peeled, present := ref.Peeled.Get(); present {
		converted.Peeled = peeled.String()
	}
	if target, present := ref.SymrefTarget.Get(); present {
		converted.SymrefTarget = target
	}
	return converted
}

func publicRefList(list gitprotocol.RefList) *RefList {
	converted := &RefList{
		ObjectFormat: publicObjectFormat(list.Format),
		Refs:         make(map[string]Ref, len(list.Refs)),
		Unborn:       make(map[string]string, len(list.Unborn)),
	}
	for name, ref := range list.Refs {
		converted.Refs[name] = publicRef(ref)
	}
	for name, target := range list.Unborn {
		converted.Unborn[name] = target
	}
	if prefixes, restricted := list.Prefixes.Get(); restricted {
		converted.Prefixes = clonedStrings(prefixes)
	}
	return converted
}

func publicResolution(resolution gitprotocol.Resolution) Resolution {
	switch match := resolution.(type) {
	case gitprotocol.ResolvedRef:
		return &RefMatch{Name: match.Name, Ref: publicRef(match.Target), Others: clonedStrings(match.Others)}
	case gitprotocol.ResolvedObjectID:
		return &ObjectMatch{OID: match.ID.String(), Refs: clonedStrings(match.Refs)}
	case gitprotocol.ResolutionIncomplete:
		return &Incomplete{Missing: clonedStrings(match.Missing)}
	default:
		return &NotFound{}
	}
}

func publicSignature(signature gitprotocol.Signature) Signature {
	zone := time.FixedZone("", int(signature.OffsetMinutes)*60)
	return Signature{
		Name:  string(signature.Name),
		Email: string(signature.Email),
		When:  time.Unix(signature.Time, 0).In(zone),
	}
}

func publicObjectIDs(ids []gitprotocol.ObjectID) []string {
	converted := make([]string, len(ids))
	for index, id := range ids {
		converted[index] = id.String()
	}
	return converted
}

// Duplicate IDs in one call must share one public object.
type publicObjects map[*gitprotocol.IdentifiedObject]Object

func (objects publicObjects) convert(entry *gitprotocol.IdentifiedObject) Object {
	if converted, seen := objects[entry]; seen {
		return converted
	}
	converted := publicObject(entry)
	objects[entry] = converted
	return converted
}

func publicObject(entry *gitprotocol.IdentifiedObject) Object {
	oid := entry.ID.String()
	switch object := entry.Object.(type) {
	case *gitprotocol.Commit:
		commit := &Commit{
			OID:       oid,
			Tree:      object.Tree.String(),
			Parents:   publicObjectIDs(object.Parents),
			Author:    publicSignature(object.Author),
			Committer: publicSignature(object.Committer),
			Message:   string(object.Message),
		}
		if encoding, present := object.Encoding.Get(); present {
			commit.Encoding = gitprotocol.DecodeUTF8Lossily(encoding)
		}
		return commit
	case *gitprotocol.Tag:
		tag := &Tag{
			OID:        oid,
			Target:     object.Target.String(),
			TargetKind: Kind(object.TargetKind.Name()),
			Name:       string(object.Name),
			Message:    string(object.Message),
		}
		if tagger, present := object.Tagger.Get(); present {
			converted := publicSignature(tagger)
			tag.Tagger = &converted
		}
		return tag
	case *gitprotocol.Tree:
		entries := make([]TreeEntry, len(object.Entries))
		for index, treeEntry := range object.Entries {
			entries[index] = TreeEntry{Mode: treeEntry.Mode, Name: string(treeEntry.Name), OID: treeEntry.ID.String()}
		}
		return &Tree{OID: oid, Entries: entries}
	case *gitprotocol.Blob:
		return &Blob{OID: oid, Data: object.Data}
	default:
		return nil
	}
}
