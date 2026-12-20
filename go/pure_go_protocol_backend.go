//go:build gitremoterefs_pure_go_backend

package gitremoterefs

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/kjanat/git-remote-refs/go/internal/gitprotocol"
)

type pureGoProtocolBackend struct{}

type pureGoProtocolRemote struct {
	session *gitprotocol.RemoteSession
}

func (pureGoProtocolBackend) candidates(_ context.Context, name string) ([]string, error) {
	names, err := gitprotocol.CandidatesForName(name)
	if err != nil {
		return nil, publicProtocolError(err)
	}
	return names, nil
}

func (pureGoProtocolBackend) parseAdvertisement(_ context.Context, body []byte) (*RefList, error) {
	list, err := gitprotocol.ParseAdvertisement(body)
	if err != nil {
		return nil, publicProtocolError(err)
	}
	return publicRefList(list), nil
}

func (pureGoProtocolBackend) newRemote(_ context.Context, url string) (protocolRemote, error) {
	session, err := gitprotocol.NewRemoteSession(url)
	if err != nil {
		return nil, publicProtocolError(err)
	}
	return pureGoProtocolRemote{session: session}, nil
}

func (pureGoProtocolRemote) drop(context.Context) error { return nil }

func (remote pureGoProtocolRemote) discoveryRequest(context.Context) (protocolRequest, error) {
	return publicProtocolRequest(remote.session.DiscoveryRequest()), nil
}

func (remote pureGoProtocolRemote) acceptDiscovery(_ context.Context, response protocolResponse) error {
	return publicProtocolError(remote.session.AcceptDiscovery(gitProtocolResponse(response)))
}

func (remote pureGoProtocolRemote) objectFormat(context.Context) (ObjectFormat, error) {
	format, err := remote.session.ObjectFormat()
	if err != nil {
		return "", publicProtocolError(err)
	}
	return publicObjectFormat(format), nil
}

func (remote pureGoProtocolRemote) advertisement(context.Context) (*RefList, error) {
	advertisement, err := remote.session.Advertisement()
	if err != nil {
		return nil, publicProtocolError(err)
	}
	list, present := advertisement.Get()
	if !present {
		return nil, nil
	}
	return publicRefList(list), nil
}

func (remote pureGoProtocolRemote) listRequest(_ context.Context, prefixes []string) (protocolRequest, bool, error) {
	request, err := remote.session.ListRequest(prefixes)
	if err != nil {
		return protocolRequest{}, false, publicProtocolError(err)
	}
	pending, send := request.Get()
	if !send {
		return protocolRequest{}, false, nil
	}
	return publicProtocolRequest(pending), true, nil
}

func (remote pureGoProtocolRemote) acceptList(_ context.Context, response protocolResponse) error {
	return publicProtocolError(remote.session.AcceptList(gitProtocolResponse(response)))
}

func (remote pureGoProtocolRemote) completeListingAfterTransportFailure(context.Context) error {
	_ = remote.session.AcceptList(gitprotocol.HTTPResponse{})
	return nil
}

func (remote pureGoProtocolRemote) refs(context.Context) (*RefList, error) {
	list, err := remote.session.Refs()
	if err != nil {
		return nil, publicProtocolError(err)
	}
	return publicRefList(list), nil
}

func (remote pureGoProtocolRemote) resolve(_ context.Context, name string) (Resolution, error) {
	resolution, err := remote.session.Resolve(name)
	if err != nil {
		return nil, publicProtocolError(err)
	}
	switch r := resolution.(type) {
	case gitprotocol.ResolvedRef:
		return &RefMatch{Name: r.Name, Ref: publicRef(r.Target), Others: nonNilStrings(r.Others)}, nil
	case gitprotocol.ResolvedObjectID:
		return &ObjectMatch{OID: r.ID.String(), Refs: nonNilStrings(r.Refs)}, nil
	case gitprotocol.ResolutionIncomplete:
		return &Incomplete{Missing: nonNilStrings(r.Missing)}, nil
	default:
		return &NotFound{}, nil
	}
}

