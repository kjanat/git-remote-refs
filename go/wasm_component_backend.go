package gitremoterefs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/kjanat/git-remote-refs/go/internal/kjanat/git-remote-refs/git"
)

type wasmComponentBackend struct {
	git git.Git
}

type wasmComponentRemote struct {
	handle *git.RemoteHandle
}

func (backend wasmComponentBackend) candidates(ctx context.Context, name string) ([]string, error) {
	result, err := backend.git.Candidates(ctx, name)
	if err != nil {
		return nil, err
	}
	switch r := result.(type) {
	case git.ResultListStringErrorOk:
		return r.Value, nil
	case git.ResultListStringErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(result)
}

func (backend wasmComponentBackend) parseAdvertisement(ctx context.Context, body []byte) (*RefList, error) {
	result, err := backend.git.ParseAdvertisement(ctx, body)
	if err != nil {
		return nil, err
	}
	switch r := result.(type) {
	case git.ResultRefListErrorOk:
		return refList(r.Value), nil
	case git.ResultRefListErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(result)
}

func (backend wasmComponentBackend) newRemote(ctx context.Context, url string) (protocolRemote, error) {
	result, err := backend.git.NewRemote(ctx, url)
	if err != nil {
		return nil, err
	}
	switch r := result.(type) {
	case git.ResultRemoteErrorOk:
		return wasmComponentRemote{handle: r.Value}, nil
	case git.ResultRemoteErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(result)
}

func (remote wasmComponentRemote) drop(ctx context.Context) error { return remote.handle.Drop(ctx) }

func (remote wasmComponentRemote) discoveryRequest(ctx context.Context) (protocolRequest, error) {
	request, err := remote.handle.DiscoveryRequest(ctx)
	if err != nil {
		return protocolRequest{}, err
	}
	return componentRequest(request), nil
}

func (remote wasmComponentRemote) pushDiscovery(ctx context.Context, chunk []byte) error {
	return remote.handle.PushDiscovery(ctx, chunk)
}

func (remote wasmComponentRemote) pushList(ctx context.Context, chunk []byte) error {
	result, err := remote.handle.PushList(ctx, chunk)
	if err != nil {
		return err
	}
	return unit(result)
}

func (remote wasmComponentRemote) acceptDiscovery(ctx context.Context, response protocolResponse) error {
	result, err := remote.handle.AcceptDiscovery(ctx, componentResponse(response))
	if err != nil {
		return err
	}
	return unit(result)
}

func (remote wasmComponentRemote) objectFormat(ctx context.Context) (ObjectFormat, error) {
	result, err := remote.handle.ObjectFormat(ctx)
	if err != nil {
		return "", err
	}
	switch r := result.(type) {
	case git.ResultObjectFormatErrorOk:
		switch r.Value {
		case git.ObjectFormatSha1:
			return SHA1, nil
		case git.ObjectFormatSha256:
			return SHA256, nil
		default:
			return "", &Error{Code: CodeUnsupportedObjectFormat, Detail: fmt.Sprintf("invalid object-format discriminant %d", r.Value)}
		}
	case git.ResultObjectFormatErrorErr:
		return "", failure(r.Value)
	}
	return "", unexpected(result)
}

func (remote wasmComponentRemote) advertisement(ctx context.Context) (*RefList, error) {
	result, err := remote.handle.Advertisement(ctx)
	if err != nil {
		return nil, err
	}
	switch r := result.(type) {
	case git.ResultOptionRefListErrorOk:
		if !r.Value.IsSome {
			return nil, nil
		}
		return refList(r.Value.Value), nil
	case git.ResultOptionRefListErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(result)
}

func (remote wasmComponentRemote) listRequest(ctx context.Context, prefixes []string) (protocolRequest, bool, error) {
	result, err := remote.handle.ListRequest(ctx, prefixes)
	if err != nil {
		return protocolRequest{}, false, err
	}
	switch r := result.(type) {
	case git.ResultOptionRequestErrorOk:
		if !r.Value.IsSome {
			return protocolRequest{}, false, nil
		}
		return componentRequest(r.Value.Value), true, nil
	case git.ResultOptionRequestErrorErr:
		return protocolRequest{}, false, failure(r.Value)
	}
	return protocolRequest{}, false, unexpected(result)
}

func (remote wasmComponentRemote) acceptList(ctx context.Context, response protocolResponse) error {
	result, err := remote.handle.AcceptList(ctx, componentResponse(response))
	if err != nil {
		return err
	}
	return unit(result)
}

func (remote wasmComponentRemote) completeListingAfterTransportFailure(ctx context.Context) error {
	_, err := remote.handle.AcceptList(ctx, git.Response{})
	return err
}

func (remote wasmComponentRemote) refs(ctx context.Context) (*RefList, error) {
	result, err := remote.handle.Refs(ctx)
	if err != nil {
		return nil, err
	}
	switch r := result.(type) {
	case git.ResultRefListErrorOk:
		return refList(r.Value), nil
	case git.ResultRefListErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(result)
}

func (remote wasmComponentRemote) resolve(ctx context.Context, name string) (Resolution, error) {
	result, err := remote.handle.Resolve(ctx, name)
	if err != nil {
		return nil, err
	}
	switch r := result.(type) {
	case git.ResultResolutionErrorOk:
		return resolve(r.Value)
	case git.ResultResolutionErrorErr:
		return nil, failure(r.Value)
	}
	return nil, unexpected(result)
}

func (remote wasmComponentRemote) fetchRequest(ctx context.Context, oids []string) (protocolRequest, error) {
	result, err := remote.handle.FetchRequest(ctx, oids)
	if err != nil {
		return protocolRequest{}, err
	}
	switch r := result.(type) {
	case git.ResultRequestErrorOk:
		return componentRequest(r.Value), nil
	case git.ResultRequestErrorErr:
		return protocolRequest{}, failure(r.Value)
	}
	return protocolRequest{}, unexpected(result)
}

func (remote wasmComponentRemote) acceptFetch(ctx context.Context, response protocolResponse, oids []string, body io.Reader) (objects fetchedObjects, err error) {
	metadata := componentResponse(response)
	started, err := remote.handle.BeginFetch(ctx, metadata.Status, metadata.ContentType, oids)
	if err != nil {
		return fetchedObjects{}, err
	}
	var decoder *git.FetchDecoderHandle
	switch r := started.(type) {
	case git.ResultFetchDecoderErrorOk:
		decoder = r.Value
	case git.ResultFetchDecoderErrorErr:
		return fetchedObjects{}, failure(r.Value)
	default:
		return fetchedObjects{}, unexpected(started)
	}
	if decoder == nil {
		return fetchedObjects{}, unexpected(decoder)
	}
	defer func() {
		if dropErr := decoder.Drop(context.WithoutCancel(ctx)); dropErr != nil {
			err = errors.Join(err, dropErr)
		}
	}()
	push := func(ctx context.Context, p []byte) error {
		result, err := decoder.Push(ctx, p)
		if err != nil {
			return err
		}
		return unit(result)
	}
	if _, err := io.CopyBuffer(componentWriter{ctx, push}, body, make([]byte, 64<<10)); err != nil {
		return fetchedObjects{}, err
	}
	result, err := decoder.Finish(ctx)
	if err != nil {
		return fetchedObjects{}, err
	}
	var fetched []git.GitObject
	switch r := result.(type) {
	case git.ResultListGitObjectErrorOk:
		fetched = r.Value
	case git.ResultListGitObjectErrorErr:
		return fetchedObjects{}, failure(r.Value)
	default:
		return fetchedObjects{}, unexpected(result)
	}
	converted := make(fetchedObjects, len(fetched))
	for _, entry := range fetched {
		obj, err := object(entry)
		if err != nil {
			return nil, err
		}
		if converted[obj.ObjectID()] != nil {
			return nil, unexpected(obj)
		}
		converted[obj.ObjectID()] = obj
	}
	return converted, nil
}

func componentRequest(request git.Request) protocolRequest {
	method := http.MethodGet
	if request.Method == git.MethodPost {
		method = http.MethodPost
	}
	headers := make([]protocolHeader, len(request.Headers))
	for i, header := range request.Headers {
		headers[i] = protocolHeader{name: header.F0, value: header.F1}
	}
	return protocolRequest{method: method, url: request.URL, headers: headers, body: request.Body}
}

func componentResponse(response protocolResponse) git.Response {
	converted := git.Response{Status: response.status, Body: response.body}
	if response.contentType != "" {
		converted.ContentType = git.SomeString(response.contentType)
	}
	return converted
}

func unit(result git.Result_Error) error {
	switch r := result.(type) {
	case git.Result_ErrorOk:
		return nil
	case git.Result_ErrorErr:
		return failure(r.Value)
	}
	return unexpected(result)
}

func failure(value git.Error) error {
	switch e := value.(type) {
	case git.ErrorInvalidURL:
		return &Error{Code: CodeInvalidURL}
	case git.ErrorInvalidRefName:
		return &Error{Code: CodeInvalidRefName}
	case git.ErrorInvalidPrefix:
		return &Error{Code: CodeInvalidPrefix}
	case git.ErrorInvalidObjectID:
		return &Error{Code: CodeInvalidObjectID}
	case git.ErrorAuthRequired:
		return &Error{Code: CodeAuthRequired, Status: int(e.Value)}
	case git.ErrorNotFound:
		return &Error{Code: CodeNotFound, Status: http.StatusNotFound}
	case git.ErrorHTTP:
		return &Error{Code: CodeHTTP, Status: int(e.Value)}
	case git.ErrorNotSmartHTTP:
		return &Error{Code: CodeNotSmartHTTP}
	case git.ErrorProtocol:
		return &Error{Code: CodeProtocol, Detail: e.Value}
	case git.ErrorRemote:
		return &Error{Code: CodeRemote, Detail: e.Value}
	case git.ErrorUnsupportedObjectFormat:
		return &Error{Code: CodeUnsupportedObjectFormat}
	case git.ErrorUnsupportedFeature:
		return &Error{Code: CodeUnsupportedFeature, Detail: e.Value}
	case git.ErrorChecksumMismatch:
		return &Error{Code: CodeChecksumMismatch}
	case git.ErrorLimitExceeded:
		return &Error{Code: CodeLimitExceeded, Detail: e.Value}
	case git.ErrorMissingObject:
		return &Error{Code: CodeMissingObject, Detail: e.Value}
	}
	return unexpected(value)
}

func optional(value git.OptionString) string {
	if value.IsSome {
		return value.Value
	}
	return ""
}

func text(value string, raw git.OptionListU8) string {
	if raw.IsSome {
		return string(raw.Value)
	}
	return value
}

func ref(value git.GitRef) Ref {
	return Ref{OID: value.Oid, Peeled: optional(value.Peeled), SymrefTarget: optional(value.SymrefTarget)}
}

func refList(value git.RefList) *RefList {
	list := &RefList{
		ObjectFormat: ObjectFormat(value.ObjectFormat.String()),
		Refs:         make(map[string]Ref, len(value.Refs)),
		Unborn:       make(map[string]string, len(value.Unborn)),
	}
	for _, entry := range value.Refs {
		list.Refs[entry.F0] = ref(entry.F1)
	}
	for _, entry := range value.Unborn {
		list.Unborn[entry.F0] = entry.F1
	}
	if value.Prefixes.IsSome {
		list.Prefixes = value.Prefixes.Value
	}
	return list
}

func resolve(value git.Resolution) (Resolution, error) {
	switch r := value.(type) {
	case git.ResolutionFoundRef:
		return &RefMatch{Name: r.Value.Name, Ref: ref(r.Value.Target), Others: r.Value.Others}, nil
	case git.ResolutionFoundObject:
		return &ObjectMatch{OID: r.Value.Oid, Refs: r.Value.Refs}, nil
	case git.ResolutionNotFound:
		return &NotFound{}, nil
	case git.ResolutionIncomplete:
		return &Incomplete{Missing: r.Value}, nil
	}
	return nil, unexpected(value)
}

func signature(value git.Signature) Signature {
	zone := time.FixedZone("", int(value.OffsetMinutes)*60)
	return Signature{
		Name:  text(value.Name, value.NameBytes),
		Email: text(value.Email, value.EmailBytes),
		When:  time.Unix(value.Time, 0).In(zone),
	}
}

func kind(value git.ObjectKind) Kind {
	return Kind(value.String())
}

func object(value git.GitObject) (Object, error) {
	switch o := value.(type) {
	case git.GitObjectCommit:
		return &Commit{
			OID:       o.Value.Oid,
			Tree:      o.Value.Tree,
			Parents:   o.Value.Parents,
			Author:    signature(o.Value.Author),
			Committer: signature(o.Value.Committer),
			Encoding:  optional(o.Value.Encoding),
			Message:   text(o.Value.Message, o.Value.MessageBytes),
		}, nil
	case git.GitObjectTag:
		tag := &Tag{
			OID:        o.Value.Oid,
			Target:     o.Value.Target,
			TargetKind: kind(o.Value.TargetKind),
			Name:       text(o.Value.Name, o.Value.NameBytes),
			Message:    text(o.Value.Message, o.Value.MessageBytes),
		}
		if o.Value.Tagger.IsSome {
			tagger := signature(o.Value.Tagger.Value)
			tag.Tagger = &tagger
		}
		return tag, nil
	case git.GitObjectTree:
		entries := make([]TreeEntry, len(o.Value.Entries))
		for i, entry := range o.Value.Entries {
			entries[i] = TreeEntry{Mode: entry.Mode, Name: text(entry.Name, entry.NameBytes), OID: entry.Oid}
		}
		return &Tree{OID: o.Value.Oid, Entries: entries}, nil
	case git.GitObjectBlob:
		return &Blob{OID: o.Value.Oid, Data: o.Value.Data}, nil
	}
	return nil, unexpected(value)
}