func (remote pureGoProtocolRemote) fetchRequest(_ context.Context, oids []string) (protocolRequest, error) {
	request, err := remote.session.FetchRequest(oids)
	if err != nil {
		return protocolRequest{}, publicProtocolError(err)
	}
	return publicProtocolRequest(request), nil
}

func (remote pureGoProtocolRemote) acceptFetch(_ context.Context, response protocolResponse, oids []string) (fetchedObjects, error) {
	fetched, err := remote.session.AcceptFetch(gitProtocolResponse(response), oids)
	if err != nil {
		return fetchedObjects{}, publicProtocolError(err)
	}
	converted := fetchedObjects{wanted: make([]Object, len(fetched.Wanted)), objects: make([]identifiedObject, len(fetched.Objects))}
	for i, want := range fetched.Wanted {
		converted.wanted[i] = publicObject(want)
	}
	for i, entry := range fetched.Objects {
		converted.objects[i] = identifiedObject{oid: entry.ID.String(), object: publicObject(entry)}
	}
	return converted, nil
}

func publicProtocolError(err error) error {
	var protocolError *gitprotocol.Error
	if errors.As(err, &protocolError) {
		return &Error{Code: Code(protocolError.Code), Status: int(protocolError.Status), Detail: protocolError.Detail}
	}
	return err
}

func publicProtocolRequest(request gitprotocol.HTTPRequest) protocolRequest {
	method := http.MethodGet
	if request.Method == gitprotocol.HTTPMethodPost {
		method = http.MethodPost
	}
	headers := make([]protocolHeader, len(request.Headers))
	for i, header := range request.Headers {
		headers[i] = protocolHeader{name: header.Name, value: header.Value}
	}
	return protocolRequest{method: method, url: request.URL, headers: headers, body: request.Body}
}

func gitProtocolResponse(response protocolResponse) gitprotocol.HTTPResponse {
	converted := gitprotocol.HTTPResponse{Status: response.status, Body: response.body}
	if response.contentType != "" {
		converted.ContentType = gitprotocol.SomeValue(response.contentType)
	}
	return converted
}

func publicObjectFormat(format gitprotocol.ObjectFormat) ObjectFormat {
	if format == gitprotocol.ObjectFormatSHA256 {
		return SHA256
	}
	return SHA1
}

func nonNilStrings(values []string) []string {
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
		converted.Prefixes = nonNilStrings(prefixes)
	}
	return converted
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
	for i, id := range ids {
		converted[i] = id.String()
	}
	return converted
}

func publicObject(entry gitprotocol.IdentifiedObject) Object {
	oid := entry.ID.String()
	switch o := entry.Object.(type) {
	case *gitprotocol.Commit:
		commit := &Commit{
			OID:       oid,
			Tree:      o.Tree.String(),
			Parents:   publicObjectIDs(o.Parents),
			Author:    publicSignature(o.Author),
			Committer: publicSignature(o.Committer),
			Message:   string(o.Message),
		}
		if encoding, present := o.Encoding.Get(); present {
			commit.Encoding = gitprotocol.DecodeUTF8Lossily(encoding)
		}
		return commit
	case *gitprotocol.Tag:
		tag := &Tag{
			OID:        oid,
			Target:     o.Target.String(),
			TargetKind: Kind(o.TargetKind.Name()),
			Name:       string(o.Name),
			Message:    string(o.Message),
		}
		if tagger, present := o.Tagger.Get(); present {
			converted := publicSignature(tagger)
			tag.Tagger = &converted
		}
		return tag
	case *gitprotocol.Tree:
		entries := make([]TreeEntry, len(o.Entries))
		for i, treeEntry := range o.Entries {
			entries[i] = TreeEntry{Mode: treeEntry.Mode, Name: string(treeEntry.Name), OID: treeEntry.ID.String()}
		}
		return &Tree{OID: oid, Entries: entries}
	case *gitprotocol.Blob:
		return &Blob{OID: oid, Data: o.Data}
	default:
		return nil
	}
}
